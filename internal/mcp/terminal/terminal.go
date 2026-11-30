// Package terminal exposes Session operations as protocol-neutral Tools.
//
// Transport-specific open tools and transport-neutral Session tools translate
// structured input to application use cases. They retain no transport objects
// or lifecycle orchestration; internal/core/app owns access to active Sessions.
package terminal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
	"github.com/akira-init1/ChannelTerm/internal/core/device"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

const (
	maxWaitTimeout                = 24 * time.Hour
	defaultTerminalCommandTimeout = 30 * time.Second
	activeSessionIDDescription    = "Active Session ID or short reference."
)

var (
	// ErrNilSessionManager is returned when terminal tools have no Session owner.
	ErrNilSessionManager = app.ErrNilSessionManager
	// ErrSessionIDRequired is returned when a session operation omits its ID.
	ErrSessionIDRequired = errors.New("session_id is required")
	// ErrSessionNotFound is returned when no active Session has the supplied ID.
	ErrSessionNotFound = app.ErrSessionNotFound
	// ErrInvalidEncoding is returned when a tool requests an unsupported byte encoding.
	ErrInvalidEncoding = errors.New("encoding must be utf8, hex, or base64")
	// ErrInvalidUTF8Output is returned instead of silently replacing invalid terminal bytes in a text response.
	ErrInvalidUTF8Output = errors.New("terminal output is not valid UTF-8; use hex or base64 encoding")
	// ErrInvalidWaitTimeout is returned when timeout_ms is zero or negative.
	ErrInvalidWaitTimeout = errors.New("timeout_ms must be positive")
	// ErrWaitTimeoutTooLarge is returned when timeout_ms exceeds the accepted bound.
	ErrWaitTimeoutTooLarge = errors.New("timeout_ms exceeds the maximum of 24 hours")
	// ErrTimeoutRequiresCursor is returned when timeout_ms is sent to terminal_read without a cursor wait.
	ErrTimeoutRequiresCursor = errors.New("timeout_ms requires a cursor")
	// ErrFileTransferWaitCursorRequired is returned when a file-transfer wait
	// omits the event cursor that separates an earlier transfer from the one
	// being observed.
	ErrFileTransferWaitCursorRequired = errors.New("cursor is required to wait for a file-transfer result")
	// ErrFileTransferWaitIDRequired is returned when a file-transfer wait cannot
	// correlate terminal and lease-release events to one transfer.
	ErrFileTransferWaitIDRequired = errors.New("transfer_id is required to wait for a file-transfer result")
	// ErrInvalidCompletedFileTransferEvent is returned when a completed event
	// cannot provide the authoritative saved-path result promised by the Tool.
	ErrInvalidCompletedFileTransferEvent = errors.New("completed file-transfer event is missing required path metadata")
	// ErrNilDeviceRegistry is returned when device tools have no discovery state owner.
	ErrNilDeviceRegistry = errors.New("device registry must not be nil")
	// ErrInvalidSessionLabel is returned when a display label contains a control character.
	ErrInvalidSessionLabel = errors.New("session label must not contain control characters")
)

// NewSerialTools creates the serial-open and shared Session tools backed by manager.
//
// The returned tools use the standard ChannelTerm configuration path and
// normal Serial Transport construction. manager owns every Session after a
// successful terminal_open_serial call and should be closed during application
// shutdown to release any remaining terminal resources. The constructor name
// is retained for existing internal callers; transport-neutral Session tools
// are assembled independently from the serial-open tools.
func NewSerialTools(manager *session.Manager) ([]tool.Tool, error) {
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		return nil, err
	}
	return authorizeTools(terminalToolsForApplication(application), application), nil
}

// NewDeviceTools creates read-only device discovery tools backed by registry.
//
// The tools only expose Registry state and events. They do not inspect session
// state, open endpoints, create Sessions, or send bytes to any device.
func NewDeviceTools(registry *device.Registry) ([]tool.Tool, error) {
	if registry == nil {
		return nil, ErrNilDeviceRegistry
	}
	application, err := app.New(app.Dependencies{Manager: session.NewManager(), Devices: registry})
	if err != nil {
		return nil, err
	}
	return newDeviceTools(application), nil
}

// NewConnectionDecisionTools creates discovery-decision tools backed by a
// Device Registry and Session Manager.
//
// The tools only report what a client should do after discovery. They never
// open an endpoint, create a Session, or prompt a user, preserving the boundary
// between Device Registry observation and client-controlled connection setup.
func NewConnectionDecisionTools(manager *session.Manager, registry *device.Registry, policy connectionpolicy.Policy) ([]tool.Tool, error) {
	if manager == nil {
		return nil, ErrNilSessionManager
	}
	if registry == nil {
		return nil, ErrNilDeviceRegistry
	}
	if _, err := connectionpolicy.Parse(string(policy)); err != nil {
		return nil, err
	}
	application, err := app.New(app.Dependencies{Manager: manager, Devices: registry, Policy: policy})
	if err != nil {
		return nil, err
	}
	return newConnectionDecisionTools(application), nil
}

// NewTools creates every MCP terminal adapter over one shared Application.
// Tool names, schemas, and JSON result fields remain protocol compatibility
// concerns of this package; all terminal business operations use Application.
func NewTools(application *app.Application) ([]tool.Tool, error) {
	if application == nil {
		return nil, app.ErrNilApplicationManager
	}
	tools := terminalToolsForApplication(application)
	tools = append(tools, newDeviceTools(application)...)
	tools = append(tools, newConnectionDecisionTools(application)...)
	return authorizeTools(tools, application), nil
}

type connectableSession = app.ConnectedSession
type serialSessionFactory = app.SerialSessionFactory
type serialPortLister func() ([]serialtransport.Port, error)

// serialTools contains the Application dependency for serial endpoint tools.
type serialTools struct {
	application *app.Application
}

// sessionTools contains the Application dependency for transport-neutral
// operations on Sessions already owned by the shared Manager.
type sessionTools struct {
	application *app.Application
}

// deviceTools holds the independent Device Registry dependency for discovery
// tools. Keeping it separate from Session tools preserves the boundary between
// endpoint presence and explicit terminal Session creation.
type deviceTools struct {
	application *app.Application
}

// connectionDecisionTools keeps the independent discovery and session views
// together only for the read-only decision operation. It owns neither resource.
type connectionDecisionTools struct {
	application *app.Application
}

func newSerialTools(manager *session.Manager, serviceDependencies app.SerialDependencies, listPorts serialPortLister) ([]tool.Tool, error) {
	if listPorts == nil {
		return nil, errors.New("serial port lister must not be nil")
	}
	application, err := app.New(app.Dependencies{Manager: manager, Serial: serviceDependencies, ListSerialPorts: listPorts})
	if err != nil {
		return nil, err
	}
	return authorizeTools(terminalToolsForApplication(application), application), nil
}

func terminalToolsForApplication(application *app.Application) []tool.Tool {
	tools := serialToolsForApplication(application)
	tools = append(tools, channelDiscoveryTool{"channel_list", application}, channelDiscoveryTool{"channel_info", application})
	tools = append(tools, &controlTool{application: application}, &fileTransferTool{application: application}, &clientInstanceTool{application: application}, &listFileTransfersTool{application: application}, &hostIdleTool{application: application})
	tools = append(tools, debugToolsForApplication(application)...)
	tools = append(tools, bridgeToolsForApplication(application)...)
	tools = append(tools, debugObservationTools(application)...)
	return append(tools, sessionToolsForApplication(application)...)
}

func serialToolsForApplication(application *app.Application) []tool.Tool {
	dependencies := &serialTools{
		application: application,
	}
	return []tool.Tool{
		&openSerialTool{serialTools: dependencies},
		&listSerialPortsTool{serialTools: dependencies},
	}
}

