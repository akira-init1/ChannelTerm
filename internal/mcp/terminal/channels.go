package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

type channelDiscoveryTool struct {
	name        string
	application *app.Application
}

type channelConnectTool struct{ application *app.Application }

// Name returns the stable tool identifier.
func (channelConnectTool) Name() string { return "channel_connect" }

// Description specifies the connection-only effect.
func (channelConnectTool) Description() string {
	return "Request a fresh or existing SSH connection to an explicitly authorized saved Channel. An authenticated Agent can submit the Channel ID alone. If instance metadata is supplied, it must identify a live unrestricted root instance. The connection receipt grants no terminal or file access."
}

// InputSchema accepts only an immutable saved ID.
func (channelConnectTool) InputSchema() tool.InputSchema {
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{"channel_id": {Type: "string", Description: "Immutable saved SSH Channel ID."}}, Required: []string{"channel_id"}}
}

// Call never returns Host paths, SSH errors or terminal control capabilities.
func (t channelConnectTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var q struct {
		ChannelID string `json:"channel_id"`
	}
	if err := decodeDebug(input, &q); err != nil {
		return nil, errors.New("expected only a saved SSH Channel ID")
	}
	reused, err := t.application.ConnectSavedSSH(ctx, q.ChannelID)
	if err != nil {
		if errors.Is(err, app.ErrClientPermissionDenied) {
			return nil, app.ErrClientPermissionDenied
		}
		return nil, errors.New("saved SSH connection unavailable; check the executing Host, trust and login policy")
	}
	return tool.Result{"channel_id": q.ChannelID, "reused": reused}, nil
}

// Name returns the public MCP identifier.
func (t channelDiscoveryTool) Name() string { return t.name }

// Description explains the credential and resource scope of the lookup.
func (t channelDiscoveryTool) Description() string {
	if t.name == "channel_info" {
		return "Read authorized saved terminal resource metadata by exact nickname."
	}
	return "List saved terminal resources visible to this credential. Discovery does not connect or grant terminal access."
}

// InputSchema requires an exact nickname only for the single-resource lookup.
func (t channelDiscoveryTool) InputSchema() tool.InputSchema {
	if t.name == "channel_info" {
		return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{"channel": {Type: "string", Description: "Exact saved nickname."}}, Required: []string{"channel"}}
	}
	return tool.InputSchema{Type: "object", Properties: map[string]tool.InputProperty{}}
}

// Call projects the Application result without accepting credentials or endpoints.
func (t channelDiscoveryTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	var name string
	if t.name == "channel_info" {
		var q struct {
			Channel string `json:"channel"`
		}
		if err := decodeDebug(input, &q); err != nil || q.Channel == "" {
			return nil, errors.New("expected a Channel nickname")
		}
		name = q.Channel
	} else if err := decodeDebug(input, &struct{}{}); err != nil {
		return nil, errors.New("channel_list accepts an empty object")
	}
	channels, err := t.application.DiscoverChannels(ctx)
	if err != nil {
		return nil, err
	}
	if name == "" {
		return tool.Result{"channels": channels}, nil
	}
	for _, c := range channels {
		if c.Name == name {
			return tool.Result{"channel": c}, nil
		}
	}
	return nil, errors.New("Channel not found or unavailable to this credential")
}
