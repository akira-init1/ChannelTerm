// Package mcp adapts ChannelTerm Tools to the Model Context Protocol.
//
// This package is a protocol boundary. It adapts the protocol-neutral Tool
// Registry and application error semantics. It never owns, creates, or accesses
// a terminal Transport.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	// ErrNilRegistry is returned when an MCP Server has no Tool Registry to adapt.
	ErrNilRegistry = errors.New("tool registry must not be nil")
	// ErrRequiredCursor is returned when an MCP wait tool has no cursor.
	ErrRequiredCursor = errors.New("cursor is required for wait tools")
)

const serverInstructions = `cterm means ChannelTerm. terminal_list_sessions lists Sessions. Terminal writers: client_instance + captured terminal_control. Reads/SSH files: ordinary arguments. Raw keys: begin/renew/end; never retry interrupted input. Bash: terminal_exec; keys: terminal_write. Files: file_transfer; CLI: terminal_wait_file_transfer. For discovered devices: terminal_get_connection_decision; ask requires approval. terminal_close closes the Session for all clients. Lease and file-transfer controls are not for normal use.`

// NewServer creates an MCP Server backed by registry and reports version in
// protocol implementation metadata. An empty version is reported as devel.
//
// The returned Server has no ownership of registry or of the Sessions reached
// through it. In particular, disconnecting an MCP client only closes the MCP
// connection; the embedding application decides when shared Sessions close.
func NewServer(registry *tool.Registry, version string) (*protocol.Server, error) {
	return newServer(registry, version, false)
}

// newServer advertises HTTP-only behavior only when composed with its lifetime adapter.
func newServer(registry *tool.Registry, version string, httpTransport bool) (*protocol.Server, error) {
	adapter, err := newAdapter(registry)
	if err != nil {
		return nil, err
	}
	version = strings.TrimSpace(version)
	if version == "" {
		version = "devel"
	}
	server := protocol.NewServer(&protocol.Implementation{
		Name:        "channelterm",
		Title:       "ChannelTerm",
		Description: "Operate active ChannelTerm terminal sessions and inspect local devices.",
		Version:     version,
	}, &protocol.ServerOptions{
		Capabilities: &protocol.ServerCapabilities{Tools: &protocol.ToolCapabilities{}},
		Instructions: serverInstructions,
	})
	for _, exposed := range adapter.exposed {
		exposed := exposed
		var metadata protocol.Meta
		if httpTransport && exposed.name == "terminal_enter_uboot" {
			metadata = protocol.Meta{"io.channelterm/uboot-http-cancellation": 1}
		}
		server.AddTool(&protocol.Tool{
			Meta:         metadata,
			Name:         exposed.name,
			Title:        exposed.title,
			Description:  exposed.description,
			InputSchema:  exposed.schema,
			OutputSchema: exposed.outputSchema,
			Annotations:  exposed.annotations,
		}, adapter.handler(exposed, httpTransport))
	}
	return server, nil
}

// NewStreamableHTTPHandler creates a stateless Streamable HTTP handler backed
// by registry and reporting version in MCP implementation metadata.
//
// The handler returns the same MCP Server for every request, so HTTP and stdio
// expose the identical Tool Registry. Stateless mode is required for current
// MCP HTTP clients and makes an interrupted request release only its temporary
// protocol session; it never closes Registry-owned terminal Sessions.
func NewStreamableHTTPHandler(registry *tool.Registry, version string) (http.Handler, error) {
	server, err := newServer(registry, version, true)
	if err != nil {
		return nil, err
	}
	handler := protocol.NewStreamableHTTPHandler(func(*http.Request) *protocol.Server {
		return server
	}, &protocol.StreamableHTTPOptions{
		Stateless:                    true,
		PropagateRequestCancellation: true,
	})
	compatible := repairCancellationNotificationMetadata(handler)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The SDK preserves context values for legacy stateless calls, but only
		// propagates HTTP cancellation with protocol versions >= 2026-07-28.
		// Retain this request's lifetime for the bounded U-Boot call below.
		ctx := context.WithValue(r.Context(), httpRequestContextKey{}, r.Context())
		compatible.ServeHTTP(w, r.WithContext(ctx))
	}), nil
}