func sessionToolsForApplication(application *app.Application) []tool.Tool {
	dependencies := &sessionTools{
		application: application,
	}
	return []tool.Tool{
		&listSessionsTool{sessionTools: dependencies},
		&enterUBootTool{sessionTools: dependencies},
		&exportDiagnosticsTool{sessionTools: dependencies},
		&readDiagnosticTool{sessionTools: dependencies},
		&readTool{sessionTools: dependencies},
		&readActivityTool{sessionTools: dependencies},
		&readSessionEventsTool{sessionTools: dependencies},
		&waitFileTransferTool{sessionTools: dependencies},
		&attachSessionTool{sessionTools: dependencies},
		&detachSessionTool{sessionTools: dependencies},
		&reportFileTransferTool{sessionTools: dependencies},
		&executeCommandTool{sessionTools: dependencies},
		&writeTool{sessionTools: dependencies},
		&writeLeasedTool{sessionTools: dependencies},
		&acquireLeaseTool{sessionTools: dependencies},
		&renewLeaseTool{sessionTools: dependencies},
		&beginFileTransferCancelTool{sessionTools: dependencies},
		&resolveFileTransferCancelTool{sessionTools: dependencies},
		&fileTransferCheckpointTool{sessionTools: dependencies},
		&releaseLeaseTool{sessionTools: dependencies},
		&closeTool{sessionTools: dependencies},
	}
}

func newDeviceTools(application *app.Application) []tool.Tool {
	dependencies := &deviceTools{application: application}
	return []tool.Tool{&listDevicesTool{deviceTools: dependencies}, &readDeviceEventsTool{deviceTools: dependencies}}
}

func newConnectionDecisionTools(application *app.Application) []tool.Tool {
	dependencies := &connectionDecisionTools{application: application}
	return []tool.Tool{&connectionDecisionTool{connectionDecisionTools: dependencies}}
}

type listSerialPortsTool struct{ *serialTools }

type listDevicesTool struct{ *deviceTools }

// Name returns the stable terminal_list_devices Tool identifier.
func (*listDevicesTool) Name() string { return "terminal_list_devices" }

// Description explains that this Tool returns discovery state only.
func (*listDevicesTool) Description() string {
	return "List devices from the last successful scan with scan freshness, without opening them or creating sessions. Failed or stale scans retain historical presence only."
}

// InputSchema describes the empty object accepted by this read-only Tool.
func (*listDevicesTool) InputSchema() tool.InputSchema { return tool.InputSchema{Type: "object"} }

// Call returns Registry records with scan freshness. Presence is independent from whether
// any endpoint is currently open through Session Manager.
func (t *listDevicesTool) Call(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	snapshot, err := t.application.DeviceSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]deviceResult, 0, len(snapshot.Devices))
	for _, discovered := range snapshot.Devices {
		result = append(result, deviceResult{
			DeviceID:       discovered.DeviceID,
			IdentityMethod: string(discovered.IdentityMethod),
			Persistent:     discovered.Persistent,
			Transport:      discovered.Transport,
			Endpoint:       discovered.Endpoint,
			State:          string(discovered.State),
			VID:            discovered.Metadata.VID,
			PID:            discovered.Metadata.PID,
			USBSerial:      discovered.Metadata.USBSerial,
			Manufacturer:   discovered.Metadata.Manufacturer,
			Product:        discovered.Metadata.Product,
			USBPath:        discovered.Metadata.USBPath,
			FirstSeen:      discovered.FirstSeen.Format(time.RFC3339Nano),
			LastSeen:       discovered.LastSeen.Format(time.RFC3339Nano),
		})
	}
	lastScan := ""
	if !snapshot.LastSuccessfulScan.IsZero() {
		lastScan = snapshot.LastSuccessfulScan.Format(time.RFC3339Nano)
	}
	return tool.Result{"devices": result, "scan_state": string(snapshot.State), "last_scan_at": lastScan}, nil
}

type readDeviceEventsTool struct{ *deviceTools }

// Name returns the stable terminal_read_device_events Tool identifier.
func (*readDeviceEventsTool) Name() string { return "terminal_read_device_events" }

// Description explains that cursor reads wait for discovery transitions.
func (*readDeviceEventsTool) Description() string {
	return "Read retained device appearance and disappearance events immediately when cursor is omitted; use terminal_wait_device_event to wait after a known cursor. After an appeared event, call terminal_get_connection_decision before opening a serial session."
}

// InputSchema describes bounded device-event reads and optional cursor waiting.
func (*readDeviceEventsTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"cursor":     {Type: "integer", Description: "Optional next device event cursor; when set, wait for newer events."},
			"max_events": {Type: "integer", Description: "Maximum number of device events to return."},
			"timeout_ms": {Type: "integer", Description: "Optional wait timeout in milliseconds when cursor is supplied; maximum 86400000."},
		},
	}
}

// Call returns retained discovery events or waits for an event newer than Cursor.
func (t *readDeviceEventsTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args deviceEventsInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	limit := args.MaxEvents
	if limit == 0 {
		limit = 1024
	}
	var chunk device.EventChunk
	var err error
	if args.Cursor == nil {
		if args.TimeoutMS != nil {
			return nil, ErrTimeoutRequiresCursor
		}
		chunk, err = t.application.ReadDeviceEvents(ctx, nil, limit)
	} else {
		waitCtx, cancel, timeoutErr := waitContext(ctx, args.TimeoutMS)
		if timeoutErr != nil {
			return nil, timeoutErr
		}
		defer cancel()
		chunk, err = t.application.ReadDeviceEvents(waitCtx, args.Cursor, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("read device events: %w", err)
	}
	events := make([]deviceEventResult, 0, len(chunk.Events))
	for _, event := range chunk.Events {
		events = append(events, deviceEventResult{
			Timestamp: event.Timestamp.Format(time.RFC3339Nano),
			Type:      string(event.Type),
			Transport: event.Transport,
			Endpoint:  event.Endpoint,
		})
	}
	return tool.Result{"events": events, "next": uint64(chunk.Next), "dropped": chunk.Dropped}, nil
}

type connectionDecisionTool struct{ *connectionDecisionTools }

// Name returns the stable terminal_get_connection_decision Tool identifier.
func (*connectionDecisionTool) Name() string { return "terminal_get_connection_decision" }

// Description explains the required Agent workflow after a device appears.
func (*connectionDecisionTool) Description() string {
	return "Evaluate the configured response to a discovered endpoint. After an appeared device event, call this before terminal_open_serial: action ask requires user approval, connect permits client-controlled opening, deny requires no action, and none requires no action. This tool never opens a session."
}

// InputSchema describes the runtime endpoint whose discovery state is evaluated.
func (*connectionDecisionTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"transport": {Type: "string", Description: "Transport family reported by device discovery, for example serial."},
			"endpoint":  {Type: "string", Description: "Runtime endpoint reported by device discovery, for example COM6."},
		},
		Required: []string{"transport", "endpoint"},
	}
}

// Call returns a discovery-driven action without changing device or Session
// state. Active New, Connecting, Open, and Closing Sessions suppress a second
// connection, while Failed and Closed Sessions intentionally do not.
func (t *connectionDecisionTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args connectionDecisionInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	transport := strings.TrimSpace(args.Transport)
	endpoint := strings.TrimSpace(args.Endpoint)
	if transport == "" {
		return nil, errors.New("connection decision transport is required")
	}
	if endpoint == "" {
		return nil, errors.New("connection decision endpoint is required")
	}
	decision, err := t.application.ConnectionDecision(ctx, transport, endpoint)
	if err != nil {
		return nil, err
	}
	result := tool.Result{
		"transport": decision.Transport,
		"endpoint":  decision.Endpoint,
		"present":   decision.Present,
		"connected": decision.Connected,
		"policy":    string(decision.Policy),
		"action":    string(decision.Action),
	}
	if !decision.Present {
		result["reason"] = "device_not_present"
	} else if decision.Connected {
		result["session_id"] = decision.SessionID
		result["session_ref"] = decision.SessionReference
		result["reason"] = "already_connected"
	}
	return result, nil
}

// devicePresent performs an exact runtime identity match. Discovery is process
// local, so labels and persistent-device heuristics are deliberately excluded.
func devicePresent(devices []device.Device, transport, endpoint string) bool {
	for _, discovered := range devices {
		if discovered.Transport == transport && discovered.Endpoint == endpoint && discovered.State == device.StatePresent {
			return true
		}
	}
	return false
}

// activeSessionForEndpoint finds a deterministic active Session for the exact
// transport and endpoint pair. Metadata labels are presentation-only, and a
// Failed or Closed Session must not permanently prevent a retry.
func activeSessionForEndpoint(infos []session.SessionInfo, transport, endpoint string) (string, bool) {
	var id string
	for _, info := range infos {
		if info.Metadata.Transport != transport || info.Metadata.Endpoint != endpoint || !isActiveSessionState(info.State) {
			continue
		}
		if id == "" || info.ID < id {
			id = info.ID
		}
	}
	return id, id != ""
}

