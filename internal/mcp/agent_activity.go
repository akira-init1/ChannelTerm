package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

// activityToolDetails chooses fields by the public MCP name. Empty entries
// explicitly describe calls whose tool name or resolved target is the summary.
type activityToolDetails struct {
	list, kind              string
	actions                 []string
	usesTimeout, readsBytes bool
}

var activityTools = map[string]activityToolDetails{
	"authorization_request":                 {actions: []string{"create", "status", "cancel"}},
	"channel_info":                          {},
	"channel_connect":                       {},
	"channel_list":                          {list: "channels"},
	"terminal_list_sessions":                {list: "sessions"},
	"terminal_read":                         {kind: "output", usesTimeout: true, readsBytes: true},
	"terminal_wait":                         {kind: "output", usesTimeout: true, readsBytes: true},
	"terminal_read_activity":                {list: "events", kind: "activity", usesTimeout: true},
	"terminal_wait_activity":                {list: "events", kind: "activity", usesTimeout: true},
	"terminal_session_events":               {list: "events", kind: "session_events", usesTimeout: true},
	"terminal_wait_file_transfer":           {kind: "file_transfer", usesTimeout: true},
	"terminal_session_attach":               {},
	"terminal_session_detach":               {},
	"terminal_report_file_transfer":         {kind: "file_transfer"},
	"terminal_exec":                         {usesTimeout: true},
	"terminal_write":                        {},
	"terminal_write_leased":                 {},
	"terminal_acquire_lease":                {},
	"terminal_renew_lease":                  {},
	"terminal_release_lease":                {},
	"terminal_begin_file_transfer_cancel":   {kind: "file_transfer"},
	"terminal_resolve_file_transfer_cancel": {kind: "file_transfer"},
	"terminal_file_transfer_checkpoint":     {kind: "file_transfer"},
	"terminal_open_serial":                  {kind: "serial"},
	"terminal_list_serial_ports":            {list: "ports"},
	"terminal_list_devices":                 {list: "devices"},
	"terminal_read_device_events":           {list: "events", kind: "device_events", usesTimeout: true},
	"terminal_wait_device_event":            {list: "events", kind: "device_events", usesTimeout: true},
	"terminal_get_connection_decision":      {kind: "device"},
	"terminal_close":                        {},
	"host_idle_status":                      {},
	"terminal_control":                      {list: "connections", actions: []string{"status", "begin", "renew", "end", "takeover", "allow", "result", "wait", "protect", "unprotect", "policies", "protect_saved", "unprotect_saved"}},
	"client_instance":                       {list: "instances", actions: []string{"register", "renew", "end", "list", "use", "unuse", "delegate"}},
	"file_transfer_list":                    {list: "transfers"},
	"file_transfer":                         {actions: []string{"start", "status", "cancel", "interrupt"}},
	"terminal_enter_uboot":                  {usesTimeout: true},
	"terminal_export_diagnostics":           {},
	"terminal_read_diagnostic":              {readsBytes: true},
	"debug_start":                           {},
	"debug_command":                         {actions: []string{"break_insert", "break_delete", "continue", "next", "step", "finish", "interrupt", "stack", "arguments", "variables", "threads", "thread", "frame", "registers", "register_names", "evaluate", "renew"}},
	"debug_events":                          {list: "events", usesTimeout: true},
	"debug_stop":                            {},
	"debug_overview":                        {list: "operations"},
	"debug_observation_register":            {},
	"debug_observation_report":              {},
	"debug_bridge_list":                     {list: "bridges"},
	"debug_bridge_start":                    {},
	"debug_bridge_status":                   {},
	"debug_bridge_renew":                    {},
	"debug_bridge_close":                    {},
	"debug_bridge_restore":                  {},
	"debug_bridge_report":                   {},
}

func activityOutcome(result *protocol.CallToolResult, responseErr, callErr error) app.AgentCallStatus {
	if errors.Is(callErr, context.DeadlineExceeded) || errors.Is(responseErr, context.DeadlineExceeded) {
		return app.AgentCallTimeout
	}
	if errors.Is(callErr, context.Canceled) || errors.Is(responseErr, context.Canceled) || errors.Is(callErr, app.ErrControlInterrupted) {
		return app.AgentCallCancelled
	}
	if result == nil || result.IsError || responseErr != nil || callErr != nil {
		return app.AgentCallFailed
	}
	if fields, ok := result.StructuredContent.(tool.Result); ok && fields["action"] == nil {
		if wait, ok := fields["wait"].(interface{ ActivityTimedOut() bool }); ok && wait.ActivityTimedOut() {
			return app.AgentCallTimeout
		}
	}
	return app.AgentCallCompleted
}