type httpRequestContextKey struct{}

const maxCancellationNotificationBytes = 64 * 1024

// repairCancellationNotificationMetadata supplies metadata omitted by the MCP
// Go SDK v1.7 client when it cancels a >= 2026-07-28 Streamable HTTP request.
// Without this narrow compatibility repair, the SDK server rejects its own
// notifications/cancelled message with HTTP 400 and the client permanently
// marks an otherwise healthy attachment connection as failed.
func repairCancellationNotificationMetadata(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost ||
			request.Header.Get("Mcp-Method") != "notifications/cancelled" ||
			request.Header.Get("Mcp-Protocol-Version") < "2026-07-28" ||
			request.ContentLength < 0 || request.ContentLength > maxCancellationNotificationBytes {
			next.ServeHTTP(response, request)
			return
		}

		body, err := io.ReadAll(request.Body)
		if err != nil {
			http.Error(response, "failed to read cancellation notification", http.StatusBadRequest)
			return
		}
		request.Body = io.NopCloser(bytes.NewReader(body))
		var envelope map[string]json.RawMessage
		if json.Unmarshal(body, &envelope) != nil {
			next.ServeHTTP(response, request)
			return
		}
		var method string
		if json.Unmarshal(envelope["method"], &method) != nil || method != "notifications/cancelled" {
			next.ServeHTTP(response, request)
			return
		}
		var params map[string]json.RawMessage
		if json.Unmarshal(envelope["params"], &params) != nil {
			next.ServeHTTP(response, request)
			return
		}
		var metadata map[string]json.RawMessage
		if rawMetadata, ok := params["_meta"]; ok {
			if json.Unmarshal(rawMetadata, &metadata) != nil {
				next.ServeHTTP(response, request)
				return
			}
		} else {
			metadata = make(map[string]json.RawMessage)
		}
		if _, ok := metadata[protocol.MetaKeyProtocolVersion]; ok {
			next.ServeHTTP(response, request)
			return
		}
		version, err := json.Marshal(request.Header.Get("Mcp-Protocol-Version"))
		if err != nil {
			next.ServeHTTP(response, request)
			return
		}
		metadata[protocol.MetaKeyProtocolVersion] = version
		encodedMetadata, err := json.Marshal(metadata)
		if err != nil {
			next.ServeHTTP(response, request)
			return
		}
		params["_meta"] = encodedMetadata
		encodedParams, err := json.Marshal(params)
		if err != nil {
			next.ServeHTTP(response, request)
			return
		}
		envelope["params"] = encodedParams
		repaired, err := json.Marshal(envelope)
		if err != nil {
			next.ServeHTTP(response, request)
			return
		}
		request.Body = io.NopCloser(bytes.NewReader(repaired))
		request.ContentLength = int64(len(repaired))
		next.ServeHTTP(response, request)
	})
}

// Run serves one MCP client over transport until it disconnects or ctx ends.
// version is exposed through MCP implementation metadata.
//
// A normal client disconnect and context cancellation are successful shutdowns.
// Run deliberately does not close registry or its Sessions, because both can be
// shared with CLI or future GUI callers outside this protocol adapter.
func Run(ctx context.Context, registry *tool.Registry, version string, transport protocol.Transport) error {
	server, err := NewServer(registry, version)
	if err != nil {
		return err
	}
	if err := server.Run(ctx, transport); err != nil && !isNormalDisconnect(err) {
		return fmt.Errorf("run MCP server: %w", err)
	}
	return nil
}