// isActiveSessionState identifies lifecycle stages that still own or are in the
// process of releasing an endpoint. Failed and Closed states are excluded so
// discovery can recommend another connection attempt after those lifecycles end.
func isActiveSessionState(state session.SessionState) bool {
	switch state {
	case session.StateNew, session.StateConnecting, session.StateOpen, session.StateClosing:
		return true
	default:
		return false
	}
}

// Name returns the stable terminal_list_serial_ports Tool identifier.
func (*listSerialPortsTool) Name() string { return "terminal_list_serial_ports" }

// Description explains that the Tool detects available serial devices without
// opening a port or changing Session state.
func (*listSerialPortsTool) Description() string {
	return "List serial ports currently detected by the operating system without opening them."
}

// InputSchema describes the empty object accepted by this read-only Tool.
func (*listSerialPortsTool) InputSchema() tool.InputSchema { return tool.InputSchema{Type: "object"} }

// Call returns serial devices reported by the operating system without opening
// a port, creating a Session, sending data, or reading configuration.
func (t *listSerialPortsTool) Call(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ports, err := t.application.ListSerialPorts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list serial ports: %w", err)
	}
	if ports == nil {
		// JSON encodes a nil slice as null. MCP callers receive an empty array
		// instead so the result shape stays stable when no device is present.
		ports = []serialtransport.Port{}
	}
	return tool.Result{"ports": ports}, nil
}

type openSerialTool struct{ *serialTools }

// Name returns the stable terminal_open_serial Tool identifier.
func (*openSerialTool) Name() string { return "terminal_open_serial" }

// Description explains that the Tool opens a configured serial terminal.
func (*openSerialTool) Description() string {
	return "Open a serial terminal session from a profile and optional connection overrides. When opening after device discovery, call this only after user approval or a terminal_get_connection_decision action of connect; explicit user-requested connections remain allowed."
}

// InputSchema describes the serial profile and optional connection overrides.
func (*openSerialTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"profile":      {Type: "string", Description: "Optional named serial profile."},
			"config_path":  {Type: "string", Description: "Optional TOML configuration path."},
			"save":         {Type: "string", Description: "Optional profile name used to save resolved settings before opening."},
			"port":         {Type: "string", Description: "Serial port name, such as COM3 or /dev/ttyUSB0."},
			"baud":         {Type: "integer", Description: "Serial baud rate."},
			"data_bits":    {Type: "integer", Description: "Serial data bits: 5, 6, 7, or 8."},
			"parity":       {Type: "string", Description: "Serial parity.", Enum: []string{"none", "odd", "even", "mark", "space"}},
			"stop_bits":    {Type: "string", Description: "Serial stop bits.", Enum: []string{"1", "1.5", "2"}},
			"flow_control": {Type: "string", Description: "Serial flow control.", Enum: []string{"none", "software", "hardware"}},
			"wake":         {Type: "boolean", Description: "Send one carriage return after connecting."},
			"label":        {Type: "string", Description: "Optional display-only session label; it is not an identifier."},
		},
	}
}

// Call converts Tool input to the serial application use case and returns its ID.
func (t *openSerialTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args openSerialInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	if err := validateSessionLabel(args.Label); err != nil {
		return nil, err
	}

	opened, err := t.application.OpenSerial(ctx, app.OpenSerialRequest{
		Profile:    args.Profile,
		ConfigPath: args.ConfigPath,
		Overrides: config.SerialOverrides{
			Port:        args.Port,
			BaudRate:    args.Baud,
			DataBits:    args.DataBits,
			Parity:      args.Parity,
			StopBits:    args.StopBits,
			FlowControl: args.FlowControl,
			Wake:        args.Wake,
		},
		Save:  args.Save,
		Label: args.Label,
	})
	if err != nil {
		return nil, err
	}
	app.ObserveAgentSession(ctx, opened.Info.ID)
	app.UpdateAgentActivity(ctx, func(record *app.AgentCallActivity) {
		name := path.Base(strings.ReplaceAll(opened.Info.Metadata.Endpoint, "\\", "/"))
		if name != "." && name != ".." && len(name) <= 128 && !strings.ContainsFunc(name, unicode.IsControl) {
			record.OperationDetails.Device = name
		}
		if !opened.Reused {
			record.OperationDetails.Baud = opened.Profile.BaudRate
		}
	})
	return tool.Result{"session_id": opened.Info.ID, "session_ref": opened.Info.Metadata.Reference, "reused": opened.Reused}, nil
}

type listSessionsTool struct{ *sessionTools }

// Name returns the stable terminal_list_sessions Tool identifier.
func (*listSessionsTool) Name() string { return "terminal_list_sessions" }

// Description explains that the Tool reports active Session metadata.
func (*listSessionsTool) Description() string {
	return "List active terminal sessions with display metadata and lifecycle states."
}

// InputSchema describes the empty object accepted by this Tool.
func (*listSessionsTool) InputSchema() tool.InputSchema { return tool.InputSchema{Type: "object"} }

// Call returns the current Manager snapshot without exposing transports.
func (t *listSessionsTool) Call(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sessions := t.application.ListSessions()
	result := make([]sessionSummary, 0, len(sessions))
	for _, info := range sessions {
		if !t.application.SessionVisible(ctx, info.ID) {
			continue
		}
		summary := sessionSummary{
			ID:        info.ID,
			Reference: info.Metadata.Reference,
			Transport: info.Metadata.Transport,
			Endpoint:  info.Metadata.Endpoint,
			Label:     info.Metadata.Label,
			State:     info.State.String(),
		}
		if lease, active, err := t.application.LeaseStatus(info.ID); err == nil && active {
			summary.Lease = &leaseSummary{Type: string(lease.Type), TransferID: lease.TransferID, CreatedAt: lease.CreatedAt.Format(time.RFC3339Nano), ExpiresAt: lease.ExpiresAt.Format(time.RFC3339Nano), State: lease.State}
		}
		if control, err := t.application.SessionControl(ctx, info.ID); err == nil {
			summary.Control = &control
		}
		result = append(result, summary)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Reference < result[j].Reference })
	return tool.Result{"sessions": result}, nil
}

type readTool struct{ *sessionTools }

// Name returns the stable terminal_read Tool identifier.
func (*readTool) Name() string { return "terminal_read" }

// Description explains that cursor reads can wait for future terminal output.
func (*readTool) Description() string {
	return "Read retained terminal output immediately when cursor is omitted; use terminal_wait to wait for new bytes after a known cursor. For U-Boot entry, use this to inspect evidence and prepare terminal_enter_uboot; let that Host-side tool interrupt the countdown rather than polling and sending keys from the client. Retained prompts alone do not establish current device state."
}

// InputSchema describes a session ID and optional cursor-based read controls.
func (*readTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"session_id": {Type: "string", Description: activeSessionIDDescription},
			"cursor":     {Type: "integer", Description: "Optional next output cursor; when set, wait for newer output."},
			"max_bytes":  {Type: "integer", Description: "Maximum number of output bytes to return."},
			"encoding":   {Type: "string", Description: "Output representation: utf8, hex, or base64.", Enum: []string{"utf8", "hex", "base64"}},
			"timeout_ms": {Type: "integer", Description: "Optional wait timeout in milliseconds when cursor is supplied; maximum 86400000."},
		},
		Required: []string{"session_id"},
	}
}

// Call reads a bounded terminal output chunk from the requested Session.
func (t *readTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args readInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	limit := args.MaxBytes
	if limit == 0 {
		limit = session.DefaultAIReadLimit
	}
	var chunk session.OutputChunk
	var err error
	if args.Cursor == nil {
		if args.TimeoutMS != nil {
			return nil, ErrTimeoutRequiresCursor
		}
		chunk, err = t.application.ReadSession(ctx, args.SessionID, nil, limit)
	} else {
		waitCtx, cancel, timeoutErr := waitContext(ctx, args.TimeoutMS)
		if timeoutErr != nil {
			return nil, timeoutErr
		}
		defer cancel()
		chunk, err = t.application.ReadSession(waitCtx, args.SessionID, args.Cursor, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("read session %q: %w", args.SessionID, err)
	}
	data, encoding, err := encodeOutput(chunk.Data, args.Encoding)
	if err != nil {
		if errors.Is(err, ErrInvalidUTF8Output) {
			return nil, codedTerminalError{"invalid_utf8", fmt.Errorf("encode session %q output: %w", args.SessionID, err)}
		}
		return nil, fmt.Errorf("encode session %q output: %w", args.SessionID, err)
	}
	return tool.Result{
		"data":       data,
		"encoding":   encoding,
		"bytes_read": len(chunk.Data),
		"next":       uint64(chunk.Next),
		"dropped":    chunk.Dropped,
	}, nil
}

type readActivityTool struct{ *sessionTools }

// Name returns the stable terminal_read_activity Tool identifier.
func (*readActivityTool) Name() string { return "terminal_read_activity" }

// Description explains that activity events are separate from terminal output.
func (*readActivityTool) Description() string {
	return "Read retained Session activity immediately when cursor is omitted; use terminal_wait_activity to wait for events after a known activity cursor."
}

// InputSchema describes a Session ID and bounded activity-event read controls.
func (*readActivityTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"session_id": {Type: "string", Description: activeSessionIDDescription},
			"cursor":     {Type: "integer", Description: "Optional next activity cursor; when set, wait for newer events."},
			"max_events": {Type: "integer", Description: "Maximum number of activity events to return."},
			"timeout_ms": {Type: "integer", Description: "Optional wait timeout in milliseconds when cursor is supplied; maximum 86400000."},
		},
		Required: []string{"session_id"},
	}
}

