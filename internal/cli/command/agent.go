package command

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

// runAgent routes Agent administration and monitoring using the CLI's streams.
func runAgent(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(output, "Usage: channelterm agent <add|list|info|rename|rotate|revoke|remove|enforce-retirement|access|activity|instances|session-access> [options]")
		fmt.Fprintln(output, "  add --type PRODUCT --name NAME --credential-file NEW_FILE")
		fmt.Fprintln(output, "  rename --name NAME AGENT_ID")
		fmt.Fprintln(output, "  rotate --credential-file NEW_FILE AGENT_ID")
		fmt.Fprintln(output, "  list | info AGENT_ID | revoke AGENT_ID | remove AGENT_ID")
		fmt.Fprintln(output, "  rotate/revoke/remove report the registration change and any retired credential generation.")
		fmt.Fprintln(output, "  enforce-retirement [--endpoint MCP_URL] RETIRED_GENERATION")
		fmt.Fprintln(output, "  Enforcement counts pending uses on the contacted Host, including Agent control scopes, leases and debug operations during cleanup.")
		fmt.Fprintln(output, "  access [AGENT_NAME_OR_ID (--write | --read-only)]")
		fmt.Fprintln(output, "  session-access [--endpoint MCP_URL] read|write|exec|uboot|rsp grant|revoke SESSION_ID REGISTRATION_GENERATION AGENT_ID [GRANT_REFERENCE]")
		fmt.Fprintln(output, "  activity [--agent ID] [--channel ID] [--session ID] [--status STATUS] [--json] [--watch]")
		fmt.Fprintln(output, "  instances [--agent ID] [--endpoint MCP_URL]  Inspect public runtime presence as JSON")
		fmt.Fprintln(output, "Use --endpoint MCP_URL with an explicit management credential in CHANNELTERM_HTTP_AUTH_TOKEN for another Host. Without --endpoint, this command uses the local Host account.")
		return nil
	}
	switch args[0] {
	case "list":
		return runAgentList(ctx, args[1:], input, output)
	case "session-access":
		return runSessionAccess(ctx, args[1:], output)
	case "access":
		return runAgentAccess(ctx, args[1:], input, output)
	case "activity":
		return runAgentActivity(ctx, args[1:], output)
	case "instances":
		return runAgentInstances(ctx, args[1:], output)
	}
	q := app.AgentRequest{Action: args[0]}
	flags := flag.NewFlagSet("agent "+q.Action, flag.ContinueOnError)
	flags.SetOutput(output)
	endpoint := flags.String("endpoint", "", "target Host MCP URL (HTTPS or loopback HTTP)")
	var destination string
	switch q.Action {
	case "enforce-retirement":
		q.Action = "enforce_retirement"
		flags.Usage = func() {
			fmt.Fprintln(output, "Usage: channelterm agent enforce-retirement [--endpoint MCP_URL] RETIRED_GENERATION")
			fmt.Fprintln(output, "Cancel uses of the public retired generation on this running Host. Repeat to inspect pending uses.")
		}
	case "add":
		flags.StringVar(&q.Product, "type", "private", "agent product identifier")
		flags.StringVar(&q.Name, "name", "", "public display name")
	case "rename":
		flags.StringVar(&q.Name, "name", "", "new public display name")
	case "info", "rotate", "revoke", "remove":
	default:
		return errors.New("unknown agent operation; see agent --help")
	}
	issuing := q.Action == "add" || q.Action == "rotate"
	if issuing {
		flags.StringVar(&destination, "credential-file", "", "new private file receiving the one-time credential")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	needsID := q.Action != "list" && q.Action != "add"
	if (needsID && flags.NArg() != 1) || (!needsID && flags.NArg() != 0) || (issuing && destination == "") {
		return errors.New("invalid agent arguments; see agent --help")
	}
	q.ID = flags.Arg(0)
	if q.Action == "enforce_retirement" {
		q.Generation, q.ID = q.ID, ""
		if !config.ValidCredentialGeneration(q.Generation) {
			return errors.New("expected the public retired_generation from a credential change")
		}
	}
	return writeAgentOperation(ctx, *endpoint, q, destination, output)
}

// writeAgentOperation delivers a newly issued credential only to a new private
// file. Machine commands and local Matrix actions share its recovery behavior.
func writeAgentOperation(ctx context.Context, endpoint string, q app.AgentRequest, destination string, output io.Writer) error {
	var file *os.File
	if q.Action == "add" || q.Action == "rotate" {
		var err error
		file, err = os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return fmt.Errorf("create private credential file: %w", err)
		}
	}
	result, err := manageAgent(ctx, endpoint, q)
	if file != nil {
		if err != nil && result.Token == "" {
			return errors.Join(err, file.Close(), os.Remove(destination))
		}
		// Rotation is irreversible at the Host. Deliver its verified secret
		// even if separate public retirement metadata could not be verified.
		_, deliveryErr := io.WriteString(file, result.Token+"\n")
		if deliveryErr == nil {
			deliveryErr = file.Sync()
		}
		deliveryErr = errors.Join(deliveryErr, file.Close())
		if deliveryErr != nil {
			if result.Identity != nil && q.Action == "add" {
				cleanup := removeUndeliveredAgent(ctx, endpoint, *result.Identity, result.Token)
				if cleanup != nil {
					fmt.Fprintf(output, "Credential delivery failed. Inspect Agent %s before retrying.\n", result.Identity.ID)
					deliveryErr = errors.Join(deliveryErr, cleanup)
				}
			}
			return errors.Join(err, deliveryErr, os.Remove(destination))
		}
		if err != nil {
			return fmt.Errorf("new credential saved to the requested private file: %w", err)
		}
	}
	if err != nil {
		return err
	}
	result.Token = ""
	return json.NewEncoder(output).Encode(result)
}

