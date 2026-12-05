package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

var terminalDefaultFields = []profileProperty{
	{"e", "Encoding", "encoding", "text"}, {"v", "View", "view", "text"}, {"h", "Highlight", "highlight", "bool"},
	{"t", "Timestamps", "timestamps", "bool"}, {"s", "Status bar", "status_bar", "bool"},
}

func showConfiguration(ctx context.Context, c matrixConsole, path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for {
		d, err := config.ReadDefaults(absolute)
		if err != nil {
			return err
		}
		page := interactive.Page{Title: "Configuration", Scope: "Current user", Property: true, Prompt: "ChannelTerm:config> ", Revision: d.Revision,
			Fields: []interactive.Field{{Label: "Settings"}, {Label: "Profiles"}}, Rows: []interactive.Row{{Cells: []string{absolute, filepath.Join(filepath.Dir(absolute), "connections")}}},
			Actions: append([]interactive.Field{{Key: "s", Label: "Serial defaults", Kind: interactive.ActionField}, {Key: "h", Label: "SSH defaults", Kind: interactive.ActionField}, {Key: "t", Label: "Terminal defaults", Kind: interactive.ActionField}, {Key: "f", Label: "File preferences", Kind: interactive.ActionField}, {Key: "c", Label: "CLI preferences", Kind: interactive.ActionField}, {Key: "i", Label: "Storage information", Kind: interactive.ActionField}}, matrixNavigation()...)}
		refresh, err := c.interact(ctx, page, func(cmd interactive.Selection) (bool, error) {
			if cmd.Key == "i" {
				fmt.Fprintf(c.out, "Settings revision: %s\nProfiles: connections/serial.toml and connections/ssh.toml\nCredentials, authorization and runtime state have separate storage.\n", d.Revision)
				return false, nil
			}
			return true, editDefaultsPage(ctx, c, absolute, cmd.Key)
		})
		if err != nil || !refresh {
			return err
		}
	}
}

type defaultsSection struct {
	title            string
	props            []profileProperty
	saved, effective any
}

func defaultSection(d *config.UserDefaults, key string) defaultsSection {
	switch key {
	case "s":
		e, _ := config.ResolveSerialSettings(d.Serial.Defaults, config.SerialSettings{}, config.SerialSettings{})
		return defaultsSection{"Serial defaults", serialWireFields, &d.Serial.Defaults, e}
	case "h":
		e, _ := config.ResolveSSHSettings(d.SSH.Defaults.SSHSettings, config.SSHSettings{}, config.SSHSettings{})
		return defaultsSection{"SSH defaults", sshWireFields, &d.SSH.Defaults.SSHSettings, e}
	case "t":
		e, _ := config.ResolveDisplaySettings(d.Terminal, config.DisplaySettings{}, config.DisplaySettings{})
		return defaultsSection{"Terminal defaults", terminalDefaultFields, &d.Terminal, e}
	case "f":
		p := config.TransferPreferences{}
		if d.FileTransfer.DirectoryMode != nil {
			p.DirectoryMode = *d.FileTransfer.DirectoryMode
		}
		mode, _ := p.Mode()
		return defaultsSection{"File preferences", []profileProperty{{"m", "Directory mode", "directory_mode", "text"}}, &d.FileTransfer, map[string]any{"directory_mode": mode}}
	default:
		return defaultsSection{title: "CLI preferences", saved: &d.CLI}
	}
}

func editDefaultsPage(ctx context.Context, c matrixConsole, path, key string) error {
	for {
		d, err := config.ReadDefaults(path)
		if err != nil {
			return err
		}
		group := defaultSection(&d, key)
		page := interactive.Page{Title: group.title, Scope: "Saved user configuration", Prompt: "ChannelTerm:config:" + key + "> ", Property: true, Revision: d.Revision, Actions: matrixNavigation()}
		saved, err := profileValues(group.saved)
		if err != nil {
			return err
		}
		effective, err := profileValues(group.effective)
		if err != nil {
			return err
		}
		row := interactive.Row{}
		for _, f := range group.props {
			v, explicit := propertyValue(saved, f.path)
			if !explicit {
				if base, ok := propertyValue(effective, f.path); ok {
					v = base + " (built-in)"
				}
			}
			page.Fields = append(page.Fields, f.field())
			row.Cells = append(row.Cells, v)
		}
		switch key {
		case "c":
			page.Fields = append(page.Fields, interactive.Field{Label: "Menu refresh"})
			row.Cells = append(row.Cells, "append")
		case "h":
			page.Fields = append(page.Fields, interactive.Field{Label: "Backend"}, interactive.Field{Label: "Identity files"})
			paths := "Default key discovery"
			if d.SSH.Defaults.IdentityFiles != nil {
				paths = fmt.Sprintf("%d configured", len(*d.SSH.Defaults.IdentityFiles))
			}
			row.Cells = append(row.Cells, "builtin", paths)
			page.Actions = append(page.Actions, interactive.Field{Key: "j", Label: "Edit identity paths", Kind: interactive.ActionField})
		}
		page.Rows = []interactive.Row{row}
		refresh, err := c.interact(ctx, page, func(cmd interactive.Selection) (bool, error) {
			var edit func(*config.UserDefaults) error
			if cmd.Key == "j" {
				draft := config.SSHConnection{SSHSettings: d.SSH.Defaults.SSHSettings}
				if err := editIdentities(ctx, c, &draft); err != nil {
					return false, err
				}
				if reflect.DeepEqual(draft.IdentityFiles, d.SSH.Defaults.IdentityFiles) {
					return false, nil
				}
				edit = func(target *config.UserDefaults) error {
					target.SSH.Defaults.IdentityFiles = draft.IdentityFiles
					return nil
				}
			} else {
				for i, f := range group.props {
					if f.key != cmd.Key {
						continue
					}
					value := cmd.Value
					if !cmd.Assigned {
						value, err = c.prompt(ctx, fmt.Sprintf("%s: %s\nNew value (empty cancels): ", f.label, interactive.CellText(row.Cells[i])))
						if err != nil || value == "" {
							return false, err
						}
					}
					v, err := editValue(f, value)
					if err != nil {
						return false, err
					}
					data, err := json.Marshal(map[string]any{f.path: v})
					if err != nil {
						return false, err
					}
					edit = func(target *config.UserDefaults) error {
						return decodeConfigEdit(data, defaultSection(target, key).saved)
					}
					break
				}
			}
			if edit == nil {
				return false, errors.New("unknown configuration field")
			}
			_, err := config.UpdateDefaults(ctx, path, page.Revision, edit)
			if errors.Is(err, config.ErrRevisionConflict) {
				return false, fmt.Errorf("%w. Enter r to refresh and review before editing again", err)
			}
			if err == nil {
				fmt.Fprintln(c.out, "Saved user configuration for subsequent requests.")
			}
			return err == nil, err
		})
		if err != nil || !refresh {
			return err
		}
	}
}