// Call returns copied activity metadata without reading terminal output or
// changing either output or activity cursors held by other consumers.
func (t *readActivityTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args activityInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	limit := args.MaxEvents
	if limit == 0 {
		limit = session.DefaultActivityBufferCapacity
	}
	var chunk session.ActivityChunk
	var err error
	if args.Cursor == nil {
		if args.TimeoutMS != nil {
			return nil, ErrTimeoutRequiresCursor
		}
		chunk, err = t.application.ReadSessionActivity(ctx, args.SessionID, nil, limit)
	} else {
		waitCtx, cancel, timeoutErr := waitContext(ctx, args.TimeoutMS)
		if timeoutErr != nil {
			return nil, timeoutErr
		}
		defer cancel()
		chunk, err = t.application.ReadSessionActivity(waitCtx, args.SessionID, args.Cursor, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("read activity for session %q: %w", args.SessionID, err)
	}
	return tool.Result{
		"events":  encodeActivityEvents(chunk.Events),
		"next":    uint64(chunk.Next),
		"dropped": chunk.Dropped,
	}, nil
}

// encodeActivityEvents exposes raw event payloads as Base64. Each item carries
// its encoding explicitly so Agents never confuse invalid UTF-8 device input
// with replacement text introduced by a JSON string conversion.
func encodeActivityEvents(events []session.SessionEvent) []activityEventResult {
	encoded := make([]activityEventResult, 0, len(events))
	for _, event := range events {
		encoded = append(encoded, activityEventResult{
			Timestamp: event.Timestamp.Format(time.RFC3339Nano),
			Actor:     string(event.Actor),
			Client:    event.Client,
			Operation: string(event.Operation),
			Data:      base64.StdEncoding.EncodeToString(event.Data),
			Encoding:  "base64",
		})
	}
	return encoded
}

// readSessionEventsTool exposes structured Session lifecycle and operation
// events without reading terminal output or changing a write/activity cursor.
type readSessionEventsTool struct{ *sessionTools }

// Name returns the stable terminal_session_events Tool identifier.
func (*readSessionEventsTool) Name() string { return "terminal_session_events" }

// Description explains independent cursor-based Session event observation.
func (*readSessionEventsTool) Description() string {
	return "Read retained structured Session events, or wait for events after an event cursor. Events never include terminal output bytes."
}

// InputSchema describes bounded Session-event reads and optional cursor waiting.
func (*readSessionEventsTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
		"cursor":     {Type: "integer", Description: "Optional next event cursor; when set, wait for newer events."},
		"max_events": {Type: "integer", Description: "Maximum number of Session events to return."},
		"timeout_ms": {Type: "integer", Description: "Optional wait timeout in milliseconds when cursor is supplied; maximum 86400000."},
	}, Required: []string{"session_id"}}
}

// Call returns a copied structured event chunk from the requested Session.
func (t *readSessionEventsTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args eventInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	limit := args.MaxEvents
	if limit == 0 {
		limit = session.DefaultEventBufferCapacity
	}
	var chunk session.EventChunk
	var err error
	if args.Cursor == nil {
		if args.TimeoutMS != nil {
			return nil, ErrTimeoutRequiresCursor
		}
		chunk, err = t.application.ReadSessionEvents(ctx, args.SessionID, nil, limit)
	} else {
		waitCtx, cancel, timeoutErr := waitContext(ctx, args.TimeoutMS)
		if timeoutErr != nil {
			return nil, timeoutErr
		}
		defer cancel()
		chunk, err = t.application.ReadSessionEvents(waitCtx, args.SessionID, args.Cursor, limit)
	}
	if err != nil {
		return nil, fmt.Errorf("read events for session %q: %w", args.SessionID, err)
	}
	return tool.Result{"events": encodeSessionEvents(chunk.Events), "next": uint64(chunk.Next), "dropped": chunk.Dropped}, nil
}

// waitFileTransferTool waits through progress and lifecycle noise until the
// observed transfer reaches one unambiguous terminal state. It reads only the
// structured Session event stream and never waits for a shell prompt or raw
// terminal byte that might not be emitted after cancellation.
type waitFileTransferTool struct{ *sessionTools }

// Name returns the stable terminal_wait_file_transfer Tool identifier.
func (*waitFileTransferTool) Name() string { return "terminal_wait_file_transfer" }

// Description directs Agents away from terminal_wait for transfer outcomes.
func (*waitFileTransferTool) Description() string {
	return "Wait for one transfer_id after an event cursor until the transfer completes, is cancelled, or fails and its file-transfer lease has been released. Completed transfers include source_path, requested_path, resolved_path, renamed, and optional sha256; use resolved_path as the saved file path. Use this instead of terminal_wait for file-transfer outcomes."
}

// InputSchema describes a Session event cursor and an optional bounded wait.
func (*waitFileTransferTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id":  {Type: "string", Description: activeSessionIDDescription},
		"transfer_id": {Type: "string", Description: "Transfer ID published by FILE_TRANSFER_STARTED and the file-transfer lease events."},
		"cursor":      {Type: "integer", Description: "Next Session event cursor captured before or during the transfer."},
		"max_events":  {Type: "integer", Description: "Maximum number of Session events inspected per read."},
		"timeout_ms":  {Type: "integer", Description: "Optional total wait timeout in milliseconds; maximum 86400000."},
	}, Required: []string{"session_id", "transfer_id", "cursor"}}
}

// Call skips unrelated events and returns only after both the matching terminal
// event and matching file-transfer lease release have been observed. The next
// cursor is immediately after the later of those two events.
func (t *waitFileTransferTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args fileTransferWaitInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	if args.Cursor == nil {
		return nil, ErrFileTransferWaitCursorRequired
	}
	transferID := strings.TrimSpace(args.TransferID)
	if transferID == "" {
		return nil, ErrFileTransferWaitIDRequired
	}
	limit := args.MaxEvents
	if limit == 0 {
		limit = session.DefaultEventBufferCapacity
	}
	waitCtx, cancel, err := waitContext(ctx, args.TimeoutMS)
	if err != nil {
		return nil, err
	}
	defer cancel()

	cursor := *args.Cursor
	dropped := false
	leaseReleased := false
	var terminalEvent *session.Event
	terminalState := ""
	for {
		chunk, readErr := t.application.ReadSessionEvents(waitCtx, args.SessionID, &cursor, limit)
		if readErr != nil {
			return nil, fmt.Errorf("wait for file transfer on session %q: %w", args.SessionID, readErr)
		}
		dropped = dropped || chunk.Dropped
		for _, event := range chunk.Events {
			if fileTransferEventID(event) != transferID {
				continue
			}
			if event.Type == session.EventLeaseReleased && event.Metadata["type"] == string(app.LeaseTypeFileTransfer) {
				leaseReleased = true
			}
			state, terminal := fileTransferTerminalState(event.Type)
			observeWaitTransferProgress(ctx, event, state)
			if terminal && terminalEvent == nil {
				if state == "completed" {
					if err := validateCompletedFileTransferEvent(event.Metadata); err != nil {
						return nil, err
					}
				}
				copy := event
				terminalEvent = &copy
				terminalState = state
				if state == "cancelled" && event.Metadata["lease_released"] == true {
					leaseReleased = true
				}
			}
			if terminalEvent != nil && leaseReleased {
				encoded := encodeSessionEvents([]session.Event{*terminalEvent})[0]
				result := tool.Result{
					"state":          terminalState,
					"transfer_id":    transferID,
					"event":          encoded,
					"next":           event.ID + 1,
					"dropped":        dropped,
					"lease_released": true,
				}
				addResolvedFileTransferResult(result, terminalState, terminalEvent.Metadata)
				return result, nil
			}
		}
		cursor = chunk.Next
	}
}

