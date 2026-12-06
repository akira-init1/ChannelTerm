package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// profileProperty connects a local editing key to a public TOML-V2 JSON field.
// Core validates the resulting typed profile in the revision-checked transaction.
type profileProperty struct {
	key, label, path, format string
}

func (f profileProperty) field() interactive.Field {
	kind := interactive.Value
	if f.format == "bool" {
		kind = interactive.Boolean
	}
	field := interactive.Field{Key: f.key, Label: f.label, Kind: kind}
	switch f.path {
	case "known_hosts":
		field.Sensitive = true
	case "name":
		field.ExampleValue = "Bench"
	case "baud":
		field.ExampleValue = "115200"
	case "port":
		if f.format == "int" {
			field.ExampleValue = "2222"
		}
	case "encoding":
		field.ExampleValue = "utf-8"
	case "directory_mode":
		field.ExampleValue = "tar"
	}
	switch strings.TrimPrefix(f.path, "display.") {
	case "parity":
		field.Choices = "none, even, odd, space, mark"
	case "stop_bits":
		field.Choices = "1, 1.5, 2"
	case "data_bits":
		field.Choices = "5, 6, 7, 8"
	case "flow_control":
		field.Choices = "none, software, hardware"
	case "encoding":
		field.Choices = terminalEncodingNames()
	case "view":
		field.Choices = "text, hex"
	case "directory_mode":
		field.Choices = "ask, tar, files"
	case "menu_refresh":
		field.Choices = "inline, append"
	}
	return field
}

var serialWireFields = []profileProperty{
	{"b", "Baud", "baud", "int"}, {"d", "Data bits", "data_bits", "int"}, {"s", "Stop bits", "stop_bits", "text"},
	{"y", "Parity", "parity", "text"}, {"f", "Flow control", "flow_control", "text"}, {"w", "Wake", "wake", "bool"},
}

var sshWireFields = []profileProperty{
	{"p", "Port", "port", "int"}, {"t", "Connect timeout", "connect_timeout", "text"}, {"k", "Keepalive", "keepalive_interval", "text"},
	{"c", "Keepalive count", "keepalive_count", "int"}, {"w", "Write timeout", "write_timeout", "text"}, {"m", "TERM", "term", "text"}, {"o", "Known hosts", "known_hosts", "text"},
}

var serialProperties = slices.Concat([]profileProperty{{"n", "Profile name", "name", "text"}, {"p", "Port", "port", "text"}}, serialWireFields, []profileProperty{
	{"e", "Encoding", "display.encoding", "text"}, {"v", "View", "display.view", "text"}, {"h", "Highlight", "display.highlight", "bool"}, {"t", "Timestamps", "display.timestamps", "bool"}, {"z", "Status bar", "display.status_bar", "bool"},
})
var sshProperties = slices.Concat([]profileProperty{{"n", "Profile name", "name", "text"}, {"u", "User", "user", "text"}, {"h", "Host", "host", "text"}}, sshWireFields, []profileProperty{
	{"l", "Highlight", "display.highlight", "bool"}, {"z", "Status bar", "display.status_bar", "bool"}, {"v", "Timestamps", "display.timestamps", "bool"},
})

func profileProperties[T config.SerialConnection | config.SSHConnection](v T) (string, []profileProperty) {
	switch any(v).(type) {
	case config.SerialConnection:
		return "serial", serialProperties
	default:
		return "ssh", sshProperties
	}
}

func editValue(f profileProperty, s string) (any, error) {
	if s == "" && f.path != "name" && f.path != "user" && f.path != "host" && !(f.path == "port" && f.format == "text") {
		return nil, nil
	}
	switch f.format {
	case "int":
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("%s requires an integer", f.label)
		}
		return n, nil
	case "bool":
		return strconv.ParseBool(s)
	default:
		return s, nil
	}
}

func changeProfileField[T config.SerialConnection | config.SSHConnection](draft *T, f profileProperty, value string) error {
	v, err := editValue(f, value)
	if err != nil {
		return err
	}
	key, sub, nested := strings.Cut(f.path, ".")
	if nested {
		v = map[string]any{sub: v}
	}
	data, err := json.Marshal(map[string]any{key: v})
	if err != nil {
		return err
	}
	return decodeConfigEdit(data, draft)
}

