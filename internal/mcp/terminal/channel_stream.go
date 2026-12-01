package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

// Output, activity and lifecycle streams each use a cursor scoped to one
// registration. The MCP wait aliases share these same registry tools.
func channelStream(name string) bool {
	switch name {
	case "terminal_read", "terminal_read_activity", "terminal_session_events":
		return true
	default:
		return false
	}
}

func (t authorizedTool) InputSchema() tool.InputSchema {
	schema := t.Tool.InputSchema()
	if channelStream(t.Name()) {
		schema.Required = nil
		schema.Properties["channel"] = tool.InputProperty{Type: "string", Description: "Exact visible saved Channel nickname. Requires terminal read permission."}
		schema.Properties["channel_id"] = tool.InputProperty{Type: "string", Description: "Immutable saved Channel ID. Requires terminal read permission."}
		schema.Properties["registration_generation"] = tool.InputProperty{Type: "string", Description: "Generation from the saved Channel snapshot. Required with a Channel cursor."}
		schema.OneOf = []tool.InputSchema{{Required: []string{"channel"}}, {Required: []string{"channel_id"}}, {Required: []string{"session_id"}}}
	}
	return schema
}

// selectStream translates the public selector once. The same never-reused
// reference reaches presence accounting, admission, and the stream reader.
// For a Channel request, pass through only fields from the stream's actual
// schema so a case-insensitive JSON field cannot shadow the chosen Session.
func (t authorizedTool) selectStream(ctx context.Context, raw json.RawMessage) (input json.RawMessage, target, generation string, err error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, "", "", err
	}
	var selector, value string
	for _, name := range []string{"session_id", "channel_id", "channel"} {
		if v, ok := fields[name]; ok {
			if selector != "" || json.Unmarshal(v, &value) != nil || value == "" {
				return nil, "", "", errors.New("select one nonempty session_id, channel_id or channel")
			}
			selector = name
		}
	}
	if selector == "" {
		return nil, "", "", errors.New("select one session_id, channel_id or channel")
	}
	expected, hasGeneration := fields["registration_generation"]
	delete(fields, selector)
	delete(fields, "registration_generation")
	properties := t.Tool.InputSchema().Properties
	for name := range fields {
		if _, ok := properties[name]; !ok {
			return nil, "", "", fmt.Errorf("unknown terminal stream field %q", name)
		}
	}
	if selector == "session_id" {
		if hasGeneration {
			return nil, "", "", errors.New("registration_generation requires a saved Channel selector")
		}
		return raw, value, "", nil
	}
	var prior string
	if hasGeneration && (json.Unmarshal(expected, &prior) != nil || prior == "") {
		return nil, "", "", errors.New("expected a nonempty registration_generation")
	}
	if cursor, ok := fields["cursor"]; ok {
		if string(cursor) == "null" || !hasGeneration {
			return nil, "", "", errors.New("a saved Channel cursor requires a position and its registration_generation")
		}
	}
	var id, nickname string
	if selector == "channel_id" {
		id = value
	} else {
		nickname = value
	}
	ref, gen, err := t.application.ResolveChannelRead(ctx, id, nickname)
	if err != nil {
		return nil, "", "", err
	}
	if hasGeneration && gen != prior {
		return nil, "", "", codedTerminalError{"stale_registration", errors.New("terminal registration changed; take a new snapshot before waiting")}
	}
	fields["session_id"], err = json.Marshal(ref)
	if err != nil {
		return nil, "", "", err
	}
	input, err = json.Marshal(fields)
	return input, ref, gen, err
}
