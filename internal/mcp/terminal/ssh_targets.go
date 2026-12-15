package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

// SSHListTargetsTool publishes the inventory of the authenticated loopback Host.
type SSHListTargetsTool struct{ Application *app.Application }

// Name identifies the read-only SSH inventory tool.
func (*SSHListTargetsTool) Name() string { return "terminal_list_ssh_targets" }

// Description explains the scope of the returned key and Session fields.
func (*SSHListTargetsTool) Description() string {
	return "List this Host's shared SSH sessions and saved targets with the configured key name for the next login. Does not connect to boards."
}

// InputSchema accepts an empty argument object.
func (*SSHListTargetsTool) InputSchema() tool.InputSchema { return tool.InputSchema{Type: "object"} }

// Call returns only destination fields, managed names and public Session handles.
func (t *SSHListTargetsTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if len(input) > 0 {
		if err := decodeInput(input, &struct{}{}); err != nil {
			return nil, err
		}
	}
	inventory, inventoryErr := t.Application.ListSSHTargets(ctx)
	if inventory == nil {
		return nil, inventoryErr
	}
	targets := make([]tool.Result, 0, len(inventory))
	for _, item := range inventory {
		user, host, port, err := item.Destination()
		if err != nil {
			inventoryErr = errors.Join(inventoryErr, err)
			continue
		}
		row := tool.Result{"user": user, "host": host, "port": port, "ssh_key": item.Key}
		if item.SessionID != "" {
			row["session_id"] = item.SessionID
			row["session_ref"] = item.Reference
		}
		targets = append(targets, row)
	}
	return tool.Result{"targets": targets}, inventoryErr
}
