package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

type authorizationRequestTool struct{ application *app.Application }

// Name returns the Agent-only request tool name.
func (authorizationRequestTool) Name() string { return "authorization_request" }

// Description explains the independent human decision and fresh admission.
func (authorizationRequestTool) Description() string {
	return "Create a persistent terminal.read request for a visible verified SSH Channel, or query/cancel your own request. Approval requires a separate trusted operator. After approval check access, explicitly reconnect if required, and issue a new read."
}

// InputSchema accepts a fixed operation on creation or an owned request ID.
func (authorizationRequestTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{
		"action":     {Type: "string", Enum: []string{"create", "status", "cancel"}},
		"channel_id": {Type: "string", Description: "Immutable saved SSH Channel ID for creation."},
		"operation":  {Type: "string", Enum: []string{"terminal.read"}},
		"request_id": {Type: "string", Description: "Original request for status or cancellation."},
	}, Required: []string{"action"}, OneOf: []tool.InputSchema{{Required: []string{"channel_id", "operation"}}, {Required: []string{"request_id"}}}}
}

// Call delegates ownership, identity and scope checks to Application.
func (t authorizationRequestTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var q app.SSHReadRequestInput
	if err := decodeDebug(input, &q); err != nil {
		return nil, errors.New("invalid authorization request arguments")
	}
	r, err := t.application.SSHReadRequest(ctx, q)
	if err != nil {
		// Protected store failures may contain local paths. Expose only
		// public admission and lifecycle errors to this Agent.
		for _, public := range []error{app.ErrClientPermissionDenied, app.ErrValveClosed, app.ErrChannelValveClosed, app.ErrSSHReadRequestLimit, context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, public) {
				return nil, public
			}
		}
		return nil, errors.New("authorization request unavailable")
	}
	return tool.Result{"request": r}, nil
}