// isNormalDisconnect recognizes both direct EOF and the SDK's current wrapped
// EOF form. The latter is returned when a stdio client closes input while the
// SDK is concurrently finishing a request.
func isNormalDisconnect(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "server is closing: EOF")
}

type adapter struct {
	registry *tool.Registry
	exposed  []exposedTool
}

type exposedTool struct {
	name          string
	title         string
	target        string
	description   string
	schema        tool.InputSchema
	outputSchema  jsonSchema
	annotations   *protocol.ToolAnnotations
	requireCursor bool
}

// newAdapter records the public MCP names and their Registry targets.
// terminal_wait reuses terminal_read's implementation while requiring a cursor,
// so waiting does not duplicate the underlying Tool logic.
func newAdapter(registry *tool.Registry) (*adapter, error) {
	if registry == nil {
		return nil, ErrNilRegistry
	}
	lookup := func(name string) (tool.Tool, error) {
		registered, ok := registry.Get(name)
		if !ok {
			return nil, fmt.Errorf("required tool %q is not registered", name)
		}
		return registered, nil
	}
	list, err := lookup("terminal_list_sessions")
	if err != nil {
		return nil, err
	}
	read, err := lookup("terminal_read")
	if err != nil {
		return nil, err
	}
	readActivity, err := lookup("terminal_read_activity")
	if err != nil {
		return nil, err
	}
	readEvents, err := lookup("terminal_session_events")
	if err != nil {
		return nil, err
	}
	waitFileTransfer, err := lookup("terminal_wait_file_transfer")
	if err != nil {
		return nil, err
	}
	attachSession, err := lookup("terminal_session_attach")
	if err != nil {
		return nil, err
	}
	detachSession, err := lookup("terminal_session_detach")
	if err != nil {
		return nil, err
	}
	reportFileTransfer, err := lookup("terminal_report_file_transfer")
	if err != nil {
		return nil, err
	}
	executeCommand, err := lookup("terminal_exec")
	if err != nil {
		return nil, err
	}
	write, err := lookup("terminal_write")
	if err != nil {
		return nil, err
	}
	writeLeased, err := lookup("terminal_write_leased")
	if err != nil {
		return nil, err
	}
	acquireLease, err := lookup("terminal_acquire_lease")
	if err != nil {
		return nil, err
	}
	renewLease, err := lookup("terminal_renew_lease")
	if err != nil {
		return nil, err
	}
	beginFileTransferCancel, err := lookup("terminal_begin_file_transfer_cancel")
	if err != nil {
		return nil, err
	}
	resolveFileTransferCancel, err := lookup("terminal_resolve_file_transfer_cancel")
	if err != nil {
		return nil, err
	}
	fileTransferCheckpoint, err := lookup("terminal_file_transfer_checkpoint")
	if err != nil {
		return nil, err
	}
	releaseLease, err := lookup("terminal_release_lease")
	if err != nil {
		return nil, err
	}
	open, err := lookup("terminal_open_serial")
	if err != nil {
		return nil, err
	}
	listSerialPorts, err := lookup("terminal_list_serial_ports")
	if err != nil {
		return nil, err
	}
	listDevices, err := lookup("terminal_list_devices")
	if err != nil {
		return nil, err
	}
	readDeviceEvents, err := lookup("terminal_read_device_events")
	if err != nil {
		return nil, err
	}
	connectionDecision, err := lookup("terminal_get_connection_decision")
	if err != nil {
		return nil, err
	}
	closeTool, err := lookup("terminal_close")
	if err != nil {
		return nil, err
	}
	exposed := []exposedTool{
		{name: "terminal_list_sessions", target: list.Name(), description: list.Description(), schema: list.InputSchema()},
		{name: "terminal_read", target: read.Name(), description: read.Description(), schema: read.InputSchema()},
		{name: "terminal_read_activity", target: readActivity.Name(), description: readActivity.Description(), schema: readActivity.InputSchema()},
		{name: "terminal_session_events", target: readEvents.Name(), description: readEvents.Description(), schema: readEvents.InputSchema()},
		{name: "terminal_wait_file_transfer", target: waitFileTransfer.Name(), description: waitFileTransfer.Description(), schema: waitFileTransfer.InputSchema(), requireCursor: true},
		{name: "terminal_session_attach", target: attachSession.Name(), description: attachSession.Description(), schema: attachSession.InputSchema()},
		{name: "terminal_session_detach", target: detachSession.Name(), description: detachSession.Description(), schema: detachSession.InputSchema()},
		{name: "terminal_report_file_transfer", target: reportFileTransfer.Name(), description: reportFileTransfer.Description(), schema: reportFileTransfer.InputSchema()},
		{name: "terminal_exec", target: executeCommand.Name(), description: executeCommand.Description(), schema: executeCommand.InputSchema()},
		{name: "terminal_write", target: write.Name(), description: write.Description(), schema: write.InputSchema()},
		{name: "terminal_write_leased", target: writeLeased.Name(), description: writeLeased.Description(), schema: writeLeased.InputSchema()},
		{name: "terminal_acquire_lease", target: acquireLease.Name(), description: acquireLease.Description(), schema: acquireLease.InputSchema()},
		{name: "terminal_renew_lease", target: renewLease.Name(), description: renewLease.Description(), schema: renewLease.InputSchema()},
		{name: "terminal_begin_file_transfer_cancel", target: beginFileTransferCancel.Name(), description: beginFileTransferCancel.Description(), schema: beginFileTransferCancel.InputSchema()},
		{name: "terminal_resolve_file_transfer_cancel", target: resolveFileTransferCancel.Name(), description: resolveFileTransferCancel.Description(), schema: resolveFileTransferCancel.InputSchema()},
		{name: "terminal_file_transfer_checkpoint", target: fileTransferCheckpoint.Name(), description: fileTransferCheckpoint.Description(), schema: fileTransferCheckpoint.InputSchema()},
		{name: "terminal_release_lease", target: releaseLease.Name(), description: releaseLease.Description(), schema: releaseLease.InputSchema()},
		{name: "terminal_wait", target: read.Name(), description: "Wait only for terminal output bytes after a known cursor; use terminal_read without cursor for an immediate snapshot. This does not return file-transfer status; use terminal_wait_file_transfer for transfer completion or cancellation.", schema: waitSchema(read.InputSchema()), requireCursor: true},
		{name: "terminal_wait_activity", target: readActivity.Name(), description: "Wait for Session activity events after a known cursor; use terminal_read_activity without cursor for an immediate snapshot.", schema: waitSchema(readActivity.InputSchema()), requireCursor: true},
		{name: "terminal_open_serial", target: open.Name(), description: open.Description(), schema: open.InputSchema()},
		{name: "terminal_list_serial_ports", target: listSerialPorts.Name(), description: listSerialPorts.Description(), schema: listSerialPorts.InputSchema()},
		{name: "terminal_list_devices", target: listDevices.Name(), description: listDevices.Description(), schema: listDevices.InputSchema()},
		{name: "terminal_read_device_events", target: readDeviceEvents.Name(), description: readDeviceEvents.Description(), schema: readDeviceEvents.InputSchema()},
		{name: "terminal_wait_device_event", target: readDeviceEvents.Name(), description: "Wait for a device appearance or disappearance event after a known cursor; use terminal_read_device_events without cursor for an immediate snapshot. After appeared, call terminal_get_connection_decision before terminal_open_serial.", schema: waitSchema(readDeviceEvents.InputSchema()), requireCursor: true},
		{name: "terminal_get_connection_decision", target: connectionDecision.Name(), description: connectionDecision.Description(), schema: connectionDecision.InputSchema()},
		{name: "terminal_close", target: closeTool.Name(), description: closeTool.Description(), schema: closeTool.InputSchema()},
	}
	for _, name := range []string{"channel_list", "channel_info", "channel_connect", "authorization_request", "host_idle_status", "terminal_control", "client_instance", "file_transfer_list", "file_transfer", "terminal_enter_uboot", "terminal_export_diagnostics", "terminal_read_diagnostic", "debug_start", "debug_command", "debug_events", "debug_stop", "debug_overview", "debug_observation_register", "debug_observation_report", "debug_bridge_list", "debug_bridge_start", "debug_bridge_status", "debug_bridge_renew", "debug_bridge_close", "debug_bridge_restore", "debug_bridge_report"} {
		if registered, ok := registry.Get(name); ok {
			exposed = append(exposed, exposedTool{name: name, target: name, description: registered.Description(), schema: registered.InputSchema()})
		}
	}
	for index := range exposed {
		outputSchema, ok := terminalOutputSchema(exposed[index].name)
		if !ok {
			return nil, fmt.Errorf("required MCP output schema %q is not registered", exposed[index].name)
		}
		exposed[index].outputSchema = outputSchema
		annotations, ok := terminalToolAnnotations(exposed[index].name)
		if !ok {
			return nil, fmt.Errorf("required MCP annotations %q are not registered", exposed[index].name)
		}
		exposed[index].annotations = annotations
		title, ok := terminalToolTitle(exposed[index].name)
		if !ok {
			return nil, fmt.Errorf("required MCP title %q is not registered", exposed[index].name)
		}
		exposed[index].title = title
	}
	return &adapter{registry: registry, exposed: exposed}, nil
}

