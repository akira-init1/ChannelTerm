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
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// attachmentMenuView describes the local view and actual effect of quitting.
// Only the dispatcher changes its settings; device bytes use the display gate.
type attachmentMenuView struct {
	screen                                *terminalPresentation
	protocol, profileID                   string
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

const terminalMenuPrompt = "ChannelTerm> "

func (d *attachInputDispatcher) drawMenu() error {
	var scope string
	if d.menuView != nil {
		v := d.menuView
		if v.ref == "" {
			scope = "Endpoint: " + interactive.CellText(v.endpoint) + " | Host: Private"
		} else {
			scope = "Session: " + interactive.CellText(v.ref)
		}
		if source, ok := d.terminal.(interface{ menuAttachment() *mcpAttachSession }); ok {
			view := source.menuAttachment()
			check, stop := context.WithTimeout(d.ctx, time.Second)
			row, err := view.reviewedRegistration(check)
			stop()
			scope = "Session: " + interactive.CellText(view.reference)
			if err == nil {
				scope = "Channel: " + bindingLabel(row) + " | Endpoint: " + interactive.CellText(row.Endpoint) + " | " + scope
			}
			host := "Shared"
			if v.quitImpact != "" || view.temporaryHost {
				host = "Temporary"
			}
			scope += " | Host: " + host
			if view.endpoint != defaultMCPEndpoint {
				scope += " (" + hostAuthority(view.endpoint) + ")"
			}
		}
	}
	c := d.localConsole()
	page := terminalMenu(scope)
	if d.menuView != nil && d.menuView.ref == "" {
		for _, i := range []int{0, 2, 3, 4, 5, 6, 7} {
			page.Menu[i] += " (N/A)"
		}
	}
	d.menuPage = page
	return d.renderMenu(c)
}

func (d *attachInputDispatcher) renderMenu(c matrixConsole) error {
	body := d.menuPage.Render(c.renderWidth(), true)
	if c.region == nil {
		body = "\n" + body
	}
	if err := c.frame(body); err != nil {
		return err
	}
	return d.menuEcho([]byte(terminalMenuPrompt))
}

func terminalMenu(scope string) interactive.Page {
	return interactive.Page{Title: "Terminal Menu", Scope: scope, Summary: "Terminal display paused. Connection remains active.", Instruction: "Enter a menu number, e.g. 4 for Agents.", EscapeLabel: "Return to terminal",
		Menu:    []string{"Connections", "Current Channel", "Files", "Agents", "Permissions", "Collaboration", "AI Valve", "Control", "Settings", "Information"},
		Actions: []interactive.Field{{Key: "q", Label: "Quit", Kind: interactive.ActionField}, {Key: "?", Label: "Help", Kind: interactive.ActionField}, {Key: "]", Label: "Send Ctrl+]", Kind: interactive.ActionField}}}
}

// The line editor obtains all bytes from the existing attachment pump. A
// completed response owns its read batch, including any bytes after Enter/Esc.
func (d *attachInputDispatcher) localConsole() matrixConsole {
	var out io.Writer = menuWriter{write: d.writeLocal}
	file, _ := d.console.(*os.File)
	if d.region == nil && file != nil && d.menuView != nil && d.menuView.screen != nil && d.transferDone == nil {
		d.region = newMatrixRegion(file, out, d.menuView.configPath, d.menuView.screen)
	}
	echo := out
	if d.region != nil {
		out = d.region
		echo = matrixEcho{d.region}
	}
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
		editor := echo
		if _, err := io.WriteString(editor, prompt); err != nil {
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
		line, err := terminalinput.ReadMatrixResponse(ctx, next, editor)
		_, e := io.WriteString(editor, "\r\n")
		return line, errors.Join(err, e)
	}
	c := matrixConsole{region: d.region, nested: true, out: out, prompt: func(ctx context.Context, s string) (string, error) { return read(ctx, s, false) }, freshLine: func(ctx context.Context, s string) (string, error) { return read(ctx, s, true) }, confirm: func(ctx context.Context, s string) (bool, error) {
		line, err := read(ctx, s, true)
		if errors.Is(err, terminalinput.ErrPromptEscape) {
			return false, nil
		}
		return strings.EqualFold(line, "y"), err
	}}
	c.outputTerminal, _ = d.console.(*os.File)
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
	case 2:
		err = d.currentChannelPage(c)
	case 9:
		err = d.settingsPage(c)
	case 8:
		err = d.controlPage(c)
	case 10:
		err = d.informationPage(c)
	default:
		err = d.hostMenuPage(map[byte]byte{1: 'l', 4: 'u', 5: 'p', 6: 'g', 7: 'v'}[key], c)
	}
	return d.afterPage(err)
}

