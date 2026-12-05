package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"golang.org/x/term"
)

// matrixConsole owns local line input only while an external management page
// is active. An attached terminal supplies its own input dispatcher.
type matrixConsole struct {
	out     io.Writer
	width   int
	prompt  func(context.Context, string) (string, error)
	confirm func(context.Context, string) (bool, error)
}

func standaloneMatrix(input io.Reader, output io.Writer, plain bool) matrixConsole {
	console := matrixConsole{out: output}
	in, inOK := input.(*os.File)
	out, outOK := output.(*os.File)
	if plain || !inOK || !outOK || !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		return console
	}
	if size, err := terminalinput.ReadSize(out); err == nil {
		console.width = int(size.Columns)
	}
	console.prompt = func(ctx context.Context, prompt string) (string, error) {
		data, err := terminalinput.ReadMatrixLine(ctx, in, output, prompt)
		return string(data), err
	}
	console.confirm = func(ctx context.Context, prompt string) (bool, error) {
		return terminalinput.Confirm(ctx, in, output, prompt)
	}
	return console
}

func runProfileList(ctx context.Context, protocol string, args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet(protocol+" list", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		fmt.Fprintf(output, "Usage: channelterm %s list [--config PATH] [--plain | --json]\n", protocol)
		flags.PrintDefaults()
	}
	jsonMode := flags.Bool("json", false, "emit a single JSON profile snapshot")
	plain := flags.Bool("plain", false, "print once without prompts")
	path := flags.String("config", "", "global settings path selecting the sibling connections directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *plain && *jsonMode {
		return errors.New("list accepts only options; select at most one output mode")
	}
	if *path == "" {
		var err error
		*path, err = config.DefaultPath()
		if err != nil {
			return err
		}
	}
	console := standaloneMatrix(input, output, *plain || *jsonMode)
	switch protocol {
	case "serial":
		return showProfileList(ctx, console, *jsonMode, *path, config.SerialStore(*path), serialProfilePage)
	case "ssh":
		return showProfileList(ctx, console, *jsonMode, *path, config.SSHStore(*path), sshProfilePage)
	default:
		return errors.New("unknown profile protocol")
	}
}

func showProfileList[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, jsonMode bool, path string, store config.ProfileStore[T], build func(config.UserDefaults, config.ProfileList[T]) interactive.Page) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		list, err := store.List()
		if err != nil {
			return err
		}
		if jsonMode {
			return json.NewEncoder(c.out).Encode(list)
		}
		defaults, err := config.ReadDefaults(path)
		if err != nil {
			return err
		}
		page := build(defaults, list)
		if _, err := io.WriteString(c.out, page.Render(c.width, c.prompt != nil)); err != nil {
			return err
		}
		if c.prompt == nil {
			return nil
		}
		for {
			line, err := c.prompt(ctx, page.Prompt)
			if errors.Is(err, io.EOF) || errors.Is(err, terminalinput.ErrPromptEscape) {
				return nil
			}
			if err != nil {
				return err
			}
			if line == "" {
				continue
			}
			cmd, err := page.Parse(line)
			if err != nil {
				fmt.Fprintf(c.out, "[ChannelTerm] ERROR: %v\n", err)
				continue
			}
			switch cmd.Key {
			case "r":
			case "q":
				return nil
			case "?":
				fmt.Fprint(c.out, page.Render(c.width, true))
				continue
			case "i":
				p, err := store.Select(list, cmd.ID, false)
				if err != nil {
					return err
				}
				data, err := json.MarshalIndent(p, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(c.out, interactive.CellText(cmd.ID))
				// JSON already escapes ASCII terminal controls. Escape other
				// control and format characters while preserving structural lines.
				for _, row := range strings.Split(string(data), "\n") {
					fmt.Fprintln(c.out, interactive.CellText(row))
				}
				continue
			default:
				changed, err := profileCommand(ctx, c, defaults, list, store, page, cmd)
				if errors.Is(err, io.EOF) {
					return nil
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil {
					fmt.Fprintf(c.out, "[ChannelTerm] ERROR: %s\n", interactive.CellText(err.Error()))
					if errors.Is(err, config.ErrRevisionConflict) {
						fmt.Fprintln(c.out, "Enter r to refresh, review the new values and submit your change again.")
					}
					continue
				}
				if !changed {
					continue
				}
				fmt.Fprintln(c.out, "Saved profile configuration for the next connection.")
			}
			break
		}
	}
}

func profilePage(protocol, title, revision string, properties []profileProperty) interactive.Page {
	page := interactive.Page{Title: title, Scope: "Saved settings", Prompt: "ChannelTerm:" + protocol + "> ", Revision: revision,
		RowActions: []interactive.Field{{Key: "e", Label: "Edit", Kind: interactive.ActionField}, {Key: "d", Label: "Delete", Kind: interactive.ActionField}, {Key: "m", Label: "Make default", Kind: interactive.ActionField}, {Key: "i", Label: "Details", Kind: interactive.ActionField}},
		Actions:    []interactive.Field{{Key: "a", Label: "Add", Kind: interactive.ActionField}, {Key: "da", Label: "Delete all", Kind: interactive.ActionField}, {Key: "r", Label: "Refresh", Kind: interactive.ActionField}, {Key: "?", Label: "Help", Kind: interactive.ActionField}, {Key: "q", Label: "Quit", Kind: interactive.ActionField}},
	}
	for _, f := range properties {
		page.Fields = append(page.Fields, f.field())
	}
	page.Fields = append(page.Fields, interactive.Field{Label: "Default"})
	return page
}

func profileDefault(id, selected string) string {
	if id == selected {
		return "Yes"
	}
	return "-"
}

func serialProfilePage(d config.UserDefaults, list config.ProfileList[config.SerialConnection]) interactive.Page {
	p := profilePage("serial", "Serial Profiles", list.Revision, serialProperties[:3])
	for _, v := range list.Connections {
		settings, _ := config.ResolveSerialSettings(d.Serial.Defaults, v.SerialSettings, config.SerialSettings{})
		p.Rows = append(p.Rows, interactive.Row{ID: v.ID, Cells: []string{v.Name, v.Port, strconv.Itoa(*settings.BaudRate), profileDefault(v.ID, list.DefaultID)}})
	}
	return p
}

func sshProfilePage(d config.UserDefaults, list config.ProfileList[config.SSHConnection]) interactive.Page {
	p := profilePage("ssh", "SSH Profiles", list.Revision, sshProperties[:4])
	for _, v := range list.Connections {
		settings, _ := config.ResolveSSHSettings(d.SSH.Defaults.SSHSettings, v.SSHSettings, config.SSHSettings{})
		p.Rows = append(p.Rows, interactive.Row{ID: v.ID, Cells: []string{v.Name, v.User, v.Host, strconv.Itoa(*settings.Port), profileDefault(v.ID, list.DefaultID)}})
	}
	return p
}
