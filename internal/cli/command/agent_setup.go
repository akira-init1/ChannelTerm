package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
)

func agentEndpoint(target string) string {
	if target != "" {
		return target
	}
	return httpEndpoint(defaultMCPListen, defaultMCPPath)
}

func showAgentTemplates(ctx context.Context, out io.Writer, target, id, format string, adapters []initmcp.Adapter) error {
	endpoint := agentEndpoint(target)
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("invalid HTTP MCP URL; supply a server address without credentials, query or fragment")
	}
	c := initmcp.AgentConfiguration{Name: "channelterm-<agent-id>", URL: endpoint}
	if id != "" {
		result, err := manageAgent(ctx, target, app.AgentRequest{Action: "info", ID: id})
		if err != nil {
			return err
		}
		if result.Identity == nil || result.Identity.ID != id {
			return errors.New("target Host returned an invalid agent identity")
		}
		c = initmcp.ConfigurationFor(endpoint, id)
		fmt.Fprintf(out, "Identity %s (%s), credential %s. Set %s from your private credential file. To reissue: channelterm agent rotate --credential-file NEW_FILE %s\n", id, result.Identity.Name, result.Identity.Status, c.Variable, id)
		if format == "" {
			format = result.Identity.Type
		}
	}
	fmt.Fprintln(out, "HTTP configuration templates. Create a credential with channelterm agent add --type PRODUCT --name NAME --credential-file NEW_FILE.")
	fmt.Fprintln(out, "Replace <AGENT_CREDENTIAL> privately. Literal Authorization headers store the credential in clear text.")
	e := initmcp.Endpoint{Transport: initmcp.TransportStreamableHTTP, URL: endpoint, Headers: map[string]string{"Authorization": "Bearer <AGENT_CREDENTIAL>"}}
	if err := e.Validate(); err != nil {
		return err
	}
	products, err := initmcp.Products()
	if err != nil {
		return err
	}
	byAdapter := make(map[string]initmcp.Product)
	for _, p := range products {
		if p.Repair != nil {
			byAdapter[p.Repair.Adapter] = p
		}
	}
	rendered := false
	for _, adapter := range adapters {
		product, known := byAdapter[adapter.ID()]
		if format != "" && format != adapter.ID() && format != product.ID {
			continue
		}
		var example string
		if known && c.Variable != "" {
			var version string
			if product.ID == "opencode" {
				if binary, _ := product.ResolveCLI(""); binary != "" {
					version, _, _ = product.CheckCLI(ctx, binary)
				}
			}
			example, err = product.Template(c, version)
		} else {
			template := e
			template.ExampleName = c.Name
			example, err = adapter.Example(template)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "\n=== %s ===\n%s", adapter.Name(), example)
		rendered = true
	}
	for _, p := range products {
		if p.Repair != nil || p.Status.Config == nil || (format != "" && format != p.ID) {
			continue
		}
		cfg := c
		if cfg.Variable == "" {
			cfg.Variable = "<AGENT_ENVIRONMENT_VARIABLE>"
		}
		example, err := p.Template(cfg, "")
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "\n=== %s ===\n%s", p.Name, example)
		rendered = true
	}
	if !rendered {
		fmt.Fprintf(out, "Service name: %s\nTransport: Streamable HTTP\nURL: %s\nAuthorization: Bearer <AGENT_CREDENTIAL>\n", c.Name, endpoint)
	}
	return nil
}

func installHTTPAgents(ctx context.Context, out io.Writer, target, id string) error {
	products, err := initmcp.Products()
	if err != nil {
		return err
	}
	result, err := manageAgent(ctx, target, app.AgentRequest{Action: "list"})
	if err != nil {
		return err
	}
	var selected *config.AgentIdentity
	if id != "" {
		for _, a := range result.Agents {
			if a.ID == id {
				selected = &a.AgentIdentity
				break
			}
		}
		if selected == nil {
			return config.ErrAgentNotFound
		}
		if selected.Status != "active" {
			return errors.New("agent credential revoked; explicitly rotate it before setup")
		}
	}
	count := 0
	for _, product := range products {
		if selected != nil && selected.Type != product.ID {
			continue
		}
		binary, err := product.DetectCLI(ctx)
		if err != nil {
			return err
		}
		if binary == "" {
			continue
		}
		count++
		if len(product.Commands["registerBearer"]) == 0 {
			fmt.Fprintf(out, "%s requires manual configuration; see init --mcp-show.\n", product.Name)
			continue
		}
		if err := installHTTPProduct(ctx, out, target, binary, product, result.Agents, selected); err != nil {
			return err
		}
	}
	if count == 0 {
		return errors.New("no supported Agent CLI detected; use agent add and init --mcp-show for manual setup")
	}
	return nil
}

func installHTTPProduct(ctx context.Context, out io.Writer, target, binary string, product initmcp.Product, agents []config.AgentPermission, selected *config.AgentIdentity) error {
	url := agentEndpoint(target)
	if selected == nil {
		for _, a := range agents {
			if a.Type != product.ID {
				continue
			}
			cfg := initmcp.ConfigurationFor(url, a.ID)
			present, match, err := product.InspectRegistration(ctx, binary, cfg)
			if err != nil {
				return err
			}
			if present && (!match || a.Status != "active") {
				return fmt.Errorf("%s has a conflict or revoked credential for %s", product.Name, a.ID)
			}
			if match {
				fmt.Fprintf(out, "%s: configuration exists for %s.\n", product.Name, a.ID)
				return nil
			}
		}
	}
	var file string
	if selected == nil {
		accountDir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir := filepath.Join(accountDir, "channelterm", "agent-credentials")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		r, err := manageAgent(ctx, target, app.AgentRequest{Action: "add", Product: product.ID, Name: product.Name})
		if err != nil {
			return err
		}
		if r.Identity == nil {
			return errors.New("Host did not return the new identity")
		}
		selected = r.Identity
		cfg := initmcp.ConfigurationFor(url, selected.ID)
		file = filepath.Join(dir, cfg.Variable)
		f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err == nil {
			_, err = io.WriteString(f, r.Token+"\n")
			err = errors.Join(err, f.Sync(), f.Close())
			if err != nil {
				err = errors.Join(err, os.Remove(file))
			}
		}
		if err != nil {
			_, cleanup := manageAgent(ctx, target, app.AgentRequest{Action: "remove", ID: selected.ID})
			return errors.Join(err, cleanup)
		}
	}
	cfg := initmcp.ConfigurationFor(url, selected.ID)
	if err := product.RegisterCLI(ctx, binary, cfg); err != nil {
		if file != "" {
			_, cleanup := manageAgent(ctx, target, app.AgentRequest{Action: "remove", ID: selected.ID})
			if cleanup == nil {
				cleanup = os.Remove(file)
			}
			fmt.Fprintf(out, "Registration failed for %s. Inspect this identity and its local service %s before retrying.\n", selected.ID, cfg.Name)
			return errors.Join(err, cleanup)
		}
		return err
	}
	fmt.Fprintf(out, "%s: verified local MCP configuration for %s. Set %s from the private credential file before launching the Agent.\n", product.Name, selected.ID, cfg.Variable)
	if file != "" {
		fmt.Fprintf(out, "Private credential file: %s\n", file)
	}
	return nil
}
