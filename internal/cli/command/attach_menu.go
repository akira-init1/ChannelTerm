package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// attachmentMenuView describes the local view and actual effect of quitting.
// Only the dispatcher changes its settings; device bytes use the display gate.
type attachmentMenuView struct {
	switchTo                              func(context.Context, mcpListedSession) error
	paused                                *pausedOutput
	endpoint, ref, quitImpact, configPath string
	timestamps                            bool
}

func (d *attachInputDispatcher) setMenuView(v *attachmentMenuView) {
	d.menuView = v
	if v != nil {
		d.paused = v.paused
	}
}

func (d *attachInputDispatcher) drawMenu() error {
	if d.menuView != nil {
		label := interactive.CellText(d.menuView.endpoint + " " + d.menuView.ref)
		if err := d.writeLocal([]byte("\r\n[ChannelTerm] " + label)); err != nil {
			return err
		}
	}
	return d.writeLocal(escapePendingText)
}

// The line editor obtains all bytes from the existing attachment pump. A
// completed response owns its read batch, including any bytes after Enter/Esc.
func (d *attachInputDispatcher) localConsole() matrixConsole {
	out := menuWriter{write: d.writeLocal}
	read := func(ctx context.Context, prompt string, fresh bool) (string, error) {
		if d.pump == nil || d.pump.results == nil {
			return "", io.EOF
		}
		if fresh && d.pump.restart != nil {
			if err := d.pump.restart(d.pump); err != nil {
				return "", err
			}
		}
		minTime := time.Time{}
		if fresh {
			minTime = time.Now()
		}
		if _, err := io.WriteString(out, prompt); err != nil {
			return "", err
		}
		var batch []byte
		next := func() (byte, error) {
			for len(batch) == 0 {
				select {
				case <-ctx.Done():
					return 0, ctx.Err()
				case sig := <-d.interrupts:
					if sig == os.Interrupt {
						return 0, terminalinput.ErrPromptEscape
					}
					d.cancelAttach()
					return 0, context.Canceled
				case result, ok := <-d.pump.results:
					if !ok {
						return 0, io.EOF
					}
					if result.err != nil {
						return 0, result.err
					}
					if !result.readAt.IsZero() && result.readAt.Before(minTime) {
						continue
					}
					batch = result.data
				}
			}
			b := batch[0]
			batch = batch[1:]
			if b == 3 {
				return 0, terminalinput.ErrPromptEscape
			}
			return b, nil
		}
		line, err := terminalinput.ReadMatrixResponse(ctx, next, out)
		_, e := io.WriteString(out, "\r\n")
		return line, errors.Join(err, e)
	}
	c := matrixConsole{out: out, prompt: func(ctx context.Context, s string) (string, error) { return read(ctx, s, false) }, confirm: func(ctx context.Context, s string) (bool, error) {
		line, err := read(ctx, s, true)
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return false, nil
		}
		return strings.EqualFold(line, "y"), err
	}}
	if f, ok := d.console.(*os.File); ok {
		if size, err := terminalinput.ReadSize(f); err == nil {
			c.width = int(size.Columns)
		}
	}
	return c
}

type menuWriter struct{ write func([]byte) error }