func (d *attachInputDispatcher) settingsPage(c matrixConsole) error {
	for {
		enabled := d.menuView != nil && d.menuView.timestamps
		p := interactive.Page{Title: "Terminal Settings", Scope: "Scope: Current attachment", Property: true, Prompt: "ChannelTerm:settings> ",
			Fields: []interactive.Field{{Key: "t", Label: "Prompt timestamps", Kind: interactive.Boolean}}, Rows: []interactive.Row{{Cells: []string{onOff(enabled)}}},
			Actions: append([]interactive.Field{{Key: "d", Label: "User defaults", Kind: interactive.ActionField}}, matrixNavigation()...)}
		var screen *terminalPresentation
		if d.menuView != nil {
			screen = d.menuView.screen
			if d.menuView.profileID != "" {
				p.Actions = append([]interactive.Field{{Key: "n", Label: "Connection profile (next connection)", Kind: interactive.ActionField}}, p.Actions...)
			}
		}
		if screen != nil {
			screen.mu.Lock()
			enabled = screen.timestamps.Enabled()
			p.Rows[0].Cells[0] = onOff(enabled)
			status := "Unavailable"
			barKind := interactive.ReadOnly
			if screen.bar != nil {
				screen.bar.mu.Lock()
				if screen.bar.disabled == "" {
					status, barKind = onOff(screen.bar.active), interactive.Boolean
				} else {
					status += " (" + screen.bar.disabled + ")"
				}
				screen.bar.mu.Unlock()
			}
			highlightKind, high := interactive.ReadOnly, "Unavailable"
			if screen.renderer != nil {
				highlightKind, high = interactive.Boolean, onOff(screen.highlight)
			}
			view := "text"
			if screen.codec.hex {
				view = "hex"
			}
			p.Fields = append(p.Fields, interactive.Field{Key: "h", Label: "Highlight", Kind: highlightKind}, interactive.Field{Key: "s", Label: "Status bar", Kind: barKind}, interactive.Field{Key: "e", Label: "Encoding", Choices: terminalEncodingNames(), Kind: interactive.Value, ExampleValue: "gbk"}, interactive.Field{Key: "v", Label: "View (text/hex)", Choices: "text, hex", Kind: interactive.Value})
			p.Rows[0].Cells = append(p.Rows[0].Cells, high, status, screen.codec.name, view)
			screen.mu.Unlock()
		}
		refresh, err := c.interact(d.ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
			switch cmd.Key {
			case "n", "d":
				path, err := d.configurationPath()
				if err != nil {
					return false, err
				}
				if cmd.Key == "d" {
					return true, showConfiguration(d.ctx, c, path)
				}
				err = d.menuView.editProfile(d.ctx, c, path)
				return true, err
			case "h", "s", "v", "e":
				if d.pendingWrites != nil && d.pendingWrites() {
					return false, errors.New("wait for pending input before changing display settings")
				}
				return true, screen.setReviewedDisplay(cmd.Key, cmd.Value, cmd.ReviewedState)
			}
			want := cmd.Value == "true"
			if screen != nil {
				return true, screen.setReviewedDisplay("t", cmd.Value, cmd.ReviewedState)
			}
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

// editProfile uses only the stable profile ID selected when opening this
// view. Host labels, endpoint matches and Session IDs are not profile IDs.
func (v *attachmentMenuView) editProfile(ctx context.Context, c matrixConsole, path string) error {
	d, err := config.ReadDefaults(path)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Saved changes apply to the next connection.")
	switch v.protocol {
	case "serial":
		return editSelectedProfile(ctx, c, d, config.SerialStore(path), v.profileID)
	case "ssh":
		return editSelectedProfile(ctx, c, d, config.SSHStore(path), v.profileID)
	}
	return errors.New("no connection profile selected")
}

func editSelectedProfile[T config.SerialConnection | config.SSHConnection](ctx context.Context, c matrixConsole, d config.UserDefaults, store config.ProfileStore[T], id string) error {
	list, err := store.List()
	if err != nil {
		return err
	}
	_, err = profileForm(ctx, c, d, list, store, id)
	return err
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
		refresh, err := c.interact(d.ctx, p, func(c matrixConsole, cmd interactive.Selection) (bool, error) {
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

func (d *attachInputDispatcher) menuEcho(data []byte) error {
	if d.region != nil {
		_, err := (matrixEcho{d.region}).Write(data)
		return err
	}
	return d.writeLocal(data)
}
