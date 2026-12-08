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
			// Leave the delayed-wrap column free, as the region writer does.
			return max(1, int(size.Columns)-1)
		}
	}
	return 0
}

func (c matrixConsole) details(value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		lines[i] = interactive.CellText(line)
	}
	if c.review != nil && c.review.selection.Key == "i" && (c.review.selection.ID != "" || c.review.page.Property) {
		body := "[ChannelTerm] " + interactive.CellText(c.review.page.Title) + " Details\n\n" + strings.Join(lines, "\n") + "\n\nEsc: Back\n\n"
		return c.withParent().readOnlyPage(c.review.ctx, body, "ChannelTerm:details> ")
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(c.out, line); err != nil {
			return err
		}
	}
	return nil
}

// interact keeps row numbers bound to one displayed snapshot until a refresh.
// The handler returns true after an operation that needs a new snapshot.
func (c matrixConsole) interact(ctx context.Context, page interactive.Page, handle func(matrixConsole, interactive.Selection) (bool, error)) (bool, error) {
	page.Color = c.region != nil && c.region.color
	if err := page.Validate(); err != nil {
		return false, err
	}
	if c.nested {
		page.Actions = slices.DeleteFunc(slices.Clone(page.Actions), func(f interactive.Field) bool { return f.Key == "q" })
		if page.EscapeLabel == "" {
			page.EscapeLabel = "Back"
		}
	}
	render := func() error {
		return c.frame(page.Render(c.renderWidth(), c.prompt != nil))
	}
	if c.reload != nil {
		c.reload.page = nil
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
		actionConsole := c
		actionConsole.reload = nil
		actionConsole.review = &matrixReview{page: page, selection: cmd, ctx: ctx}
		apply := func(s interactive.Selection) (bool, error) { return handle(actionConsole, s) }
		guided := err == nil && !cmd.Assigned && (cmd.Kind == interactive.Boolean || cmd.Kind == interactive.Value)
		if err == nil {
			if cmd.Kind == interactive.ActionField && (page.Property || cmd.ID == "") {
				switch cmd.Key {
				case "r":
					if c.reload != nil {
						*c.reload = matrixReload{page: &page}
					}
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
				refresh, err = actionConsole.editField(ctx, page, cmd, apply)
			} else {
				refresh, err = apply(cmd)
			}
			if err == nil && refresh && !actionConsole.review.cancelled {
				if c.reload != nil {
					*c.reload = matrixReload{page: &page, completed: !cmd.Bulk}
				}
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
		if guided || actionConsole.review.shown {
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
	return c.readOnlyPage(ctx, body, "ChannelTerm:help> ")
}

func (c matrixConsole) readOnlyPage(ctx context.Context, body, prompt string) error {
	if err := c.frame(body); err != nil {
		return err
	}
	for {
		_, err := c.prompt(ctx, prompt)
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// matrixReload retains the exact last good display between a successful action
// and its next read. Child dispatches never inherit their caller's reload state.
type matrixReload struct {
	page      *interactive.Page
	completed bool
}

func (c matrixConsole) browse(ctx context.Context, run func(matrixConsole) (bool, error)) error {
	var last matrixReload
	c.reload = &last
	for {
		again, err := run(c)
		if err == nil && again {
			continue
		}
		if err == nil || last.page == nil || c.prompt == nil || ctx.Err() != nil {
			return err
		}
		body := "Refresh failed: " + interactive.CellText(err.Error()) + "\nList may be stale."
		if last.completed {
			body = "Previous action completed. " + body
		}
		body += "\n\nr: Retry refresh    Esc: Back"
		if err := c.frame(last.page.RenderInline(c.renderWidth(), interactive.InlineReview{Body: body})); err != nil {
			return err
		}
		for {
			answer, err := c.prompt(ctx, last.page.Prompt)
			if errors.Is(err, terminalinput.ErrPromptEscape) || errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if strings.EqualFold(answer, "r") {
				break
			}
			if !c.nested && strings.EqualFold(answer, "q") {
				return nil
			}
		}
	}
}
