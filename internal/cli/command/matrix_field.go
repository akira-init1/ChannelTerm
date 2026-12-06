package command

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// editField works against the displayed object. Only explicit assignments are
// passed to the existing mutation path, including its authorization checks.
func (c matrixConsole) editField(ctx context.Context, page interactive.Page, cmd interactive.Selection, apply func(interactive.Selection) (bool, error)) (bool, error) {
	column := slices.IndexFunc(page.Fields, func(f interactive.Field) bool { return f.Key == cmd.Key })
	rowIndex := slices.IndexFunc(page.Rows, func(r interactive.Row) bool { return r.ID == cmd.ID })
	if column < 0 || rowIndex < 0 {
		return false, errors.New("field unavailable; refresh and review")
	}
	row := page.Rows[rowIndex]
	if column >= len(row.Cells) || slices.Contains(row.Unavailable, cmd.Key) {
		return false, errors.New("field unavailable for this object; refresh and review")
	}
	f := page.Fields[column]
	current := row.Cells[column]
	var header strings.Builder
	label := f.Label
	if !page.Property {
		name := row.Label
		if name == "" {
			name = row.Cells[0]
		}
		if name == "" {
			name = row.ID
		}
		label = interactive.CellText(name) + " / " + label
	}
	fmt.Fprintf(&header, "Editing: %s\n\n", label)
	draw := func() error {
		return c.frame(page.RenderInline(c.renderWidth(), interactive.InlineReview{Rows: map[string]bool{row.ID: true}, Field: f.Key, Body: strings.TrimRight(header.String(), "\n")}))
	}
	cmd.Assigned = true
	if f.Kind == interactive.Boolean {
		state, known := interactive.BooleanState(current)
		if !known {
			return false, errors.New("current state is unknown or unavailable; refresh and review")
		}
		want := !state
		cmd.ReviewedState = &state
		fmt.Fprintf(&header, "Current state: %s\nNew state:     %s\n\n", onOff(state), onOff(want))
		if err := draw(); err != nil {
			return false, err
		}
		action := "Disable"
		if want {
			action = "Enable"
		}
		yes, err := c.askFresh(ctx, action+" "+f.Label+"? [y/N]: ")
		if err != nil || !yes {
			return false, err
		}
		cmd.Value = fmt.Sprint(want)
		return apply(cmd)
	}
	valueLabel := "value"
	if page.Prompt == "ChannelTerm:serial> " && cmd.Key == "b" {
		valueLabel = "baud"
	}
	fmt.Fprintf(&header, "Current %s: %s\n", valueLabel, interactive.CellText(current))
	if f.Choices != "" {
		fmt.Fprintf(&header, "Allowed values: %s\n", f.Choices)
	}
	header.WriteString("\nEnter: Apply    Esc: Cancel\n\n")
	for {
		if err := draw(); err != nil {
			return false, err
		}
		value, err := c.prompt(ctx, "New "+valueLabel+": ")
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return false, nil
		}
		if err != nil || value == "" {
			return false, err
		}
		cmd.Value = value
		refresh, err := apply(cmd)
		var invalid *config.InvalidEditError
		var bad *fieldValueError
		if errors.As(err, &invalid) || errors.As(err, &bad) {
			fmt.Fprintf(c.out, "[ChannelTerm] ERROR: %s\n", interactive.CellText(err.Error()))
			continue
		}
		return refresh, err
	}
}

// fieldValueError identifies an input rejected before any side effect. IO,
// partial commits and stale reviews must never trigger an automatic retry.
type fieldValueError struct{ error }

// matrixReview belongs to one dispatch. Nested menus get their own snapshot
// and cancellation state without changing their parent's selected objects.
type matrixReview struct {
	page             interactive.Page
	selection        interactive.Selection
	ctx              context.Context
	shown, cancelled bool
}

func (c matrixConsole) askFresh(ctx context.Context, question string) (bool, error) {
	if c.freshLine == nil {
		if c.confirm != nil {
			return c.confirm(ctx, question)
		}
		return false, errors.New("fresh confirmation unavailable")
	}
	for {
		answer, err := c.freshLine(ctx, question)
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "", "n":
			return false, nil
		case "y":
			return true, nil
		default:
			fmt.Fprintln(c.out, "Enter y to apply or n to cancel.")
		}
	}
}

func (c matrixConsole) confirmAction(ctx context.Context, question string) (bool, error) {
	return c.confirmTargets(ctx, nil, "", question)
}

// confirmTargets takes the exact IDs used by the business preview, including
// for bulk actions on pages which also contain ineligible discovered rows.
func (c matrixConsole) confirmTargets(ctx context.Context, ids map[string]bool, body, question string) (bool, error) {
	if c.review != nil {
		r := c.review
		s := r.selection
		if ids == nil {
			ids = map[string]bool{s.ID: true}
		}
		field := ""
		if s.Kind == interactive.Boolean || s.Kind == interactive.Value {
			field = s.Key
		}
		if err := c.frame(r.page.RenderInline(c.renderWidth(), interactive.InlineReview{Rows: ids, Field: field, Body: body})); err != nil {
			return false, err
		}
	} else if body != "" {
		if _, err := fmt.Fprintln(c.out, body); err != nil {
			return false, err
		}
	}
	yes, err := c.askFresh(ctx, question)
	if c.review != nil {
		c.review.cancelled = !yes
	}
	return yes, err
}
