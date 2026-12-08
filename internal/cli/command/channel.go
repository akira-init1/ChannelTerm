package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func runChannel(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(output, `Usage: channelterm channel <action>
  create NAME serial PORT
  create NAME ssh USER@HOST [PORT]
  list [--plain | --json]
  info NAME
  rename CHANNEL_ID NEW_NAME [--previous-owner RETIRED_CHANNEL_ID]
  remove CHANNEL_ID
  show-to CHANNEL_ID AGENT_ID
  hide-from CHANNEL_ID AGENT_ID
  pin-ssh CHANNEL_ID SHA256_FINGERPRINT
  bind CHANNEL_ID SESSION_ID REGISTRATION_GENERATION [--endpoint MCP_URL]
  reload-terminal CHANNEL_ID [--endpoint MCP_URL]
  set-login POLICY_JSON_FILE [--endpoint MCP_URL]
  set-business POLICY_JSON_FILE [--endpoint MCP_URL]
  connect CHANNEL_ID [--endpoint MCP_URL]

Manage the saved catalog of the local Host account. Create and info return JSON. Use list --json for a catalog snapshot.
Use the ID returned by create for changes. Removing a definition leaves live Sessions alone.
Retired names remain reserved. Reassignment requires both the new and previous resource IDs.
Pin an SSH resource to its independently verified host key before binding it.
Use channelterm grants to inspect, grant or revoke business operations. The result is JSON.
After binding, reload-terminal publishes this Channel's [terminal_access] rule on its executing Host.
For bind, take session_id and registration_generation from list --json on the Host where you verified the device.`)
		return err
	}
	if args[0] == "connect" {
		endpoint := defaultMCPEndpoint
		if len(args) == 4 && args[2] == "--endpoint" && args[3] != "" {
			endpoint = args[3]
		} else if len(args) != 2 {
			return errors.New("channel connect requires CHANNEL_ID [--endpoint MCP_URL]")
		}
		if !config.ValidChannelID(args[1]) {
			return errors.New("expected an immutable SSH Channel ID")
		}
		client, _, err := connectMCPClient(ctx, endpoint)
		if err != nil {
			return err
		}
		defer client.Close()
		result, err := requestMCPTool(ctx, client, "channel_connect", map[string]any{"channel_id": args[1]})
		if err != nil {
			return err
		}
		var reply struct {
			ChannelID string `json:"channel_id"`
			Reused    *bool  `json:"reused"`
		}
		if err := decodeMCPContent("channel_connect", result.StructuredContent, &reply); err != nil || reply.ChannelID != args[1] || reply.Reused == nil {
			return errors.New("invalid saved SSH connection receipt")
		}
		return json.NewEncoder(output).Encode(reply)
	}
	if args[0] == "set-login" || args[0] == "set-business" {
		var endpoint string
		if len(args) == 4 && args[2] == "--endpoint" && args[3] != "" {
			endpoint = args[3]
		} else if len(args) != 2 {
			return fmt.Errorf("channel %s requires POLICY_JSON_FILE [--endpoint MCP_URL]", args[0])
		}
		if args[0] == "set-business" {
			return setChannelPolicy(ctx, endpoint, args[1], guiapi.ChannelBusinessPolicyPath, new(config.SSHBusinessPolicy))
		}

		return setChannelPolicy(ctx, endpoint, args[1], guiapi.ChannelLoginPolicyPath, new(app.ChannelLoginPolicy))
	}
	if args[0] == "bind" {
		if len(args) == 4 {
			return bindChannel(ctx, "", args[1], args[2], args[3])
		}
		if len(args) == 6 && args[4] == "--endpoint" && args[5] != "" {
			return bindChannel(ctx, args[5], args[1], args[2], args[3])
		}
		return errors.New("channel bind requires CHANNEL_ID SESSION_ID REGISTRATION_GENERATION [--endpoint MCP_URL]")
	}
	if args[0] == "reload-terminal" {
		var endpoint string
		if len(args) == 4 && args[2] == "--endpoint" && args[3] != "" {
			endpoint = args[3]
		} else if len(args) != 2 {
			return errors.New("channel reload-terminal requires CHANNEL_ID [--endpoint MCP_URL]")
		}
		if !config.ValidChannelID(args[1]) {
			return errors.New("expected an immutable Channel ID")
		}
		status, err := postChannelManagement(ctx, endpoint, guiapi.ChannelTerminalAccessPath, map[string]string{"channel_id": args[1]})
		if err != nil {
			return err
		}
		switch status {
		case http.StatusNoContent:
			_, err := fmt.Fprintf(output, "Executing Host published terminal permissions for %s.\n", args[1])
			return err
		case http.StatusConflict:
			return errors.New("this Host does not own the requested Channel registration")
		default:
			return fmt.Errorf("reload terminal permissions: HTTP %d; check the management credential and [terminal_access] rule", status)
		}
	}
	catalog, err := config.DefaultChannelCatalog()
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		return runChannelList(ctx, args[1:], input, output, catalog)
	case "info":
		if len(args) != 2 {
			break
		}
		channels, err := catalog.List()
		if err != nil {
			return err
		}
		for _, c := range channels {
			if c.Name == args[1] {
				return json.NewEncoder(output).Encode(c)
			}
		}
		return errors.New("Channel nickname not found")
	case "create":
		if len(args) != 4 && len(args) != 5 {
			break
		}
		var port int
		if len(args) == 5 {
			if args[2] != "ssh" {
				break
			}
			port, err = strconv.Atoi(args[4])
			if err != nil || port < 1 || port > 65535 {
				return errors.New("SSH port must be from 1 to 65535")
			}
		}
		resource, err := catalog.Create(ctx, args[1], args[2], args[3], port)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(resource)
	case "rename":
		if len(args) == 3 {
			return catalog.Rename(ctx, args[1], args[2], "")
		}
		if len(args) == 5 && args[3] == "--previous-owner" && args[4] != "" {
			return catalog.Rename(ctx, args[1], args[2], args[4])
		}
	case "remove":
		if len(args) == 2 {
			return catalog.Remove(ctx, args[1])
		}
	case "pin-ssh":
		if len(args) == 3 {
			return catalog.PinSSHHostKey(ctx, args[1], args[2])
		}
	case "show-to", "hide-from":
		if len(args) != 3 {
			break
		}
		visible := args[0] == "show-to"
		store, err := config.DefaultClientStore()
		if err != nil {
			return err
		}
		return catalog.SetVisibility(ctx, store, args[1], args[2], visible)
	}
	return errors.New("invalid channel arguments; see channel --help")
}