// profileValues obtains only the fields a form chooses to display. Optional
// settings remain absent in the draft until the operator changes them.
func profileValues(record any) (map[string]any, error) {
	data, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	err = json.Unmarshal(data, &fields)
	return fields, err
}

func propertyValue(fields map[string]any, path string) (string, bool) {
	key, sub, nested := strings.Cut(path, ".")
	value := fields[key]
	if nested {
		child, _ := value.(map[string]any)
		value = child[sub]
	}
	switch v := value.(type) {
	case nil:
		return "Inherited", false
	case bool:
		if v {
			return "ON", true
		}
		return "OFF", true
	case string:
		return v, true
	default:
		return fmt.Sprint(value), true
	}
}

func profileDraftPage[T config.SerialConnection | config.SSHConnection](draft T, d config.UserDefaults, revision string) (interactive.Page, error) {
	protocol, props := profileProperties(draft)
	page := interactive.Page{Title: "Edit " + strings.ToUpper(protocol) + " Profile", Scope: "Draft for next connection", Prompt: "ChannelTerm:" + protocol + ":edit> ", Revision: revision, Property: true,
		Actions: []interactive.Field{{Key: "a", Label: "Apply", Kind: interactive.ActionField}, {Key: "?", Label: "Help", Kind: interactive.ActionField}}}
	fields, err := profileValues(draft)
	if err != nil {
		return page, err
	}
	var defaults any
	switch protocol {
	case "serial":
		v, _ := config.ResolveSerialSettings(d.Serial.Defaults, config.SerialSettings{}, config.SerialSettings{})
		defaults = v
	case "ssh":
		v, _ := config.ResolveSSHSettings(d.SSH.Defaults.SSHSettings, config.SSHSettings{}, config.SSHSettings{})
		defaults = v
	}
	base, err := profileValues(defaults)
	if err != nil {
		return page, err
	}
	display, _ := config.ResolveDisplaySettings(d.Terminal, config.DisplaySettings{}, config.DisplaySettings{})
	base["display"], err = profileValues(display)
	if err != nil {
		return page, err
	}
	row := interactive.Row{}
	for _, f := range props {
		page.Fields = append(page.Fields, f.field())
		value, explicit := propertyValue(fields, f.path)
		if !explicit {
			fallback, hasDefault := propertyValue(base, f.path)
			if hasDefault {
				value = fallback + " (inherited)"
			}
		}
		row.Cells = append(row.Cells, value)
	}
	page.Fields = append(page.Fields, interactive.Field{Label: "Backend"})
	row.Cells = append(row.Cells, "builtin")
	if protocol == "ssh" {
		list, ok := fields["identity_files"].([]any)
		label := "Inherited key discovery"
		if d.SSH.Defaults.IdentityFiles != nil {
			label = fmt.Sprintf("%d inherited paths", len(*d.SSH.Defaults.IdentityFiles))
		}
		if ok {
			label = fmt.Sprintf("%d configured", len(list))
		}
		page.Fields = append(page.Fields, interactive.Field{Label: "Identity files"})
		row.Cells = append(row.Cells, label)
		page.Actions = append(page.Actions, interactive.Field{Key: "j", Label: "Identity files", Kind: interactive.ActionField})
	}
	page.Rows = []interactive.Row{row}
	return page, nil
}

func modifyDraft[T config.SerialConnection | config.SSHConnection](draft *T, choice interactive.Selection) error {
	_, props := profileProperties(*draft)
	for _, f := range props {
		if f.key == choice.Key {
			return changeProfileField(draft, f, choice.Value)
		}
	}
	return errors.New("unknown profile field")
}

