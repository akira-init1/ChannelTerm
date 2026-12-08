package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

// Saved Channel reads and attachments resolve to one authorized registration.
// Wait aliases share the corresponding stream tool.
func channelRead(name string) bool {
	switch name {
	case "terminal_read", "terminal_read_activity", "terminal_session_events", "terminal_wait_file_transfer", "terminal_session_attach":
		return true
	default:
		return false
	}
}

func channelWrite(name string) bool {
	switch name {
	case "terminal_write", "terminal_write_leased", "terminal_acquire_lease", "terminal_renew_lease", "terminal_release_lease":
		return true
	default:
		return false
	}
}

func (t authorizedTool) InputSchema() tool.InputSchema {
	schema := t.Tool.InputSchema()
	if supportsChannelSelector(t.Name()) {
		schema.Required = slices.DeleteFunc(slices.Clone(schema.Required), func(key string) bool { return key == "session_id" })
		schema.Properties["channel"] = tool.InputProperty{Type: "string", Description: "Exact visible saved Channel nickname."}
		schema.Properties["channel_id"] = tool.InputProperty{Type: "string", Description: "Immutable saved Channel ID."}
		if channelRead(t.Name()) {
			schema.Properties["registration_generation"] = tool.InputProperty{Type: "string", Description: "Expected live registration for a saved Channel. Required when supplying a cursor."}
		}
		schema.OneOf = []tool.InputSchema{{Required: []string{"channel"}}, {Required: []string{"channel_id"}}, {Required: []string{"session_id"}}}
	}
	return schema
}

func supportsChannelSelector(name string) bool {
	return channelRead(name) || channelWrite(name) || name == "terminal_exec"
}

type terminalTarget struct {
	ctx        context.Context
	input      json.RawMessage
	reference  string
	generation string
}

// selectTerminal pins a saved target before presence accounting or dispatch.
// Only exact schema keys can reach the Session tool after translation.
func (t authorizedTool) selectTerminal(ctx context.Context, raw json.RawMessage) (terminalTarget, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return terminalTarget{}, err
	}
	var selector, value string
	for _, name := range []string{"session_id", "channel_id", "channel"} {
		if v, ok := fields[name]; ok {
			if selector != "" || json.Unmarshal(v, &value) != nil || value == "" {
				return terminalTarget{}, errors.New("select one nonempty session_id, channel_id or channel")
			}
			selector = name
		}
	}
	if selector == "" {
		return terminalTarget{}, errors.New("select one session_id, channel_id or channel")
	}
	expected, hasGeneration := fields["registration_generation"]
	delete(fields, selector)
	if channelRead(t.Name()) {
		delete(fields, "registration_generation")
	}
	properties := t.Tool.InputSchema().Properties
	for name := range fields {
		if _, ok := properties[name]; !ok {
			return terminalTarget{}, fmt.Errorf("decode tool input: unknown field %q", name)
		}
	}
	if selector == "session_id" {
		if hasGeneration {
			return terminalTarget{}, errors.New("registration_generation requires a saved Channel selector")
		}
		return terminalTarget{ctx: ctx, input: raw, reference: value}, nil
	}
	var prior string
	if hasGeneration && (json.Unmarshal(expected, &prior) != nil || prior == "") {
		return terminalTarget{}, errors.New("expected a nonempty registration_generation")
	}
	if cursor, ok := fields["cursor"]; ok {
		if string(cursor) == "null" || !hasGeneration {
			return terminalTarget{}, errors.New("a saved Channel cursor requires a position and its registration_generation")
		}
	}
	var id, nickname string
	if selector == "channel_id" {
		id = value
	} else {
		nickname = value
	}
	selected := terminalTarget{ctx: ctx}
	var err error
	if channelRead(t.Name()) {
		selected.reference, selected.generation, err = t.application.ResolveChannelRead(ctx, id, nickname, prior)
	} else if t.Name() == "terminal_exec" {
		selected.ctx, selected.reference, err = t.application.ResolveChannelCommand(ctx, id, nickname)
	} else {
		selected.ctx, selected.reference, err = t.application.ResolveChannelWriter(ctx, id, nickname)
	}
	if err != nil {
		return terminalTarget{}, err
	}
	if hasGeneration && selected.generation != prior {
		return terminalTarget{}, codedTerminalError{"stale_registration", errors.New("terminal registration changed; select the current registration again")}
	}
	fields["session_id"], err = json.Marshal(selected.reference)
	if err != nil {
		return terminalTarget{}, err
	}
	selected.input, err = json.Marshal(fields)
	return selected, err
}
