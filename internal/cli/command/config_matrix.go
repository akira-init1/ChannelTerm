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
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		d, err := config.ReadDefaults(absolute)
		if err != nil {
			return false, err
		}
		page := interactive.Page{Title: "Configuration", Scope: "Scope: Current user", Prompt: "ChannelTerm:config> ", Revision: d.Revision, Menu: []string{"Serial defaults", "SSH defaults", "Terminal defaults", "File preferences", "CLI preferences", "Storage information"}, Instruction: "Enter a menu number.", Actions: matrixNavigation()}
		refresh, err := c.interact(ctx, page, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			child := c
			child.nested = true
			if cmd.Key == "6" {
				return true, showConfigStorage(ctx, child, absolute)
			}
			return true, editDefaultsPage(ctx, child, absolute, map[string]string{"1": "s", "2": "h", "3": "t", "4": "f", "5": "c"}[cmd.Key])
		})
		return refresh, err
	})
}

func showConfigStorage(ctx context.Context, c matrixConsole, path string) error {
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		d, err := config.ReadDefaults(path)
		if err != nil {
			return false, err
		}
		serial, err := config.SerialStore(path).List()
		if err != nil {
			return false, err
		}
		ssh, err := config.SSHStore(path).List()
		if err != nil {
			return false, err
		}
		directory := filepath.Join(filepath.Dir(path), "connections")
		page := interactive.Page{Title: "Storage Information", Scope: "Scope: Current user", Prompt: "ChannelTerm:config:storage> ", Fields: []interactive.Field{{Label: "File"}, {Label: "Schema"}, {Label: "Revision"}}, Actions: matrixNavigation(), Rows: []interactive.Row{
			{Cells: []string{path, fmt.Sprint(d.SchemaVersion), d.Revision}},
			{Cells: []string{filepath.Join(directory, "serial.toml"), fmt.Sprint(serial.SchemaVersion), serial.Revision}},
			{Cells: []string{filepath.Join(directory, "ssh.toml"), fmt.Sprint(ssh.SchemaVersion), ssh.Revision}},
		}}
		refresh, err := c.interact(ctx, page, nil)
		return refresh, err
	})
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
		return defaultsSection{"CLI preferences", []profileProperty{{"m", "Menu refresh (inline/append)", "menu_refresh", "text"}}, &d.CLI, map[string]any{"menu_refresh": "inline"}}
	}
}

func editDefaultsPage(ctx context.Context, c matrixConsole, path, key string) error {
	return c.browse(ctx, func(c matrixConsole) (bool, error) {
		d, err := config.ReadDefaults(path)
		if err != nil {
			return false, err
		}
		group := defaultSection(&d, key)
		page := interactive.Page{Title: group.title, Scope: "Saved user configuration", Prompt: "ChannelTerm:config:" + map[string]string{"s": "serial", "h": "ssh", "t": "terminal", "f": "file", "c": "cli"}[key] + "> ", Property: true, Revision: d.Revision, Actions: matrixNavigation()}
		saved, err := profileValues(group.saved)
		if err != nil {
			return false, err
		}
		effective, err := profileValues(group.effective)
		if err != nil {
			return false, err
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
		refresh, err := c.interact(ctx, page, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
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
				for _, f := range group.props {
					if f.key != cmd.Key {
						continue
					}
					value := cmd.Value
					if f.format == "bool" {
						// An inherited value may still need an explicit override.
						if previous, explicit := propertyValue(saved, f.path); explicit && previous == onOff(value == "true") {
							return true, nil
						}
					}
					v, err := editValue(f, value)
					if err != nil {
						return false, &fieldValueError{err}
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
		return refresh, err
	})
}