func editIdentities(ctx context.Context, c matrixConsole, p *config.SSHConnection) error {
	var paths []string
	if p.IdentityFiles != nil {
		paths = append(paths, (*p.IdentityFiles)...)
	}
	for {
		page := interactive.Page{Title: "SSH identity paths", Scope: "Local draft", Prompt: "ChannelTerm:ssh:identities> ", Fields: []interactive.Field{{Label: "Path"}}, RowActions: []interactive.Field{{Key: "d", Label: "Remove", Kind: interactive.ActionField}}, Actions: []interactive.Field{{Key: "a", Label: "Add path", Kind: interactive.ActionField}, {Key: "s", Label: "Use this list", Kind: interactive.ActionField}, {Key: "i", Label: "Inherit", Kind: interactive.ActionField}, {Key: "?", Label: "Help", Kind: interactive.ActionField}}}
		for i, v := range paths {
			page.Rows = append(page.Rows, interactive.Row{ID: strconv.Itoa(i), Cells: []string{v}})
		}
		page.EscapeLabel = "Cancel"
		if err := page.Validate(); err != nil {
			return err
		}
		if err := c.frame(page.Render(c.renderWidth(), true)); err != nil {
			return err
		}
		line, err := c.prompt(ctx, page.Prompt)
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return nil
		}
		if err != nil {
			return err
		}
		cmd, err := page.Parse(line)
		if err != nil {
			fmt.Fprintln(c.out, err)
			continue
		}
		switch cmd.Key {
		case "?":
			if err := c.help(ctx, page); err != nil {
				return err
			}
		case "a":
			path, err := c.prompt(ctx, "Identity file path: ")
			if errors.Is(err, terminalinput.ErrPromptEscape) {
				continue
			}
			if err != nil {
				return err
			}
			if path != "" {
				paths = append(paths, path)
			}
		case "d":
			i, err := strconv.Atoi(cmd.ID)
			if err != nil {
				return err
			}
			paths = append(paths[:i], paths[i+1:]...)
		case "s":
			if paths == nil {
				paths = []string{}
			}
			p.IdentityFiles = &paths
			return nil
		case "i":
			p.IdentityFiles = nil
			return nil
		}
	}
}

// editableProfile detaches optional pointer fields and identity slices from the
// displayed snapshot. Cancelling a draft must also discard its in-memory edits.
func editableProfile[T config.SerialConnection | config.SSHConnection](list config.ProfileList[T], store config.ProfileStore[T], id string) (T, error) {
	var draft T
	selected, err := store.Select(list, id, false)
	if err != nil {
		return draft, err
	}
	data, err := json.Marshal(selected)
	if err != nil {
		return draft, err
	}
	err = json.Unmarshal(data, &draft)
	return draft, err
}

func profileForm[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, d config.UserDefaults, list config.ProfileList[T], store config.ProfileStore[T], id string) (bool, error) {
	draft, err := editableProfile(list, store, id)
	if err != nil {
		return false, err
	}
	return editProfileDraft(ctx, c, d, list, store, id, draft, nil)
}
func editProfileDraft[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, d config.UserDefaults, list config.ProfileList[T], store config.ProfileStore[T], id string, draft T, connect func(T) error) (bool, error) {
	initial, err := profileDraftPage(draft, d, list.Revision)
	if err != nil {
		return false, err
	}
	c = c.withParent()
	for {
		page, err := profileDraftPage(draft, d, list.Revision)
		if err != nil {
			return false, err
		}
		page.EscapeLabel = "Cancel"
		page.Form = true
		page.Color = c.region != nil && c.region.color
		if id != "" {
			page.Current = initial.Rows[0].Cells
		}
		if id == "" {
			page.Title = "New " + strings.TrimPrefix(page.Title, "Edit ")
			page.Prompt = strings.Replace(page.Prompt, ":edit>", ":add>", 1)
		}
		if connect != nil {
			page.Title = "Review Serial Connection"
			for i, f := range page.Fields {
				if f.Key == "z" {
					page.Fields[i].Key = "sb"
				}
			}
			page.Actions[0].Label = "Connect"
			page.Actions = append(page.Actions, interactive.Field{Key: "z", Label: "Save profile", Kind: interactive.ActionField})
		}
		if err := page.Validate(); err != nil {
			return false, err
		}
		if err := c.frame(page.Render(c.renderWidth(), true)); err != nil {
			return false, err
		}
		line, err := c.prompt(ctx, page.Prompt)
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if line == "" {
			continue
		}
		cmd, err := page.Parse(line)
		if err != nil {
			fmt.Fprintln(c.out, err)
			continue
		}
		switch {
		case cmd.Key == "?":
			if err := c.help(ctx, page); err != nil {
				return false, err
			}
			continue
		case cmd.Key == "j":
			if ssh, ok := any(&draft).(*config.SSHConnection); ok {
				if err := editIdentities(ctx, c, ssh); err != nil {
					return false, err
				}
			}
		case cmd.Kind == interactive.ActionField && (cmd.Key == "a" || cmd.Key == "z"):
			if err := store.CheckDefaultsRevision(d.Revision); err != nil {
				return false, err
			}
			if cmd.Key == "a" && connect != nil {
				return true, connect(draft)
			}
			if id == "" {
				_, err = store.Create(ctx, list.Revision, draft, false)
			} else {
				_, err = store.Update(ctx, list.Revision, id, func(v *T) error { *v = draft; return nil })
			}
			if err == nil {
				return true, nil
			}
			if errors.Is(err, config.ErrRevisionConflict) || ctx.Err() != nil {
				return false, err
			}
			fmt.Fprintf(c.out, "[ChannelTerm] Save failed: %s\n", interactive.CellText(err.Error()))
		default:
			apply := func(choice interactive.Selection) (bool, error) {
				if connect != nil && choice.Key == "sb" {
					choice.Key = "z"
				}
				// A shallow copy still shares pointer-valued settings with the visible draft.
				raw, err := json.Marshal(draft)
				if err != nil {
					return false, err
				}
				var next T
				if err = json.Unmarshal(raw, &next); err != nil {
					return false, err
				}
				if err := store.CheckDefaultsRevision(d.Revision); err != nil {
					return false, err
				}
				current, err := store.List()
				if err != nil {
					return false, err
				}
				if current.Revision != list.Revision {
					return false, config.ErrRevisionConflict
				}
				if err = modifyDraft(&next, choice); err != nil {
					return false, &fieldValueError{err}
				}
				if err = store.ValidateDraft(next); err != nil {
					return false, &fieldValueError{err}
				}
				draft = next
				return true, nil
			}
			if cmd.Assigned {
				_, err = apply(cmd)
			} else {
				_, err = c.editField(ctx, page, cmd, apply)
			}
			if err != nil {
				if errors.Is(err, io.EOF) || ctx.Err() != nil {
					return false, err
				}
				fmt.Fprintln(c.out, interactive.CellText(err.Error()))
			}
		}
	}
}