func setChannelPolicy(ctx context.Context, endpoint, path, route string, policy any) error {
	if err := readChannelRequest(path, policy); err != nil {
		return err
	}
	status, err := postChannelManagement(ctx, endpoint, route, policy)
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("publish Channel policy: HTTP %d; check executor identity, issuance, pinned target and file root", status)
	}
	return nil
}

func readChannelRequest(path string, policy any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (32<<10)+1))
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if len(data) > 32<<10 || d.Decode(policy) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid Channel management JSON")
	}
	return nil
}

func bindChannel(ctx context.Context, endpoint, id, sessionID, generation string) error {
	status, err := postChannelManagement(ctx, endpoint, guiapi.ChannelBindingPath, guiapi.ChannelBindingRequest{ChannelID: id, SessionID: sessionID, Generation: generation})
	if err != nil {
		return err
	}
	if status != http.StatusNoContent {
		return fmt.Errorf("bind Channel: HTTP %d; check management credentials, the endpoint, pinned SSH host key and current Session registration", status)
	}
	return nil
}

func postChannelManagement(ctx context.Context, endpoint, path string, request any) (int, error) {
	resp, err := channelManagementRequest(ctx, endpoint, path, request)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func channelManagementRequest(ctx context.Context, endpoint, path string, request any) (*http.Response, error) {
	u, token, err := hostManagementTarget(ctx, endpoint, path)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return client.Do(req)
}

// runGrants addresses the selected execution Host for every resource lifetime.
func runGrants(ctx context.Context, args []string, output io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(output, "Usage: channelterm grants REQUEST_JSON_FILE [--endpoint MCP_URL]\nInspect, grant or revoke an Agent's business operations on this Host. Results are JSON. Select one channel_id, session_id or ssh_profile.")
		return err
	}
	var endpoint string
	if len(args) == 3 && args[1] == "--endpoint" && args[2] != "" {
		endpoint = args[2]
	} else if len(args) != 1 {
		return errors.New("expected grants REQUEST_JSON_FILE [--endpoint MCP_URL]")
	}
	var request app.BusinessGrantRequest
	if err := readChannelRequest(args[0], &request); err != nil {
		return err
	}
	state, err := requestBusinessGrants(ctx, endpoint, request)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(state)
}

type grantRejection struct{ status int }

func (e *grantRejection) Error() string {
	if e.status == http.StatusConflict {
		return "reviewed registration, ownership or permissions changed (HTTP 409); refresh and review"
	}
	return fmt.Sprintf("Channel grant request rejected (HTTP %d). Verify the executing Host, management identity, reviewed subject and grant scope", e.status)
}

func requestBusinessGrants(ctx context.Context, endpoint string, request app.BusinessGrantRequest) (state app.BusinessGrantView, err error) {
	response, err := channelManagementRequest(ctx, endpoint, guiapi.BusinessGrantsPath, request)
	if err != nil {
		return state, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return state, &grantRejection{response.StatusCode}
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
	if decoder.Decode(&state) != nil || decoder.Decode(new(any)) != io.EOF || state.Channel.ID != request.ChannelID || state.SessionID != request.SessionID || state.SSHProfile != request.SSHProfile || state.AgentID != request.AgentID || !config.ValidCredentialGeneration(state.Generation) || state.Effective == nil {
		return state, errors.New("invalid Channel grant response")
	}
	return state, nil
}