func (w menuWriter) Write(p []byte) (int, error) {
	// Matrix pages normally run on a cooked terminal. Attachments keep the
	// console raw and need explicit CRLF even when a page prints a bare LF.
	s := strings.ReplaceAll(strings.ReplaceAll(string(p), "\r\n", "\n"), "\n", "\r\n")
	if err := w.write([]byte(s)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (d *attachInputDispatcher) afterPage(err error) bool {
	if d.ctx.Err() != nil || errors.Is(err, io.EOF) {
		d.cancelAttach()
		return false
	}
	if err != nil && !errors.Is(err, terminalinput.ErrPromptEscape) {
		if d.writeLocal([]byte("\r\n[ChannelTerm] "+interactive.CellText(err.Error())+"\r\n")) != nil {
			d.cancelAttach()
			return false
		}
	}
	if d.mode == attachInputModeAttach && d.controller.MenuOpen() {
		if d.drawMenu() != nil {
			d.cancelAttach()
			return false
		}
	}
	return true
}

func (d *attachInputDispatcher) openManagementPage(key byte) bool {
	if d.transferDone != nil || d.controlDone != nil {
		d.controlNotice("An operation is in progress. Use its cancellation or result flow.")
		return true
	}
	c := d.localConsole()
	var err error
	switch key {
	case 's':
		err = d.settingsPage(c)
	case 'c':
		err = d.controlPage(c)
	case 'i':
		if d.menuView != nil {
			fmt.Fprintf(c.out, "Endpoint: %s\nSession reference: %s\n", interactive.CellText(d.menuView.endpoint), interactive.CellText(d.menuView.ref))
		}
		if source, ok := d.terminal.(attachControlClient); ok {
			var status app.ControlStatus
			status, err = source.controlStatus(d.ctx)
			if err == nil {
				err = c.details(status)
			}
		} else {
			fmt.Fprintln(c.out, "Private connection. Shared control is unavailable.")
		}
	default:
		err = d.hostMenuPage(key, c)
	}
	return d.afterPage(err)
}

func (d *attachInputDispatcher) settingsPage(c matrixConsole) error {
	for {
		enabled := d.menuView != nil && d.menuView.timestamps
		p := interactive.Page{Title: "Terminal settings", Scope: "This attachment", Property: true, Prompt: "ChannelTerm:settings> ",
			Fields: []interactive.Field{{Key: "t", Label: "Prompt timestamps", Kind: interactive.Boolean}}, Rows: []interactive.Row{{Cells: []string{onOff(enabled)}}},
			Actions: append([]interactive.Field{{Key: "d", Label: "User defaults", Kind: interactive.ActionField}}, matrixNavigation()...)}
		refresh, err := c.interact(d.ctx, p, func(cmd interactive.Selection) (bool, error) {
			if cmd.Key == "d" {
				path := ""
				if d.menuView != nil {
					path = d.menuView.configPath
				}
				if path == "" {
					var err error
					path, err = config.DefaultPath()
					if err != nil {
						return false, err
					}
				}
				return true, showConfiguration(d.ctx, c, path)
			}
			want := cmd.Value == "true"
			if want != enabled {
				if d.togglePromptTimestamp == nil {
					return false, errors.New("timestamp control unavailable")
				}
				if err := d.togglePromptTimestamp(); err != nil {
					return false, err
				}
				if d.menuView == nil {
					d.menuView = &attachmentMenuView{}
				}
				d.menuView.timestamps = want
			}
			return true, nil
		})
		if err != nil || !refresh {
			return err
		}
	}
}

func onOff(v bool) string {
	if v {
		return "ON"
	}
	return "OFF"
}

func (d *attachInputDispatcher) controlPage(c matrixConsole) error {
	source, ok := d.terminal.(attachControlClient)
	if !ok {
		return errors.New("Shared control is unavailable on this connection.")
	}
	for {
		status, err := source.controlStatus(d.ctx)
		if err != nil {
			return err
		}
		p := interactive.Page{Title: "Human control", Scope: status.SessionID, Property: true, Prompt: "ChannelTerm:control> ",
			Fields:  []interactive.Field{{Label: "State"}, {Label: "Input allowed"}, {Label: "AI paused"}, {Label: "Operation"}},
			Rows:    []interactive.Row{{Cells: []string{status.State, onOff(status.Writable), onOff(status.AIPaused), status.OperationID}}},
			Actions: append([]interactive.Field{{Key: "t", Label: "Take control", Kind: interactive.ActionField}, {Key: "a", Label: "Allow new AI operations", Kind: interactive.ActionField}, {Key: "i", Label: "Original takeover result", Kind: interactive.ActionField}}, matrixNavigation()...)}
		chosen := false
		refresh, err := c.interact(d.ctx, p, func(cmd interactive.Selection) (bool, error) {
			kind := interactive.ActionTakeControl
			if cmd.Key == "a" {
				kind = interactive.ActionAllowAI
			} else if cmd.Key == "i" {
				kind = interactive.ActionControlResult
			}
			chosen = true
			d.beginReviewedControlRequest(kind, &status)
			return true, nil
		})
		if err != nil || !refresh || chosen {
			return err
		}
	}
}
