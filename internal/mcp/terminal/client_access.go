package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

// authorizedTool enforces the application access contract for each invocation.
// MCP readOnlyHint annotations are descriptive and are never authorization.
type authorizedTool struct {
	tool.Tool
	application *app.Application
}

func (t authorizedTool) Call(ctx context.Context, input json.RawMessage) (result tool.Result, callErr error) {
	var generation string
	effect := clientEffect(t.Name())
	if err := app.CheckClientAccess(ctx, effect); err != nil {
		return nil, err
	}
	if t.application != nil {
		var err error
		var release func()
		ctx, release, err = t.application.GuardMasterValve(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
		// Classify by the reviewed tool contract. A session_id typed into an
		// inventory request cannot turn the response into a single-resource read.
		var inventory, filtered bool
		switch t.Name() {
		case "channel_info", "channel_list", "terminal_list_sessions", "file_transfer_list", "client_instance":
			inventory, filtered = true, true
		case "terminal_list_serial_ports", "terminal_list_devices", "terminal_read_device_events", "terminal_get_connection_decision",
			"host_idle_status", "debug_overview", "debug_bridge_list", "terminal_read_diagnostic":
			inventory = true
		}
		if inventory {
			var finish func() error
			ctx, finish, err = t.application.GuardValveInventory(ctx, filtered)
			if err != nil {
				return nil, err
			}
			defer func() {
				if denied := finish(); denied != nil {
					result, callErr = nil, denied
				}
			}()
		}
	}
	if t.application != nil && app.ClientIdentityFromContext(ctx).Kind == "agent" {
		if err := t.application.RecheckBusinessAccess(ctx); err != nil {
			return nil, err
		}
	}
	// Host-wide inventory and retained results can have no Session guard.
	// Fence a response prepared while its credential was being retired.
	defer func(authenticated context.Context) {
		if err := app.CheckClientAccess(authenticated, effect); err != nil {
			result, callErr = fencedResult(t.Name(), result, err)
		}
	}(ctx)
	if t.application != nil && t.Name() != "client_instance" {
		var err error
		ctx, err = t.application.BindClientInstance(ctx, "mcp")
		if err != nil {
			return nil, err
		}
		if t.Name() == "authorization_request" {
			return t.Tool.Call(ctx, input)
		}
		// Lists and discovery do not implicitly keep every device in use.
		var target struct {
			Action    string `json:"action"`
			SessionID string `json:"session_id"`
			Channel   string `json:"channel"`
			ChannelID string `json:"channel_id"`
			DebugID   string `json:"debug_id"`
			BridgeID  string `json:"bridge_id"`
		}
		_ = json.Unmarshal(input, &target)
		if t.Name() == "terminal_control" && target.Action == "result" {
			// A retained receipt owns its original registration. Resolving the
			// live Session here would pin presence and policy to a successor.
			return t.Tool.Call(ctx, input)
		}
		statusQuery := t.Name() == "terminal_control" && target.Action == "status"
		hiddenTarget := app.ErrClientPermissionDenied
		if target.SessionID != "" {
			hiddenTarget = app.ErrSessionNotFound
		} else if statusQuery && (target.ChannelID != "" || target.Channel != "") {
			if err := app.CheckClientAccess(ctx, app.ClientWrite); err != nil {
				return nil, err
			}
		}
		if (supportsChannelSelector(t.Name()) || t.Name() == "terminal_control" || t.Name() == "file_transfer") && (target.ChannelID != "" || target.Channel != "") {
			defer func(identity context.Context) {
				if callErr == app.ErrClientPermissionDenied {
					callErr = t.application.ExplainChannelDenial(identity, target.ChannelID, target.Channel)
				}
			}(ctx)
		}
		callTarget := target.SessionID
		if supportsChannelSelector(t.Name()) {
			selected, err := t.selectTerminal(ctx, input)
			if err != nil {
				return nil, err
			}
			ctx, input = selected.ctx, selected.input
			callTarget, generation = selected.reference, selected.generation
			target.SessionID = callTarget
		}
		if callTarget == "" && (target.ChannelID != "" || target.Channel != "") && (t.Name() == "file_transfer" || t.Name() == "terminal_control") {
			callTarget = t.application.BoundChannelReference(ctx, target.ChannelID, target.Channel)
			if t.Name() == "terminal_control" && callTarget == "" {
				return nil, app.ErrClientPermissionDenied
			}
		}
		if callTarget == "" && target.DebugID != "" {
			callTarget = t.application.OperationSessionReference(target.DebugID)
		}
		if callTarget == "" && target.BridgeID != "" {
			callTarget = t.application.OperationSessionReference(target.BridgeID)
		}
		var finish func() error
		guard := t.application.GuardSessionCall
		if callTarget != "" {
			switch t.Name() {
			case "terminal_read", "terminal_read_activity", "terminal_session_events", "terminal_session_attach", "terminal_session_detach", "terminal_wait_file_transfer", "terminal_export_diagnostics":
				guard = t.application.GuardTerminalReadCall
			}
		}
		ctx, finish, err = guard(ctx, callTarget)
		if err != nil {
			if statusQuery {
				return nil, hiddenTarget
			}
			return nil, err
		}
		guarded := ctx
		defer func() {
			if denied := finish(); denied != nil {
				result, callErr = fencedResult(t.Name(), result, denied)
				if statusQuery {
					callErr = hiddenTarget
				}
			} else if callErr != nil && t.Name() != "file_transfer" && !statusQuery {
				if notice, ok := t.application.InterruptedNoticeForRequest(guarded, callTarget); ok && notice.Status != "allowed" {
					result, callErr = interruptedToolResult(t.Name(), result, notice)
				}
			}
		}()
		// Saved SSH login owns a bounded Host work reference. Application checks
		// its independent connection delegation and any supplied instance scope.
		if t.Name() == "channel_connect" {
			return t.Tool.Call(ctx, input)
		}
		if t.Name() != "terminal_control" && effect != app.ClientRead {
			if err = app.RequireControlIdentity(ctx); err != nil {
				return nil, err
			}
			if target.SessionID != "" {
				if t.Name() == "terminal_close" || t.Name() == "terminal_begin_file_transfer_cancel" || t.Name() == "terminal_resolve_file_transfer_cancel" {
					err = t.application.CheckControlGeneration(ctx, target.SessionID)
				} else {
					err = t.application.CheckSessionControl(ctx, target.SessionID)
				}
			}
			if err != nil {
				return nil, err
			}
		}
		// File actions bind their own worker or retained task in Application.
		// A second Session use here would tie admission to a foreground instance.
		if t.Name() == "file_transfer" {
			return t.Tool.Call(ctx, input)
		}
		var done func()
		switch t.Name() {
		case "terminal_read", "terminal_read_activity", "terminal_session_events", "terminal_wait_file_transfer":
			ctx, done, err = t.application.BeginBoundedRead(ctx, callTarget, t.Name())
		default:
			ctx, done, err = t.application.BeginClientCall(ctx, callTarget, t.Name(), effect != app.ClientRead)
		}
		if err != nil {
			if statusQuery {
				return nil, hiddenTarget
			}
			return nil, err
		}
		defer done()
	}
	result, callErr = t.Tool.Call(ctx, input)
	if callErr == nil && generation != "" {
		result["registration_generation"] = generation
	}
	return result, callErr
}

// A write receipt can report a confirmed prefix after an operator closes the
// valve. Terminal output, operation details and retired-credential results
// remain fenced even if the adapter had already prepared them.
func fencedResult(name string, original tool.Result, denied error) (tool.Result, error) {
	valveClosed := errors.Is(denied, app.ErrValveClosed) || errors.Is(denied, app.ErrChannelValveClosed)
	if valveClosed && (name == "terminal_write" || name == "terminal_write_leased") {
		if n, ok := original["bytes_written"].(int); ok && n > 0 {
			return tool.Result{"bytes_written": n}, denied
		}
	}
	return nil, denied
}

// clientEffect admits only tools whose minimum access has been reviewed.
func clientEffect(name string) app.ClientEffect {
	switch name {
	case "channel_connect", "authorization_request":
		return app.ClientConnect
	case "channel_info", "channel_list":
		return app.ClientRead
	case "client_instance", "terminal_control", "file_transfer", "file_transfer_list", "host_idle_status":
		// Application checks start/cancel write grants and task ownership;
		// status remains available after a client's write grant is revoked.
		return app.ClientRead
	case "terminal_list_sessions", "terminal_read", "terminal_read_activity", "terminal_session_events", "terminal_wait_file_transfer",
		"terminal_list_serial_ports", "terminal_list_devices", "terminal_read_device_events", "terminal_get_connection_decision",
		"terminal_read_diagnostic", "debug_overview", "debug_bridge_list", "debug_bridge_status", "terminal_session_attach", "terminal_session_detach":
		return app.ClientRead
	case "terminal_write", "terminal_write_leased", "terminal_exec", "terminal_enter_uboot",
		"terminal_report_file_transfer", "terminal_acquire_lease", "terminal_renew_lease",
		"terminal_release_lease", "terminal_file_transfer_checkpoint", "terminal_export_diagnostics",
		"debug_observation_register", "debug_observation_report", "debug_start", "debug_command", "debug_events", "debug_stop", "debug_bridge_start", "debug_bridge_renew", "debug_bridge_close", "debug_bridge_restore", "debug_bridge_report":
		return app.ClientWrite
	case "terminal_open_serial", "terminal_close", "terminal_begin_file_transfer_cancel", "terminal_resolve_file_transfer_cancel":
		return app.ClientManage
	default:
		return app.ClientUnknown
	}
}

func authorizeTools(tools []tool.Tool, application *app.Application) []tool.Tool {
	for i := range tools {
		tools[i] = authorizedTool{Tool: tools[i], application: application}
	}
	return tools
}