func fileTransferEventID(event session.Event) string {
	transferID, _ := event.Metadata["transfer_id"].(string)
	return transferID
}

func observeWaitTransferProgress(ctx context.Context, event session.Event, state string) {
	if state == "" && event.Type != session.EventFileTransferStarted && event.Type != session.EventFileTransferProgress {
		return
	}
	if state == "" {
		state = "running"
	}
	app.UpdateAgentActivity(ctx, func(record *app.AgentCallActivity) {
		record.Progress.JobState = state
		if n, ok := transferProgressBytes(event.Metadata["transferred"]); ok {
			record.Progress.Bytes = n
		}
		if n, ok := transferProgressBytes(event.Metadata["total"]); ok {
			record.Progress.Total = n
		}
	})
}

func transferProgressBytes(value any) (int64, bool) {
	switch n := value.(type) {
	case int64:
		return n, n >= 0
	case int:
		return int64(n), n >= 0
	case float64:
		return int64(n), n >= 0 && n <= 1<<53 && float64(int64(n)) == n
	case json.Number:
		number, err := n.Int64()
		return number, err == nil && number >= 0
	}
	return 0, false
}

func observeInputBytes(ctx context.Context, count int) {
	app.UpdateAgentActivity(ctx, func(record *app.AgentCallActivity) {
		written := int64(count)
		record.OperationDetails.BytesWritten = &written
	})
}

func validateCompletedFileTransferEvent(metadata map[string]any) error {
	for _, field := range []string{"source_path", "requested_path", "resolved_path"} {
		value, ok := metadata[field].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return fmt.Errorf("%w: %s", ErrInvalidCompletedFileTransferEvent, field)
		}
	}
	if _, ok := metadata["renamed"].(bool); !ok {
		return fmt.Errorf("%w: renamed", ErrInvalidCompletedFileTransferEvent)
	}
	return nil
}

// addResolvedFileTransferResult promotes the successful transfer paths from
// event metadata so an Agent does not have to infer the saved path after the
// collision policy selects an _N sibling. Non-completed terminal states retain
// the existing state/event response without path fields.
func addResolvedFileTransferResult(result tool.Result, state string, metadata map[string]any) {
	if state != "completed" {
		return
	}
	sourcePath, sourceOK := metadata["source_path"].(string)
	requestedPath, requestedOK := metadata["requested_path"].(string)
	resolvedPath, resolvedOK := metadata["resolved_path"].(string)
	renamed, renamedOK := metadata["renamed"].(bool)
	if !sourceOK || !requestedOK || !resolvedOK || !renamedOK {
		return
	}
	result["source_path"] = sourcePath
	result["requested_path"] = requestedPath
	result["resolved_path"] = resolvedPath
	result["renamed"] = renamed
	if digest, ok := metadata["sha256"].(string); ok {
		result["sha256"] = digest
	}
}

func fileTransferTerminalState(typ session.EventType) (string, bool) {
	switch typ {
	case session.EventFileTransferCompleted:
		return "completed", true
	case session.EventFileTransferCancelled:
		return "cancelled", true
	case session.EventFileTransferFailed:
		return "failed", true
	default:
		return "", false
	}
}

// attachSessionTool records one CLI attachment without changing the shared
// Session lifecycle or terminal byte stream.
type attachSessionTool struct{ *sessionTools }

// Name returns the stable terminal_session_attach Tool identifier.
func (*attachSessionTool) Name() string { return "terminal_session_attach" }

// Description explains that this marks an adapter attachment only.
func (*attachSessionTool) Description() string {
	return "Record one client attachment on the Session event stream without acquiring a lease or writing terminal bytes."
}

// InputSchema describes the attached Session and optional display actor.
func (*attachSessionTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
		"actor":      {Type: "string", Description: "Optional adapter actor label; defaults to system."},
	}, Required: []string{"session_id"}}
}

// Call records an attachment event.
func (t *attachSessionTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var args attachmentInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	if err := t.application.AttachSessionForClient(ctx, args.SessionID, args.Actor); err != nil {
		return nil, err
	}
	return tool.Result{"attached": true}, nil
}

// detachSessionTool records one CLI detachment without closing the Session.
type detachSessionTool struct{ *sessionTools }

// Name returns the stable terminal_session_detach Tool identifier.
func (*detachSessionTool) Name() string { return "terminal_session_detach" }

// Description explains that this marks an adapter detachment only.
func (*detachSessionTool) Description() string {
	return "Record one client detachment on the Session event stream without closing it for other clients; use terminal_close only to close the shared Session for everyone."
}

// InputSchema describes the detached Session and optional display actor.
func (*detachSessionTool) InputSchema() tool.InputSchema { return (&attachSessionTool{}).InputSchema() }

// Call records a detachment event.
func (t *detachSessionTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var args attachmentInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	if err := t.application.DetachSessionForClient(ctx, args.SessionID, args.Actor); err != nil {
		return nil, err
	}
	return tool.Result{"detached": true}, nil
}

// reportFileTransferTool is the CLI-to-host bridge for file-transfer events.
// File payload I/O stays on the existing terminal tools; this tool only emits
// structured status that observers can read through terminal_session_events.
type reportFileTransferTool struct{ *sessionTools }

// Name returns the stable terminal_report_file_transfer Tool identifier.
func (*reportFileTransferTool) Name() string { return "terminal_report_file_transfer" }

// Description explains that the tool publishes no terminal bytes.
func (*reportFileTransferTool) Description() string {
	return "Publish a file-transfer status event only for the caller-owned active file-transfer lease, without writing terminal output."
}

// InputSchema describes a file-transfer status event and JSON metadata.
func (*reportFileTransferTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id":  {Type: "string", Description: activeSessionIDDescription},
		"owner":       {Type: "string", Description: "Opaque owner capability of the active file-transfer lease."},
		"transfer_id": {Type: "string", Description: "Transfer ID returned when the file-transfer lease was acquired."},
		"type":        {Type: "string", Description: "File-transfer event type.", Enum: []string{string(session.EventFileTransferStarted), string(session.EventFileTransferProgress), string(session.EventFileTransferCompleted), string(session.EventFileTransferFailed)}},
		"actor":       {Type: "string", Description: "Optional adapter actor label; defaults to system."},
		"metadata":    {Type: "object", Description: "Optional JSON-compatible transfer status metadata."},
	}, Required: []string{"session_id", "owner", "transfer_id", "type"}}
}

// Call publishes one validated file-transfer event.
func (t *reportFileTransferTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var args fileTransferEventInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	if err := t.application.ReportFileTransferEventForClient(ctx, args.SessionID, args.Owner, args.TransferID, session.EventType(args.Type), args.Actor, args.Metadata); err != nil {
		return nil, err
	}
	return tool.Result{"published": true}, nil
}

// encodeSessionEvents returns JSON-ready event snapshots without terminal data.
func encodeSessionEvents(events []session.Event) []sessionEventResult {
	encoded := make([]sessionEventResult, 0, len(events))
	for _, event := range events {
		encoded = append(encoded, sessionEventResult{ID: event.ID, Timestamp: event.Timestamp.Format(time.RFC3339Nano), SessionID: event.SessionID, Type: string(event.Type), Actor: event.Actor, Client: event.Client, Metadata: event.Metadata})
	}
	return encoded
}

type writeTool struct{ *sessionTools }

type executeCommandTool struct{ *sessionTools }

// Name returns the stable terminal_exec Tool identifier.
func (*executeCommandTool) Name() string { return "terminal_exec" }

// Description explains that terminal_exec is the history-free alternative to
// raw writes when an Agent intends to run one non-interactive Bash command.
func (*executeCommandTool) Description() string {
	return "Execute one non-interactive command through an idle Bash prompt without adding it to Bash history; use terminal_write for raw keys or interactive programs. Never use this at a U-Boot prompt: use terminal_write for U-Boot commands, or terminal_enter_uboot to interrupt a fresh boot countdown."
}

