package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

type controlTool struct{ application *app.Application }

func (*controlTool) Name() string { return "terminal_control" }
func (*controlTool) Description() string {
	return "Read Session control or begin an operation. Standalone Agent control requires terminal write permission on this registration and ends after one successful raw write or lease release by default. Use multi_call=true only for a sequence that needs exclusive control, then end immediately. Writes require a live authenticated instance and current _meta io.channelterm/control version; agent raw writes also require operation_id. Scope TTL is 30 seconds. Retiring the HTTP Agent credential releases unused control and closes the original registration if the scope attempted a raw write. Human user credentials with Manage may take over an exact version/operation, then explicitly allow new AI work. Takeover revokes old writes before bounded recovery; unknown external/raw execution can close the Session. Poll result with the original version/operation even after isolation. Cleanup can be in progress, confirmed, failed or unconfirmed. An interrupted agent can call wait with its original version and operation_id until the operator allows new work or the deadline expires. Read fresh output after release. No input replay or automatic retry; a closed connection does not prove all remote processes stopped."
}
func (*controlTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"multi_call":   {Type: "boolean", Description: "For begin only. Reserve a sequence across raw writes or leases. End immediately after the sequence. Default agent control ends with one successful raw write or lease release."},
		"transport":    {Type: "string", Enum: []string{"serial", "ssh"}, Description: "Saved connection policy target."},
		"endpoint":     {Type: "string", Description: "Exact Host endpoint for a saved connection policy."},
		"locale":       {Type: "string", Description: "Human takeover interface language; defaults to English."},
		"wait_seconds": {Type: "integer", Description: "Human takeover wait limit, 1..3600 seconds (default 180)."},
		"action":       {Type: "string", Enum: []string{"status", "begin", "renew", "end", "takeover", "allow", "result", "wait", "protect", "unprotect", "policies", "protect_saved", "unprotect_saved"}},
		"session_id":   {Type: "string", Description: "Full opaque Session ID. Status returns a full snapshot to a terminal observer or only version/operation_id for a permitted device operation. Result lookup uses the original registration even after closure."},
		"channel":      {Type: "string", Description: "Exact visible saved Channel nickname for status or raw terminal control (begin, renew, end)."},
		"channel_id":   {Type: "string", Description: "Verified saved Channel ID for a control proof or raw terminal control (begin, renew, end)."},
		"version":      {Type: "string", Description: "Exact version returned by status; required except for status."},
		"operation_id": {Type: "string", Description: "Exact operation from status, or omitted when idle/human. Never substitute a successor."},
	}, Required: []string{"action"}}
}
func (t *controlTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var q struct {
		Action      string `json:"action"`
		MultiCall   bool   `json:"multi_call"`
		SessionID   string `json:"session_id"`
		Channel     string `json:"channel"`
		ChannelID   string `json:"channel_id"`
		Locale      string `json:"locale"`
		WaitSeconds int    `json:"wait_seconds"`
		Transport   string `json:"transport"`
		Endpoint    string `json:"endpoint"`
		app.ControlProof
	}
	if err := decodeDebug(input, &q); err != nil {
		return nil, err
	}
	// encoding/json matches struct tags case-insensitively. Reject aliases and
	// empty extra selectors before a request can switch its target semantics.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return nil, err
	}
	selected := 0
	properties := t.InputSchema().Properties
	for key := range fields {
		if _, ok := properties[key]; !ok {
			return nil, errors.New("unknown control input field")
		}
		switch key {
		case "session_id", "channel", "channel_id":
			selected++
			if selected > 1 {
				return nil, errors.New("select exactly one control target")
			}
		}
	}
	if q.MultiCall && q.Action != "begin" {
		return nil, errors.New("multi_call requires begin")
	}
	saved := q.ChannelID != "" || q.Channel != ""
	if saved {
		switch q.Action {
		case "status":
			if q.Version != "" || q.OperationID != "" {
				return nil, errors.New("saved Channel status takes no control proof")
			}
			proof, err := t.application.ChannelControlProof(ctx, q.ChannelID, q.Channel)
			if err != nil {
				return nil, err
			}
			return tool.Result{"action": q.Action, "proof": proof}, nil
		case "begin", "renew", "end":
			var err error
			ctx, q.SessionID, err = t.application.ResolveChannelWriter(ctx, q.ChannelID, q.Channel)
			if err != nil {
				return nil, err
			}
		default:
			return nil, errors.New("unsupported saved Channel control action")
		}
	}
	if q.Action == "policies" || q.Action == "protect_saved" || q.Action == "unprotect_saved" {
		if q.SessionID != "" || q.Version != "" || q.OperationID != "" {
			return nil, errors.New("unexpected Session target")
		}
		if q.Action != "policies" {
			if err := t.application.SetSavedConnectionPolicy(ctx, q.Transport, q.Endpoint, q.Action == "protect_saved"); err != nil {
				return nil, err
			}
		}
		keys, err := t.application.ManualConnections(ctx)
		return tool.Result{"connections": keys}, err
	}
	if q.SessionID == "" || len(q.SessionID) > 512 || len(q.Version) > 128 || len(q.OperationID) > 128 {
		return nil, errors.New("invalid control target or version")
	}
	if q.Action != "status" && q.Version == "" {
		return nil, app.ErrControlRequired
	}
	var status app.ControlStatus
	var err error
	switch q.Action {
	case "status":
		return t.sessionStatus(ctx, q.SessionID, q.ControlProof)
	case "begin":
		if q.MultiCall {
			status, err = t.application.BeginControl(ctx, q.SessionID, q.ControlProof)
		} else {
			status, err = t.application.BeginOperationControl(ctx, q.SessionID, q.ControlProof)
		}
	case "renew":
		status, err = t.application.RenewControl(ctx, q.SessionID, q.ControlProof)
	case "end":
		status, err = t.application.EndControl(ctx, q.SessionID, q.ControlProof)
	case "allow":
		status, err = t.application.AllowAI(ctx, q.SessionID, q.ControlProof)
	case "protect", "unprotect":
		status, err = t.application.SetManualOnly(ctx, q.SessionID, q.ControlProof, q.Action == "protect")
	case "wait":
		notice, e := t.application.WaitForHuman(ctx, q.SessionID, q.ControlProof)
		return tool.Result{"wait": localizeWait(notice)}, e
	case "takeover":
		ctx, err = app.WithWaitOptions(ctx, app.WaitOptions{Locale: q.Locale, Seconds: q.WaitSeconds})
		if err != nil {
			return nil, err
		}
		result, e := t.application.TakeControl(ctx, q.SessionID, q.ControlProof)
		return tool.Result{"action": q.Action, "result": result}, e
	case "result":
		result, e := t.application.ControlOutcome(ctx, q.SessionID, q.ControlProof)
		if e != nil {
			return nil, e
		}
		return tool.Result{"action": q.Action, "result": result}, nil
	default:
		return nil, errors.New("invalid control action")
	}
	if saved {
		if err != nil {
			return nil, err
		}
		return tool.Result{"action": q.Action, "proof": app.ControlProof{Version: status.Version, OperationID: status.OperationID}}, nil
	}
	if errors.Is(err, app.ErrAgentPaused) || errors.Is(err, app.ErrControlStale) {
		if notice, ok := t.application.InterruptedTaskNotice(ctx, q.SessionID, q.ControlProof); ok {
			pause := localizeWait(notice)
			return tool.Result{"wait": pause}, &pausedTaskError{pause}
		}
	}
	return tool.Result{"action": q.Action, "control": status}, err
}

func (t *controlTool) sessionStatus(ctx context.Context, id string, original app.ControlProof) (tool.Result, error) {
	reply := tool.Result{"action": "status"}
	status, err := t.application.SessionControl(ctx, id)
	if err == nil {
		reply["control"] = status
	} else if errors.Is(err, app.ErrSessionNotFound) {
		// Preserve control.version and control.operation_id for existing
		// business clients without disclosing the rest of the snapshot.
		var proof app.ControlProof
		proof, err = t.application.SessionControlProof(ctx, id)
		if errors.Is(err, app.ErrClientPermissionDenied) || errors.Is(err, app.ErrControlRequired) {
			return nil, app.ErrSessionNotFound
		}
		if err == nil {
			reply["control"] = proof
		}
	}
	if err != nil && !errors.Is(err, app.ErrAgentPaused) {
		return nil, err
	}
	if notice, ok := t.application.InterruptedTaskNotice(ctx, id, original); ok {
		reply["wait"] = localizeWait(notice)
		return reply, nil
	}
	if err != nil {
		return nil, err
	}
	return reply, nil
}