// profileCommand acts on the displayed revision even when a confirmation or edit
// prompt was open for a long time. On conflict the user must review a fresh page.
func profileCommand[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, d config.UserDefaults, list config.ProfileList[T], store config.ProfileStore[T], cmd interactive.Selection) (bool, error) {
	switch cmd.Key {
	case "a", "e":
		return profileForm(ctx, c, d, list, store, cmd.ID)
	case "d", "da":
		var targets []string
		ids := map[string]bool{}
		for _, v := range list.Connections {
			h, _, endpoint, _ := config.ProfileAliasTarget(d, v)
			if ssh, ok := any(v).(config.SSHConnection); ok {
				endpoint = sshProfileEndpoint(d, ssh)
			}
			if cmd.Key == "da" || h.ID == cmd.ID {
				ids[h.ID] = true
				targets = append(targets, fmt.Sprintf("%s (%s) — %s", interactive.CellText(h.Name), h.ID, interactive.CellText(endpoint)))
			}
		}
		if len(targets) == 0 {
			return false, errors.New("no profiles to delete")
		}
		preview := fmt.Sprintf("Delete %d saved profile(s) for this protocol:\n  %s\nChannels, grants, trust records and active Sessions are retained.", len(targets), strings.Join(targets, "\n  "))
		yes, err := c.confirmTargets(ctx, ids, preview, "Delete these profiles? [y/N] ")
		if err != nil || !yes {
			return false, err
		}
		// The endpoints in the preview can include an inherited SSH port.
		if err := store.CheckDefaultsRevision(d.Revision); err != nil {
			return false, err
		}
		if cmd.Key == "d" {
			_, err = store.Delete(ctx, list.Revision, cmd.ID)
		} else {
			_, err = store.DeleteAll(ctx, list.Revision)
		}
		return err == nil, err
	case "m":
		_, err := store.SetDefault(ctx, list.Revision, cmd.ID)
		return err == nil, err
	}
	if err := store.CheckDefaultsRevision(d.Revision); err != nil {
		return false, err
	}
	draft, err := editableProfile(list, store, cmd.ID)
	if err != nil {
		return false, err
	}
	if err := modifyDraft(&draft, cmd); err != nil {
		return false, &fieldValueError{err}
	}
	_, err = store.Update(ctx, list.Revision, cmd.ID, func(v *T) error { *v = draft; return nil })
	return err == nil, err
}