// InputSchema describes one printable command and its bounded total timeout.
func (*executeCommandTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"session_id": {Type: "string", Description: activeSessionIDDescription},
			"command":    {Type: "string", Description: "One printable command line; control characters and embedded newlines are rejected."},
			"timeout_ms": {Type: "integer", Description: "Optional total execution timeout in milliseconds; default 30000, maximum 86400000."},
		},
		Required: []string{"session_id", "command"},
	}
}

// Call delegates command lifecycle, lease renewal, history isolation, and
// bounded recovery to Application and returns raw-output cursor boundaries.
func (t *executeCommandTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args executeCommandInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	executionCtx, cancel, err := terminalCommandContext(ctx, args.TimeoutMS)
	if err != nil {
		return nil, err
	}
	defer cancel()
	result, err := t.application.ExecuteTerminalCommand(executionCtx, args.SessionID, args.Command)
	if err != nil {
		return nil, fmt.Errorf("execute terminal command on session %q: %w", args.SessionID, err)
	}
	return tool.Result{
		"session_id":   result.SessionID,
		"command_id":   result.CommandID,
		"exit_code":    result.ExitCode,
		"output_start": uint64(result.OutputStart),
		"output_end":   uint64(result.OutputEnd),
	}, nil
}

// Name returns the stable terminal_write Tool identifier.
func (*writeTool) Name() string { return "terminal_write" }

// Description explains that the Tool sends lossless byte input to an active terminal session.
func (*writeTool) Description() string {
	return "Write raw UTF-8, hexadecimal, or base64 bytes for keys or interactive programs; shell lines follow target history, so use terminal_exec at an idle Bash prompt. Use this for authorized commands at a verified idle U-Boot prompt; use terminal_enter_uboot for countdown interruption. Do not send an empty Enter merely to probe U-Boot: it may repeat the previous command. For Host-root files use file_transfer; otherwise use CLI channelterm file send/receive with --session and the owning --endpoint, then terminal_wait_file_transfer. Do not construct Base64/heredoc uploads with this tool. Run the CLI where the local file and Host are accessible; if unavailable, report the limitation."
}

// InputSchema describes the session ID and text payload required for a write.
func (*writeTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"session_id": {Type: "string", Description: activeSessionIDDescription},
			"data":       {Type: "string", Description: "Payload to send without adding a line ending; decoded payload must not exceed 1 MiB."},
			"encoding":   {Type: "string", Description: "Payload representation: utf8 (default), hex, or base64.", Enum: []string{"utf8", "hex", "base64"}},
			"actor":      {Type: "string", Description: "Internal operation source: user, agent, or system.", Enum: []string{string(session.ActorUser), string(session.ActorAgent), string(session.ActorSystem)}},
		},
		Required: []string{"session_id", "data"},
	}
}

// Call writes the complete supplied text or returns the original write error.
func (t *writeTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args writeInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	payload, err := decodePayload(args.Encoding, args.Data)
	if err != nil {
		return nil, fmt.Errorf("decode write payload: %w", err)
	}
	actor := args.Actor
	if actor == "" {
		// Existing MCP clients do not send actor. Preserve their behavior while
		// recording the conventional origin for every terminal_write call.
		actor = session.ActorAgent
	}
	if !actor.Valid() {
		return nil, fmt.Errorf("%w: %q", session.ErrInvalidActor, actor)
	}
	n, err := t.application.WriteSession(ctx, args.SessionID, session.WriteRequest{Actor: actor, Data: payload})
	observeInputBytes(ctx, n)
	if err != nil {
		return nil, fmt.Errorf("write session %q: %w", args.SessionID, err)
	}
	return tool.Result{"bytes_written": len(payload)}, nil
}

// writeLeasedTool writes through a caller-owned lease without extending the
// stable terminal_write input schema used by existing MCP clients.
type writeLeasedTool struct{ *sessionTools }

// Name returns the lease-aware terminal write Tool identifier.
func (*writeLeasedTool) Name() string { return "terminal_write_leased" }

// Description explains that the Tool is only for an active exclusive lease.
func (*writeLeasedTool) Description() string {
	return "Write raw bytes through an active Session lease owned by a managed multi-step operation; normal terminal input must use terminal_write."
}

// InputSchema describes the normal write payload plus its lease owner capability.
func (*writeLeasedTool) InputSchema() tool.InputSchema {
	schema := (&writeTool{}).InputSchema()
	schema.Properties["owner"] = tool.InputProperty{Type: "string", Description: "Opaque owner capability returned to the lease caller."}
	schema.Required = append(schema.Required, "owner")
	return schema
}

// Call writes only when owner matches the Session's active lease.
func (t *writeLeasedTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args leasedWriteInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	payload, err := decodePayload(args.Encoding, args.Data)
	if err != nil {
		return nil, fmt.Errorf("decode write payload: %w", err)
	}
	actor := args.Actor
	if actor == "" {
		actor = session.ActorAgent
	}
	if !actor.Valid() {
		return nil, fmt.Errorf("%w: %q", session.ErrInvalidActor, actor)
	}
	n, err := t.application.WriteSessionWithLease(ctx, args.SessionID, args.Owner, session.WriteRequest{Actor: actor, Data: payload})
	observeInputBytes(ctx, n)
	if err != nil {
		return nil, fmt.Errorf("write leased session %q: %w", args.SessionID, err)
	}
	return tool.Result{"bytes_written": len(payload)}, nil
}

// acquireLeaseTool creates an exclusive application-level Session lease.
type acquireLeaseTool struct{ *sessionTools }

// Name returns the stable lease-acquisition Tool identifier.
func (*acquireLeaseTool) Name() string { return "terminal_acquire_lease" }

// Description explains that readers remain available while other writers fail immediately.
func (*acquireLeaseTool) Description() string {
	return "Acquire one exclusive Session lease. Readers continue normally; other writers fail until release."
}

// InputSchema describes the target, opaque owner capability, and lease type.
func (*acquireLeaseTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
		"owner":      {Type: "string", Description: "Opaque caller-generated lease owner capability."},
		"type":       {Type: "string", Description: "Exclusive operation type.", Enum: []string{string(app.LeaseTypeTerminal), string(app.LeaseTypeFileTransfer), string(app.LeaseTypeDebug)}},
	}, Required: []string{"session_id", "owner", "type"}}
}

// Call acquires and returns non-secret lease state. The owner capability is not echoed.
func (t *acquireLeaseTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args leaseInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	lease, err := t.application.AcquireLeaseForClient(ctx, args.SessionID, args.Owner, app.LeaseType(args.Type))
	if err != nil {
		return nil, err
	}
	return leaseResult(lease), nil
}

// renewLeaseTool extends a caller-owned lease before its Host-side TTL elapses.
type renewLeaseTool struct{ *sessionTools }

// Name returns the stable lease-renewal Tool identifier.
func (*renewLeaseTool) Name() string { return "terminal_renew_lease" }

// Description explains the heartbeat contract for long-running operations.
func (*renewLeaseTool) Description() string {
	return "Renew an exclusive Session lease owned by this operation before it expires."
}

// InputSchema describes the target and opaque owner capability.
func (*renewLeaseTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
		"owner":      {Type: "string", Description: "Opaque caller-generated lease owner capability."},
	}, Required: []string{"session_id", "owner"}}
}

// Call renews the lease after verifying the owner capability.
func (t *renewLeaseTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args leaseInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	lease, err := t.application.RenewLeaseForClient(ctx, args.SessionID, args.Owner)
	if err != nil {
		return nil, err
	}
	return leaseResult(lease), nil
}

// beginFileTransferCancelTool opens the user confirmation state for the
// active file-transfer lease without affecting ordinary terminal Sessions.
type beginFileTransferCancelTool struct{ *sessionTools }

// Name returns the stable cancellation-begin Tool identifier.
func (*beginFileTransferCancelTool) Name() string { return "terminal_begin_file_transfer_cancel" }

// Description explains the two-stage user cancellation workflow.
func (*beginFileTransferCancelTool) Description() string {
	return "Start the first stage of two-stage cancellation when a user requests stopping a Session's file transfer. Requires session_id. With an active file-transfer lease, returns active=true and request_id and marks confirmation pending, without cancelling the transfer or releasing the lease. Then call terminal_resolve_file_transfer_cancel with the same session_id and request_id: cancel=true only for explicit user confirmation (y/Y), otherwise false to resume. Unanswered confirmation expires after 30 seconds; true signals the owner and waits for lease release. Without a file-transfer lease, returns active=false. To observe the final transfer result, use terminal_wait_file_transfer."
}