func observeActivityInput(ctx context.Context, exposed exposedTool, raw json.RawMessage) {
	if len(raw) > 64*1024 || !app.ObservingAgentCall(ctx) {
		return
	}
	rule := activityTools[exposed.name]
	// Decode only allowlisted scalar fields. In particular this must never
	// decode or copy a write payload, an owner proof or an SSH profile.
	var input struct {
		Action         string `json:"action"`
		Type           string `json:"type"`
		Mode           string `json:"mode"`
		Transport      string `json:"transport"`
		Direction      string `json:"direction"`
		TimeoutMS      int64  `json:"timeout_ms"`
		TimeoutSeconds int64  `json:"timeout_seconds"`
		WaitMS         int64  `json:"wait_ms"`
		WaitSeconds    int64  `json:"wait_seconds"`
		MaxBytes       int64  `json:"max_bytes"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return
	}
	details := app.AgentOperationDetails{Kind: rule.kind}
	if slices.Contains(rule.actions, input.Action) {
		details.Action = input.Action
	}
	if rule.usesTimeout && input.TimeoutMS > 0 && input.TimeoutMS <= 86_400_000 {
		details.TimeoutMS = input.TimeoutMS
	}
	if rule.readsBytes && input.MaxBytes > 0 && input.MaxBytes <= 1<<30 {
		details.RequestedBytes = input.MaxBytes
	}
	switch exposed.name {
	case "terminal_read", "terminal_wait":
		if input.MaxBytes == 0 {
			details.RequestedBytes = session.DefaultAIReadLimit
		}
	case "terminal_read_diagnostic":
		if input.MaxBytes == 0 {
			details.RequestedBytes = 65536
		}
	case "terminal_exec":
		if input.TimeoutMS == 0 {
			details.TimeoutMS = 30000
		}
	case "debug_events":
		if input.TimeoutMS == 0 {
			details.TimeoutMS = 10000
		}
	case "terminal_open_serial":
		details.Transport = "serial"
	case "terminal_acquire_lease":
		details.Kind = activityEnum(input.Type, string(app.LeaseTypeTerminal), string(app.LeaseTypeFileTransfer), "debug")
	case "terminal_control":
		if input.WaitSeconds > 0 && input.WaitSeconds <= 3600 {
			details.TimeoutMS = input.WaitSeconds * 1000
		}
	case "terminal_enter_uboot":
		details.Kind = activityEnum(input.Mode, "listen", "reboot")
		if input.TimeoutMS == 0 {
			details.TimeoutMS = 60000
		}
	case "debug_observation_register":
		details.Kind = activityEnum(input.Mode, "tcp", "ssh_tunnel", "ssh_stdio", "ssh_terminal", "ssh_terminal_tcp")
	case "file_transfer":
		details.Transport = activityEnum(input.Transport, "serial", "sftp", "scp")
		details.Direction = activityEnum(input.Direction, "send", "receive")
		if input.TimeoutSeconds > 0 && input.TimeoutSeconds <= 86400 {
			details.TimeoutMS = input.TimeoutSeconds * 1000
		}
		if input.WaitMS > 0 && input.WaitMS <= 30000 {
			details.TimeoutMS = input.WaitMS
		}
	}
	app.UpdateAgentActivity(ctx, func(record *app.AgentCallActivity) { record.OperationDetails = details })
}

func observeActivityResult(ctx context.Context, name string, result tool.Result) {
	if result == nil || !app.ObservingAgentCall(ctx) {
		return
	}
	var target string
	switch name {
	case "terminal_open_serial", "terminal_close", "terminal_exec":
		target, _ = result["session_id"].(string)
	case "terminal_control":
		if v, ok := result["control"].(app.ControlStatus); ok {
			target = v.SessionID
		}
		if v, ok := result["result"].(app.ControlResult); ok {
			target = v.SessionID
		}
	case "client_instance":
		if v, ok := result["use"].(app.InstanceUse); ok {
			target = v.SessionID
		}
	case "debug_observation_register", "debug_observation_report":
		if v, ok := result["operation"].(app.DebugObservation); ok {
			target = v.SessionID
		}
	}
	switch status := result["status"].(type) {
	case app.DebugStatus:
		target = status.SessionID
	case app.BridgeStatus:
		target = status.SessionID
	case app.TransferStatus:
		target = status.SessionID
		app.ObserveAgentTransfer(ctx, status)
	}
	app.ObserveAgentSession(ctx, target)
	app.UpdateAgentActivity(ctx, func(record *app.AgentCallActivity) {
		details := &record.OperationDetails
		if list := activityTools[name].list; list != "" {
			if value := reflect.ValueOf(result[list]); value.Kind() == reflect.Slice {
				details.Count = activityInt(int64(value.Len()))
			}
		}
		switch name {
		case "terminal_read", "terminal_wait", "terminal_read_diagnostic":
			details.BytesRead = activityNumber(result["bytes_read"])
		case "terminal_write", "terminal_write_leased", "terminal_enter_uboot":
			if n := activityNumber(result["bytes_written"]); n != nil {
				details.BytesWritten = n
			}
		case "terminal_exec":
			details.ExitCode = activityNumber(result["exit_code"])
		case "terminal_export_diagnostics":
			details.SizeBytes = activityNumber(result["size"])
		case "terminal_resolve_file_transfer_cancel":
			if n := activityNumber(result["transferred"]); n != nil {
				record.Progress.Bytes = max(0, *n)
				if total := activityNumber(result["total"]); total != nil {
					record.Progress.Total = max(0, *total)
				}
			}
		case "file_transfer":
			if status, ok := result["status"].(app.TransferStatus); ok {
				details.Transport = activityEnum(status.Transport, "serial", "sftp", "scp")
			}
		}
	})
}

func activityEnum(value string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return ""
}

func activityInt(n int64) *int64 { return &n }

func activityNumber(value any) *int64 {
	switch n := value.(type) {
	case int:
		return activityInt(int64(n))
	case int64:
		return activityInt(n)
	case json.Number:
		if parsed, err := n.Int64(); err == nil {
			return activityInt(parsed)
		}
	}
	return nil
}
