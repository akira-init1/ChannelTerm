package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

// SerialProfilesTool exposes saved settings only on authenticated loopback HTTP Hosts.
type SerialProfilesTool struct{ Application *app.Application }

// Name identifies the read-only serial profile query.
func (*SerialProfilesTool) Name() string { return "terminal_list_serial_profiles" }

// Description distinguishes saved configuration from actual port state.
func (*SerialProfilesTool) Description() string {
	return "List this Host's saved serial profile names, ports and configured baud rates. Does not open ports or report live settings."
}

// InputSchema accepts no file paths or other arguments.
func (*SerialProfilesTool) InputSchema() tool.InputSchema { return tool.InputSchema{Type: "object"} }

// Call returns a complete inventory or a diagnostic without partial matches.
func (t *SerialProfilesTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if len(input) > 0 {
		var args map[string]any
		if err := json.Unmarshal(input, &args); err != nil || args == nil || len(args) != 0 {
			return nil, errors.New("serial profile discovery expects an empty object")
		}
	}
	profiles, err := t.Application.ListHostSerialProfiles(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]tool.Result, 0, len(profiles))
	for _, p := range profiles {
		rows = append(rows, tool.Result{"name": p.Name, "port": p.Profile.Port, "baud": p.Profile.BaudRate})
	}
	return tool.Result{"profiles": rows}, nil
}