// waitSchema adds cursor to the required fields without changing the Tool's
// schema, because terminal_wait must never silently degrade into a recent read.
func waitSchema(schema tool.InputSchema) tool.InputSchema {
	required := append([]string(nil), schema.Required...)
	for _, field := range required {
		if field == "cursor" {
			return schema
		}
	}
	schema.Required = append(required, "cursor")
	return schema
}

// handler converts one MCP request to a Registry call and returns all Tool
// failures as MCP tool results. This keeps recoverable terminal errors visible
// to an Agent instead of hiding them behind a protocol-level JSON-RPC failure.
func (a *adapter) handler(exposed exposedTool, httpTransport bool) protocol.ToolHandler {
	return func(ctx context.Context, request *protocol.CallToolRequest) (response *protocol.CallToolResult, responseErr error) {
		ctx, finish := app.BeginAgentActivity(ctx, exposed.name)
		var callErr error
		defer func() { finish(activityOutcome(response, responseErr, callErr)) }()
		switch exposed.name {
		case "terminal_enter_uboot", "terminal_control", "terminal_read", "terminal_wait",
			"terminal_read_activity", "terminal_wait_activity", "terminal_session_events",
			"terminal_read_device_events", "terminal_wait_device_event", "terminal_wait_file_transfer", "file_transfer":
			if original, ok := ctx.Value(httpRequestContextKey{}).(context.Context); ok {
				// Cancellation notifications cannot find a different ephemeral
				// stateless session. Tie only this operation to its original HTTP
				// request; do not stop the shared Session or another client's work.
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				stop := context.AfterFunc(original, cancel)
				defer stop()
				defer cancel()
				if original.Err() != nil {
					cancel()
				}
			}
		}
		if httpTransport {
			ctx = app.ExternalControl(ctx)
		} else {
			ctx = app.WithStdioObserver(ctx)
		}
		var input json.RawMessage
		if request != nil && request.Params != nil {
			input = request.Params.Arguments
			observeActivityInput(ctx, exposed, input)
			if raw, ok := request.Params.Meta["io.channelterm/control"]; ok {
				encoded, err := json.Marshal(raw)
				var proof app.ControlProof
				if err != nil || len(encoded) > 512 || json.Unmarshal(encoded, &proof) != nil || proof.Version == "" || len(proof.Version) > 128 || len(proof.OperationID) > 128 {
					return errorResult(exposed.name, app.ErrControlRequired), nil
				}
				ctx = app.WithControlProof(ctx, proof)
			}
			if raw, ok := request.Params.Meta["io.channelterm/instance"]; ok {
				encoded, err := json.Marshal(raw)
				var proof app.InstanceProof
				if err != nil || len(encoded) > 512 || json.Unmarshal(encoded, &proof) != nil || proof.ID == "" || proof.Secret == "" {
					return errorResult(exposed.name, app.ErrClientInstanceInput), nil
				}
				ctx = app.WithInstanceProof(ctx, proof)
			}
		}
		if exposed.requireCursor {
			if err := validateWaitInput(exposed.name, input); err != nil {
				return errorResult(exposed.name, err), nil
			}
		}
		result, err := a.registry.Call(ctx, exposed.target, input)
		callErr = err
		observeActivityResult(ctx, exposed.name, result)
		if err != nil {
			failure := errorResult(exposed.name, err)
			if result != nil {
				failure.StructuredContent.(map[string]any)["result"] = result
			}
			return failure, nil
		}
		return successResult(result)
	}
}