// InputSchema describes the observed Session.
func (*beginFileTransferCancelTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
	}, Required: []string{"session_id"}}
}

// Call returns inactive for an ordinary terminal Session or a request ID that
// must accompany the user's confirmation answer.
func (t *beginFileTransferCancelTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args fileTransferControlInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	request, err := t.application.BeginFileTransferCancelForClient(ctx, args.SessionID)
	if err != nil {
		return nil, err
	}
	return tool.Result{"active": request.Active, "request_id": request.RequestID, "state": request.State}, nil
}

// resolveFileTransferCancelTool applies one confirmation answer.
type resolveFileTransferCancelTool struct{ *sessionTools }

// Name returns the stable cancellation-resolution Tool identifier.
func (*resolveFileTransferCancelTool) Name() string { return "terminal_resolve_file_transfer_cancel" }

// Description explains that only cancel=true stops a transfer.
func (*resolveFileTransferCancelTool) Description() string {
	return "Resolve a file-transfer cancellation confirmation; false resumes and true waits for safe cleanup and lease release."
}

// InputSchema describes the request ID and explicit confirmation answer.
func (*resolveFileTransferCancelTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
		"request_id": {Type: "string", Description: "Request ID returned by terminal_begin_file_transfer_cancel."},
		"cancel":     {Type: "boolean", Description: "True only for an explicit y/Y answer."},
	}, Required: []string{"session_id", "request_id", "cancel"}}
}

// Call resumes immediately or waits for confirmed cancellation cleanup.
func (t *resolveFileTransferCancelTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var args fileTransferControlInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	result, err := t.application.ResolveFileTransferCancel(ctx, args.SessionID, args.RequestID, args.Cancel)
	if err != nil {
		return nil, err
	}
	return tool.Result{"state": result.State, "transferred": result.Transferred, "total": result.Total, "percent": result.Percent}, nil
}

// fileTransferCheckpointTool blocks the lease owner only while a local user is
// deciding whether to cancel at a safe protocol boundary.
type fileTransferCheckpointTool struct{ *sessionTools }

// Name returns the stable transfer checkpoint Tool identifier.
func (*fileTransferCheckpointTool) Name() string { return "terminal_file_transfer_checkpoint" }

// Description distinguishes owner-side cancellation checks from observation and reporting.
func (*fileTransferCheckpointTool) Description() string {
	return "For the transfer process: check cancellation at a safe protocol block boundary using session_id and the active file-transfer lease's owner capability. Returns action=continue or action=cancel, blocking while user confirmation is pending until answered or expired. On cancel, the caller must perform protocol cleanup and release its lease; this tool does neither. Use terminal_wait_file_transfer to observe the final transfer result, terminal_report_file_transfer to publish progress/results, and terminal_resolve_file_transfer_cancel to answer a request from terminal_begin_file_transfer_cancel. This is not a transfer-completion wait or a confirmation answer."
}

// InputSchema describes the Session and its opaque lease capability.
func (*fileTransferCheckpointTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
		"owner":      {Type: "string", Description: "Opaque owner capability for the active file-transfer lease."},
	}, Required: []string{"session_id", "owner"}}
}

// Call returns continue or cancel after any pending confirmation is resolved.
func (t *fileTransferCheckpointTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var args fileTransferControlInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	action, err := t.application.FileTransferCheckpoint(ctx, args.SessionID, args.Owner)
	if err != nil {
		return nil, err
	}
	return tool.Result{"action": string(action)}, nil
}

// releaseLeaseTool releases a caller-owned exclusive Session lease.
type releaseLeaseTool struct{ *sessionTools }

// Name returns the stable lease-release Tool identifier.
func (*releaseLeaseTool) Name() string { return "terminal_release_lease" }

// Description explains that release is idempotent for an already absent lease.
func (*releaseLeaseTool) Description() string {
	return "Release an exclusive Session lease owned by this operation."
}

// InputSchema describes the target and opaque owner capability.
func (*releaseLeaseTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"session_id": {Type: "string", Description: activeSessionIDDescription},
		"owner":      {Type: "string", Description: "Opaque caller-generated lease owner capability."},
	}, Required: []string{"session_id", "owner"}}
}

// Call releases the lease after verifying the owner capability.
func (t *releaseLeaseTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args leaseInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	if err := t.application.ReleaseLeaseForClient(ctx, args.SessionID, args.Owner); err != nil {
		return nil, err
	}
	return tool.Result{"released": true}, nil
}

type closeTool struct{ *sessionTools }

// Name returns the stable terminal_close Tool identifier.
func (*closeTool) Name() string { return "terminal_close" }

// Description explains that the Tool closes and unregisters an active Session.
func (*closeTool) Description() string {
	return "Close the shared terminal Session for every attached client and release its transport; use terminal_session_detach to record only one client's departure without closing it."
}

// InputSchema describes the session ID required to close a Session.
func (*closeTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{
		Type: "object",
		Properties: map[string]tool.InputProperty{
			"session_id": {Type: "string", Description: activeSessionIDDescription},
		},
		Required: []string{"session_id"},
	}
}

// Call delegates Manager removal and terminal cleanup to the application use case.
func (t *closeTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var args closeInput
	if err := decodeInput(input, &args); err != nil {
		return nil, err
	}
	identifier := strings.TrimSpace(args.SessionID)
	if identifier == "" {
		return nil, ErrSessionIDRequired
	}
	closed, err := t.application.CloseSessionForClient(ctx, identifier)
	if err != nil {
		if errors.Is(err, app.ErrSessionNotFound) {
			return nil, fmt.Errorf("%w: %q", ErrSessionNotFound, identifier)
		}
		return nil, fmt.Errorf("close session %q: %w", identifier, err)
	}
	return tool.Result{"session_id": closed.ID, "session_ref": closed.Metadata.Reference, "closed": true}, nil
}

type openSerialInput struct {
	Profile     string  `json:"profile"`
	ConfigPath  string  `json:"config_path"`
	Save        string  `json:"save"`
	Port        *string `json:"port"`
	Baud        *int    `json:"baud"`
	DataBits    *int    `json:"data_bits"`
	Parity      *string `json:"parity"`
	StopBits    *string `json:"stop_bits"`
	FlowControl *string `json:"flow_control"`
	Wake        *bool   `json:"wake"`
	Label       string  `json:"label"`
}

type readInput struct {
	SessionID string                `json:"session_id"`
	Cursor    *session.OutputCursor `json:"cursor"`
	MaxBytes  int                   `json:"max_bytes"`
	Encoding  string                `json:"encoding"`
	TimeoutMS *int64                `json:"timeout_ms"`
}

type activityInput struct {
	SessionID string                  `json:"session_id"`
	Cursor    *session.ActivityCursor `json:"cursor"`
	MaxEvents int                     `json:"max_events"`
	TimeoutMS *int64                  `json:"timeout_ms"`
}

type eventInput struct {
	SessionID string               `json:"session_id"`
	Cursor    *session.EventCursor `json:"cursor"`
	MaxEvents int                  `json:"max_events"`
	TimeoutMS *int64               `json:"timeout_ms"`
}

type fileTransferWaitInput struct {
	SessionID  string               `json:"session_id"`
	TransferID string               `json:"transfer_id"`
	Cursor     *session.EventCursor `json:"cursor"`
	MaxEvents  int                  `json:"max_events"`
	TimeoutMS  *int64               `json:"timeout_ms"`
}

type attachmentInput struct {
	SessionID string `json:"session_id"`
	Actor     string `json:"actor"`
}

type fileTransferEventInput struct {
	SessionID  string         `json:"session_id"`
	Owner      string         `json:"owner"`
	TransferID string         `json:"transfer_id"`
	Type       string         `json:"type"`
	Actor      string         `json:"actor"`
	Metadata   map[string]any `json:"metadata"`
}

type fileTransferControlInput struct {
	SessionID string `json:"session_id"`
	Owner     string `json:"owner"`
	RequestID string `json:"request_id"`
	Cancel    bool   `json:"cancel"`
}

type deviceEventsInput struct {
	Cursor    *device.Cursor `json:"cursor"`
	MaxEvents int            `json:"max_events"`
	TimeoutMS *int64         `json:"timeout_ms"`
}

type connectionDecisionInput struct {
	Transport string `json:"transport"`
	Endpoint  string `json:"endpoint"`
}

