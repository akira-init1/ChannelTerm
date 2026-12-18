package mcp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ProxyHost manages the one local endpoint selected for this stdio process.
// CheckStartup returns the endpoint and whether it is already running, or
// rejects an endpoint that the proxy cannot start.
type ProxyHost interface {
	CheckStartup(context.Context) (endpoint string, running bool, err error)
	// StartApproved must recheck the approved endpoint against local settings.
	StartApproved(context.Context, string) error
}

// RunProxy serves the forwarded catalog plus the local host_start tool.
func RunProxy(ctx context.Context, catalog *tool.Registry, version string, transport protocol.Transport, forward protocol.ToolHandler, host ProxyHost) error {
	if forward == nil || host == nil {
		return errors.New("missing shared MCP proxy handler")
	}
	server, err := newServer(catalog, version, forward)
	if err != nil {
		return err
	}
	startup := &hostStartup{host: host}
	server.AddTool(&protocol.Tool{
		Name: "host_start", Title: "Request local Host startup",
		Description:  "Only when the user asks to start ChannelTerm. Request one-time approval in the MCP client to start the configured local HTTP Host. Never retry automatically. After success call terminal_list_sessions before using a Session.",
		InputSchema:  map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		OutputSchema: objectSchema(map[string]jsonSchema{"endpoint": stringSchema(), "status": stringSchema("running")}, "endpoint", "status"),
		Annotations:  &protocol.ToolAnnotations{DestructiveHint: boolPointer(false), OpenWorldHint: boolPointer(false)},
	}, startup.call)
	if err := server.Run(ctx, transport); err != nil && !isNormalDisconnect(err) {
		return fmt.Errorf("run shared MCP proxy: %w", err)
	}
	return nil
}

// Each RunProxy serves one stdio client. The SDK delivers InputRequests as
// a client prompt on legacy connections and as a second round trip on newer
// ones. Bind that reply to a single pending request, never to tool arguments.
type hostStartup struct {
	host     ProxyHost
	mu       sync.Mutex
	state    string
	endpoint string
	expires  time.Time
}

func (s *hostStartup) call(ctx context.Context, req *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
	var args map[string]json.RawMessage
	raw := req.Params.Arguments
	if len(raw) > 0 && (json.Unmarshal(raw, &args) != nil || args == nil || len(args) > 0) {
		return ToolFailure("host_start", "invalid_input", "host_start takes no arguments. Only the MCP client can confirm startup."), nil
	}
	if !s.mu.TryLock() {
		return ToolFailure("host_start", "startup_pending", "Another startup request is in progress."), nil
	}
	defer s.mu.Unlock()
	if req.Params.RequestState != "" || req.Params.InputResponses != nil {
		return s.finish(ctx, req.Params)
	}
	if s.state != "" && time.Now().Before(s.expires) {
		return ToolFailure("host_start", "startup_pending", "A startup confirmation is already pending."), nil
	}
	endpoint, running, err := s.host.CheckStartup(ctx)
	if err != nil {
		return errorResult("host_start", err), nil
	}
	if running {
		return runningHost(endpoint)
	}
	caps := req.ClientCapabilities()
	if caps == nil || caps.Elicitation == nil || (caps.Elicitation.Form == nil && caps.Elicitation.URL != nil) {
		return ToolFailure("host_start", "confirmation_unavailable", "This client cannot confirm startup. Ask the user to run cterm mcp start locally. Do not run it for them."), nil
	}
	s.state = rand.Text()
	s.endpoint = endpoint
	s.expires = time.Now().Add(2 * time.Minute)
	form := &protocol.ElicitParams{
		Mode:    "form",
		Message: fmt.Sprintf("Start the local ChannelTerm HTTP Host at %s once? This allows authenticated clients to use the Host. No serial or SSH session will be opened.", endpoint),
		RequestedSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"start": map[string]any{"type": "boolean", "title": "Allow this one startup"},
			},
			"required": []string{"start"},
		},
	}
	return &protocol.CallToolResult{RequestState: s.state, InputRequests: protocol.InputRequestMap{"confirm": form}}, nil
}

// Consume the matching challenge before acting, even on denial or a failed
// launch. A replay or a late reply must never start a second Host.
func (s *hostStartup) finish(ctx context.Context, params *protocol.CallToolParamsRaw) (*protocol.CallToolResult, error) {
	if s.state == "" || params.RequestState != s.state || !time.Now().Before(s.expires) {
		return ToolFailure("host_start", "invalid_confirmation", "Startup confirmation is missing, expired or already used."), nil
	}
	s.state = ""
	response, _ := params.InputResponses["confirm"].(*protocol.ElicitResult)
	if len(params.InputResponses) != 1 || response == nil || response.Action != "accept" || response.Content["start"] != true {
		return ToolFailure("host_start", "startup_declined", "Host startup was not approved. Stop and wait for the user."), nil
	}
	if err := ctx.Err(); err != nil {
		return errorResult("host_start", err), nil
	}
	if err := s.host.StartApproved(ctx, s.endpoint); err != nil {
		return errorResult("host_start", err), nil
	}
	return runningHost(s.endpoint)
}

func runningHost(endpoint string) (*protocol.CallToolResult, error) {
	return successResult(tool.Result{"endpoint": endpoint, "status": "running"})
}