// validateWaitInput gives a clear error before terminal_read could interpret an
// absent cursor as a non-blocking recent-output request.
func validateWaitInput(toolName string, input json.RawMessage) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return fmt.Errorf("decode %s input: %w", toolName, err)
	}
	cursor, ok := fields["cursor"]
	if !ok || string(cursor) == "null" {
		return ErrRequiredCursor
	}
	return nil
}

// successResult supplies both structured data and readable JSON text for MCP
// clients that use either result representation.
func successResult(result tool.Result) (*protocol.CallToolResult, error) {
	encoded, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("encode tool result: %w", err)
	}
	return &protocol.CallToolResult{
		Content:           []protocol.Content{&protocol.TextContent{Text: string(encoded)}},
		StructuredContent: result,
	}, nil
}

// errorResult preserves the underlying error in concise Agent-facing text.
func errorResult(name string, err error) *protocol.CallToolResult {
	code := "tool_error"
	var classified interface{ ErrorCode() string }
	switch {
	case errors.Is(err, app.ErrChannelDisconnected):
		code = "channel_disconnected"
	case errors.Is(err, app.ErrSessionBusy), errors.Is(err, config.ErrChannelOwned):
		code = "resource_busy"
	case errors.Is(err, app.ErrSessionNotFound):
		code = "session_not_found"
	case errors.Is(err, app.ErrValveClosed):
		code = "valve_closed"
	case errors.Is(err, app.ErrManualOnly):
		code = "manual_only"
	case errors.Is(err, app.ErrHostDraining):
		code = "host_draining"
	case errors.Is(err, app.ErrIdleRegistration):
		code = "instance_required"
	case errors.Is(err, app.ErrControlRequired):
		code = "control_required"
	case errors.Is(err, app.ErrControlStale):
		code = "control_stale"
	case errors.Is(err, app.ErrControlBusy):
		code = "control_busy"
	case errors.Is(err, app.ErrAgentPaused):
		code = "ai_paused"
	case errors.Is(err, app.ErrControlInterrupted):
		code = "user_interrupted"
	case errors.As(err, &classified):
		code = classified.ErrorCode()
	case errors.Is(err, app.ErrClientPermissionDenied):
		code = "permission_denied"
	case errors.Is(err, app.ErrClientInstance):
		code = "instance_unavailable"
	case errors.Is(err, app.ErrClientInstanceInput):
		code = "invalid_input"
	case errors.Is(err, app.ErrClientInstanceLimit):
		code = "capacity"
	case errors.Is(err, context.DeadlineExceeded):
		code = "timeout"
	case errors.Is(err, context.Canceled):
		code = "cancelled"
	case errors.Is(err, io.EOF):
		code = "session_closed"
	}
	message := err.Error()
	switch {
	case errors.Is(err, app.ErrChannelDisconnected):
		message += ". Check channel_info for connection permission or ask the operator to connect and bind this Channel."
	case errors.Is(err, app.ErrManagedDebugTargetRequired):
		message = "Local managed GDB requires a local operator or an unscoped human manager. Agent target-scoped debugging is unavailable."
	case errors.Is(err, app.ErrRSPGrantRequired):
		message += ". Ask the operator to verify RSP bridge access on this serial registration."
	case errors.Is(err, app.ErrTerminalBootGrantRequired):
		message += ". Ask the operator to verify boot operation access on this serial registration."
	case errors.Is(err, app.ErrTerminalExecGrantRequired):
		message += ". Ask the operator to publish managed command permission for this credential on the executing Host."
	case errors.Is(err, app.ErrTerminalWriteGrantRequired):
		message += ". Ask the operator to publish terminal write permission for this credential on the executing Host."
	case errors.Is(err, app.ErrCollaborationRequired):
		message += ". Ask the operator to review collaboration before issuing new input."
	case errors.Is(err, app.ErrDevicePermissionDenied):
		message += ". Ask the Host operator to open AI Integration > Agent identities > Agent permissions, or run channelterm clients grant <CLIENT_ID> on the target Host. Wait for confirmation before issuing a new request."
	case errors.Is(err, app.ErrClientPermissionDenied):
		switch name {
		case "terminal_enter_uboot":
			message += ". Verify boot operation permission, command permission for reboot mode, and terminal read permission for capture."
		case "terminal_write", "terminal_write_leased", "terminal_acquire_lease", "terminal_renew_lease", "terminal_release_lease":
			message += ". Ask the operator to verify terminal write permission for this credential and registration on the executing Host."
		case "terminal_read", "terminal_wait", "terminal_read_activity", "terminal_wait_activity", "terminal_session_events", "terminal_session_attach", "terminal_session_detach", "terminal_wait_file_transfer", "terminal_read_diagnostic":
			message += ". Ask the operator to verify access to this registration on the executing Host."
		case "file_transfer":
			message += ". Verify the Agent issuance, selected resource, file root, protocol and direction on the executing Host."
		case "channel_connect":
			message += ". Verify the Agent credential and the connection policy for the pinned SSH account on the designated Host."
		default:
			message += ". Verify the current credential, resource registration and operation grant on the executing Host."
		}
	case errors.Is(err, app.ErrAgentPaused), errors.Is(err, app.ErrControlInterrupted):
		message += ". The controlling human can resume AI operations in the Session status bar or with Ctrl+] a in their CLI attachment."
	case errors.Is(err, app.ErrLeaseNotOwned), errors.Is(err, app.ErrSessionBusy), errors.Is(err, app.ErrControlBusy):
		message += ". Check Session details or terminal_control status. Wait for the holder or recovery to finish; do not replay input."
	}
	detail := map[string]any{"code": code, "tool": name, "message": message}
	// Only the positive, pre-dispatch decision from saved SSH read admission
	// permits suggesting a grant. Joined errors can describe partial effects.
	if code == "permission_denied" {
		detail["requestable"] = false
		switch {
		case err == app.ErrRequestableSSHRead:
			detail["requestable"] = true
			detail["required_operation"] = "terminal.read"
		case errors.Is(err, app.ErrDevicePermissionDenied):
			detail["reason"] = "write_ceiling"
		case errors.Is(err, app.ErrCollaborationRequired):
			detail["reason"] = "collaboration_required"
		}
	}
	switch code {
	case "control_required", "control_stale", "control_busy", "ai_paused", "user_interrupted":
		detail["retry_allowed"] = false
	}
	return &protocol.CallToolResult{
		StructuredContent: map[string]any{"error": detail},
		Content:           []protocol.Content{&protocol.TextContent{Text: fmt.Sprintf("%s failed: %s", name, message)}},
		IsError:           true,
	}
}
