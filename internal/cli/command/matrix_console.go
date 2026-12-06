package command

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
)

// renderWidth measures the output for each frame, including after a terminal resize.
func (c matrixConsole) renderWidth() int {
	if c.outputTerminal != nil {
		if size, err := terminalinput.ReadSize(c.outputTerminal); err == nil {
			return int(size.Columns)
		}
	}
	return 0
}

func (c matrixConsole) details(value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if _, err := fmt.Fprintln(c.out, interactive.CellText(line)); err != nil {
			return err
		}
	}
	return nil
}

// interact keeps row numbers bound to one displayed snapshot until a refresh.
// The handler returns true after an operation that needs a new snapshot.
func (c matrixConsole) interact(ctx context.Context, page interactive.Page, handle func(interactive.Selection) (bool, error)) (bool, error) {
	if c.nested {
		page.Actions = slices.DeleteFunc(slices.Clone(page.Actions), func(f interactive.Field) bool { return f.Key == "q" })
		if page.EscapeLabel == "" {
			page.EscapeLabel = "Back"
		}
	}
	render := func() error {
		return c.frame(page.Render(c.renderWidth(), c.prompt != nil))
	}
	if err := render(); err != nil {
		return false, err
	}
	if c.prompt == nil {
		return false, nil
	}
	for {
		line, err := c.prompt(ctx, page.Prompt)
		if errors.Is(err, io.EOF) || errors.Is(err, terminalinput.ErrPromptEscape) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if line == "" {
			continue
		}
		cmd, err := page.Parse(line)
		guided := err == nil && !cmd.Assigned && (cmd.Kind == interactive.Boolean || cmd.Kind == interactive.Value)
		if err == nil {
			if cmd.Kind == interactive.ActionField && (page.Property || cmd.ID == "") {
				switch cmd.Key {
				case "r":
					return true, nil
				case "q":
					return false, nil
				case "?":
					if err := c.help(ctx, page); err != nil {
						return false, err
					}
					if err := render(); err != nil {
						return false, err
					}
					continue
				}
			}
			var refresh bool
			if guided {
				refresh, err = c.editField(ctx, page, cmd, handle)
				if err == nil && !refresh {
					if err = render(); err == nil {
						continue
					}
				}
			} else {
				refresh, err = handle(cmd)
			}
			if err == nil && refresh {
				return true, nil
			}
		}
		if ctx.Err() != nil {
			return false, errors.Join(err, ctx.Err())
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil && !errors.Is(err, terminalinput.ErrPromptEscape) {
			if _, writeErr := fmt.Fprintf(c.out, "[ChannelTerm] ERROR: %s\n", interactive.CellText(err.Error())); writeErr != nil {
				return false, writeErr
			}
		}
		if guided {
			if err := render(); err != nil {
				return false, err
			}
		}
	}
}

func matrixNavigation() []interactive.Field {
	return []interactive.Field{{Key: "r", Label: "Refresh", Kind: interactive.ActionField}, {Key: "?", Label: "Help", Kind: interactive.ActionField}, {Key: "q", Label: "Quit", Kind: interactive.ActionField}}
}

func (c matrixConsole) help(ctx context.Context, page interactive.Page) error {
	return c.helpBody(ctx, page.Help())
}
func (c matrixConsole) helpBody(ctx context.Context, body string) error {
	if err := c.frame(body); err != nil {
		return err
	}
	for {
		_, err := c.prompt(ctx, "ChannelTerm:help> ")
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