type deviceResult struct {
	DeviceID       string `json:"device_id"`
	IdentityMethod string `json:"identity_method"`
	Persistent     bool   `json:"persistent"`
	Transport      string `json:"transport"`
	Endpoint       string `json:"endpoint"`
	State          string `json:"state"`
	VID            string `json:"vid"`
	PID            string `json:"pid"`
	USBSerial      string `json:"usb_serial"`
	Manufacturer   string `json:"manufacturer"`
	Product        string `json:"product"`
	USBPath        string `json:"usb_path"`
	FirstSeen      string `json:"first_seen"`
	LastSeen       string `json:"last_seen"`
}

type deviceEventResult struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Transport string `json:"transport"`
	Endpoint  string `json:"endpoint"`
}

type activityEventResult struct {
	Client    session.ClientIdentity `json:"client,omitzero"`
	Timestamp string                 `json:"timestamp"`
	Actor     string                 `json:"actor"`
	Operation string                 `json:"operation"`
	Data      string                 `json:"data"`
	Encoding  string                 `json:"encoding"`
}

type sessionEventResult struct {
	Client    session.ClientIdentity `json:"client,omitzero"`
	ID        uint64                 `json:"id"`
	Timestamp string                 `json:"timestamp"`
	SessionID string                 `json:"session_id"`
	Type      string                 `json:"type"`
	Actor     string                 `json:"actor"`
	Metadata  map[string]any         `json:"metadata,omitempty"`
}

type writeInput struct {
	SessionID string        `json:"session_id"`
	Data      string        `json:"data"`
	Encoding  string        `json:"encoding"`
	Actor     session.Actor `json:"actor"`
}

type executeCommandInput struct {
	SessionID string `json:"session_id"`
	Command   string `json:"command"`
	TimeoutMS *int64 `json:"timeout_ms"`
}

type leasedWriteInput struct {
	SessionID string        `json:"session_id"`
	Owner     string        `json:"owner"`
	Data      string        `json:"data"`
	Encoding  string        `json:"encoding"`
	Actor     session.Actor `json:"actor"`
}

type leaseInput struct {
	SessionID string `json:"session_id"`
	Owner     string `json:"owner"`
	Type      string `json:"type"`
}

type closeInput struct {
	SessionID string `json:"session_id"`
}

type sessionSummary struct {
	Control   *app.ControlStatus `json:"control,omitempty"`
	ID        string             `json:"session_id"`
	Reference string             `json:"session_ref"`
	Transport string             `json:"transport"`
	Endpoint  string             `json:"endpoint"`
	Label     string             `json:"label"`
	State     string             `json:"state"`
	Lease     *leaseSummary      `json:"lease,omitempty"`
}

type leaseSummary struct {
	Type       string `json:"type"`
	TransferID string `json:"transfer_id,omitempty"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
	State      string `json:"state"`
}

func leaseResult(lease app.SessionLease) tool.Result {
	result := tool.Result{"session_id": lease.SessionID, "type": string(lease.Type), "created_at": lease.CreatedAt.Format(time.RFC3339Nano), "expires_at": lease.ExpiresAt.Format(time.RFC3339Nano), "state": lease.State}
	if lease.Control.Version != "" {
		result["control"] = lease.Control
	}
	if lease.Client != (session.ClientIdentity{}) {
		result["client"] = lease.Client
	}
	if lease.TransferID != "" {
		result["transfer_id"] = lease.TransferID
	}
	return result
}

// validateSessionLabel keeps display-oriented metadata safe for future CLI and
// log renderers. Empty labels and duplicate printable labels are intentional;
// labels are never used to address or identify Sessions.
func validateSessionLabel(label string) error {
	for _, r := range label {
		if unicode.IsControl(r) {
			return ErrInvalidSessionLabel
		}
	}
	return nil
}

// decodeInput rejects unknown fields so tool callers receive stable validation
// errors instead of silently ignoring an option they expected to take effect.
func decodeInput(input json.RawMessage, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("decode tool input: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("decode tool input: multiple JSON values")
		}
		return fmt.Errorf("decode tool input: %w", err)
	}
	return nil
}

// waitContext derives the optional per-call timeout without hiding parent
// cancellation. A timeout is only meaningful for cursor reads, which the
// caller validates before invoking this helper.
func waitContext(parent context.Context, timeoutMS *int64) (context.Context, context.CancelFunc, error) {
	if timeoutMS == nil {
		return parent, func() {}, nil
	}
	if *timeoutMS <= 0 {
		return nil, nil, ErrInvalidWaitTimeout
	}
	if *timeoutMS > int64(maxWaitTimeout/time.Millisecond) {
		return nil, nil, ErrWaitTimeoutTooLarge
	}
	timeout := time.Duration(*timeoutMS) * time.Millisecond
	ctx, cancel := context.WithTimeout(parent, timeout)
	return ctx, cancel, nil
}

func terminalCommandContext(parent context.Context, timeoutMS *int64) (context.Context, context.CancelFunc, error) {
	if timeoutMS == nil {
		ctx, cancel := context.WithTimeout(parent, defaultTerminalCommandTimeout)
		return ctx, cancel, nil
	}
	return waitContext(parent, timeoutMS)
}

// encodeOutput converts raw Ring Buffer bytes to the requested lossless
// representation. UTF-8 rejects malformed byte sequences rather than letting
// Go's string conversion make callers mistake replacement text for source data.
func encodeOutput(data []byte, requested string) (string, string, error) {
	encoding := strings.ToLower(strings.TrimSpace(requested))
	if encoding == "" {
		encoding = "utf8"
	}
	switch encoding {
	case "utf8":
		if !utf8.Valid(data) {
			return "", "", ErrInvalidUTF8Output
		}
		return string(data), encoding, nil
	case "hex":
		return hex.EncodeToString(data), encoding, nil
	case "base64":
		return base64.StdEncoding.EncodeToString(data), encoding, nil
	default:
		return "", "", fmt.Errorf("%w: %q", ErrInvalidEncoding, requested)
	}
}

// decodePayload validates all encoded input before Session.Write is called, so
// malformed hexadecimal or Base64 can never cause a partial terminal write.
func decodePayload(requested, data string) ([]byte, error) {
	encoding := strings.ToLower(strings.TrimSpace(requested))
	if encoding == "" {
		encoding = "utf8"
	}
	if err := validatePayloadSizeBeforeDecode(encoding, data); err != nil {
		return nil, err
	}
	switch encoding {
	case "utf8":
		return []byte(data), nil
	case "hex":
		normalized := strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, data)
		decoded, err := hex.DecodeString(normalized)
		if err != nil {
			return nil, fmt.Errorf("decode hex payload: %w", err)
		}
		return decoded, nil
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			return nil, fmt.Errorf("decode base64 payload: %w", err)
		}
		return decoded, nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidEncoding, requested)
	}
}

// validatePayloadSizeBeforeDecode rejects input that cannot fit within the
// application write limit without first allocating a second decoded copy. The
// Application repeats the decoded-byte check so non-MCP adapters cannot bypass
// the same boundary.
func validatePayloadSizeBeforeDecode(encoding, data string) error {
	tooLarge := func() error {
		return fmt.Errorf("%w: maximum %d decoded bytes", app.ErrWritePayloadTooLarge, app.MaxSessionWriteBytes)
	}
	switch encoding {
	case "utf8":
		if len(data) > app.MaxSessionWriteBytes {
			return tooLarge()
		}
	case "hex":
		encodedBytes := 0
		for _, value := range data {
			if unicode.IsSpace(value) {
				continue
			}
			encodedBytes += utf8.RuneLen(value)
			if encodedBytes > 2*app.MaxSessionWriteBytes {
				return tooLarge()
			}
		}
	case "base64":
		encodedBytes := 0
		maxEncodedBytes := base64.StdEncoding.EncodedLen(app.MaxSessionWriteBytes)
		var previous, last byte
		for index := range len(data) {
			value := data[index]
			if value == '\r' || value == '\n' {
				continue
			}
			encodedBytes++
			if encodedBytes > maxEncodedBytes {
				return tooLarge()
			}
			previous, last = last, value
		}
		decodedBytes := encodedBytes / 4 * 3
		if last == '=' {
			decodedBytes--
		}
		if previous == '=' {
			decodedBytes--
		}
		if decodedBytes > app.MaxSessionWriteBytes {
			return tooLarge()
		}
	default:
		return fmt.Errorf("%w: %q", ErrInvalidEncoding, encoding)
	}
	return nil
}