func removeUndeliveredAgent(ctx context.Context, endpoint string, issued config.AgentIdentity, token string) error {
	initial := config.AgentPermission{AgentIdentity: issued}
	revision := initial.ReviewRevision(config.CredentialGenerationTag(token))
	_, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "remove", ID: issued.ID, Revision: revision})
	return err
}

// manageAgent uses filesystem authority only when the operator selects the
// local store. A remote request never falls back to a local management secret.
func manageAgent(ctx context.Context, endpoint string, q app.AgentRequest) (app.AgentResult, error) {
	if endpoint == "" && q.Action != "enforce_retirement" {
		store, err := config.DefaultClientStore()
		if err != nil {
			return app.AgentResult{}, err
		}
		return app.ManageAgent(app.WithLocalOperator(ctx), store, q)
	}
	u, token, err := hostManagementTarget(ctx, endpoint, guiapi.AgentsPath)
	if err != nil {
		return app.AgentResult{}, err
	}
	data, err := json.Marshal(q)
	if err != nil {
		return app.AgentResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(data))
	if err != nil {
		return app.AgentResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return app.AgentResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict && q.Revision != "" {
		return app.AgentResult{}, fmt.Errorf("%w: refresh and review the Agent registration", config.ErrRevisionConflict)
	}
	if resp.StatusCode != 200 {
		return app.AgentResult{}, fmt.Errorf("Host agent management: HTTP %d", resp.StatusCode)
	}
	// Decode the receipt separately. A malformed public field must not hide
	// the one-time replacement secret after the Host has retired the old one.
	var wire struct {
		app.AgentResult
		Change     json.RawMessage `json:"registration_change"`
		Retirement json.RawMessage `json:"host_retirement"`
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, 131073))
	if err != nil || len(data) > 131072 || json.Unmarshal(data, &wire) != nil {
		return app.AgentResult{}, errors.New("invalid Host agent management response")
	}
	result := wire.AgentResult
	if q.Action == "add" || q.Action == "rotate" {
		decoded, err := hex.DecodeString(result.Token)
		if err != nil || len(decoded) != 32 {
			return app.AgentResult{}, errors.New("Host returned an invalid credential")
		}
	} else if result.Token != "" {
		return app.AgentResult{}, errors.New("unexpected credential in Host response")
	}
	if (q.Action == "info" || q.Action == "add") && (result.Identity == nil || result.Identity.Validate() != nil ||
		(q.Action == "info" && result.Identity.ID != q.ID) || (q.Action == "add" && result.Identity.Type != q.Product)) {
		return app.AgentResult{}, errors.New("Host returned an invalid agent identity")
	}
	if q.Action == "list" {
		if result.Agents == nil {
			return app.AgentResult{}, errors.New("Host did not return an Agent permission list")
		}
		seen := make(map[string]bool, len(result.Agents))
		for _, row := range result.Agents {
			if seen[row.ID] {
				return app.AgentResult{}, errors.New("Host returned a duplicate Agent ID")
			}
			seen[row.ID] = true
		}
	}
	if q.Action == "rotate" || q.Action == "revoke" || q.Action == "remove" {
		var change struct {
			ID      string  `json:"agent_id"`
			Retired *string `json:"retired_generation"`
		}
		if json.Unmarshal(wire.Change, &change) != nil || change.ID != q.ID || !config.ValidClientID(change.ID) ||
			change.Retired == nil || (*change.Retired != "" && !config.ValidCredentialGeneration(*change.Retired)) {
			return app.AgentResult{Token: result.Token}, errors.New("invalid Host credential retirement response")
		}
		result.RegistrationChange = &app.AgentRegistrationChange{AgentID: change.ID, RetiredGeneration: *change.Retired}
	}
	if q.Action == "enforce_retirement" {
		var receipt struct {
			Instance   string `json:"host_instance"`
			Generation string `json:"credential_generation"`
			Pending    *int   `json:"pending_uses"`
		}
		if json.Unmarshal(wire.Retirement, &receipt) != nil || len(receipt.Instance) < 26 || len(receipt.Instance) > 128 ||
			strings.Trim(receipt.Instance, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" || receipt.Generation != q.Generation || receipt.Pending == nil || *receipt.Pending < 0 {
			return app.AgentResult{}, errors.New("invalid Host retirement acknowledgment")
		}
		result.HostRetirement = &app.HostRetirement{HostInstance: receipt.Instance, Generation: receipt.Generation, PendingUses: *receipt.Pending}
	}
	return result, nil
}

func agentManagementEndpoint(endpoint string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, errors.New("management endpoint requires HTTPS or an HTTP loopback IP")
	}
	return u, nil
}

// hostManagementTarget uses the existing local operator credential only for
// the implicit default Host. Explicit targets require an explicit credential.
func hostManagementTarget(ctx context.Context, endpoint, path string) (*url.URL, string, error) {
	address := endpoint
	if address == "" {
		address = defaultMCPEndpoint
	}
	u, err := agentManagementEndpoint(address)
	if err != nil {
		return nil, "", err
	}
	u.Path, u.RawPath = path, ""
	if target, ok := ctx.Value(attachedManagementKey{}).(*attachedManagement); ok {
		if target == nil || target.endpoint != endpoint || !config.IsManagementToken(target.token) {
			return nil, "", errors.New("management target differs from the active attachment")
		}
		return u, target.token, nil
	}
	var token string
	if endpoint == "" && os.Getenv(httpAuthTokenEnvVar) == "" {
		token, err = config.ReadLocalManagementToken()
	} else {
		token, err = explicitHTTPClientToken()
	}
	return u, token, err
}
