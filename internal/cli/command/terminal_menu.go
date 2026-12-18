package command

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/muesli/termenv"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
)

// terminalMenu lives on the existing input dispatcher. The display owns
// screen restoration, including when output ends before the next keystroke.
type terminalMenu struct {
	display                      *connectionDisplay
	reviewShown                  atomic.Bool
	closeRequested               atomic.Bool
	reviewReady                  time.Time
	skipLineFeed                 bool
	info                         connectionInfo
	input                        interactive.MenuInput
	active, success              bool
	review                       profileReview
	notice, device, profileError string
	timestamps                   bool
	outputMu                     *sync.Mutex
	prompts                      *promptTimestampRenderer
	codec                        terminalCodec
}

func newTerminalMenu(out io.Writer, mu *sync.Mutex, timestamps *promptTimestampRenderer) *terminalMenu {
	display, ok := out.(*connectionDisplay)
	if !ok {
		return nil
	}
	info := display.info
	item := findEncoding(info.encoding)
	if item == nil {
		item = &terminalEncodings[0]
	}
	info.encoding = item.name
	return &terminalMenu{display: display, info: info, outputMu: mu, prompts: timestamps, codec: newTerminalCodec(item)}
}

// Called under the presentation lock, after transfer filtering. Local notices,
// paths, command input and raw Session data never pass through the decoder.
func (m *terminalMenu) writeTerminal(prompts *promptTimestampRenderer, data []byte, eof bool) error {
	if m != nil {
		decoded, err := m.codec.decode(data, eof)
		if err != nil {
			return err
		}
		data = decoded
	}
	if len(data) > 0 {
		if err := prompts.Write(data); err != nil {
			return err
		}
	}
	if eof {
		return prompts.Flush()
	}
	return nil
}

func (m *terminalMenu) setEncoding(item *terminalEncoding) error {
	m.outputMu.Lock()
	defer m.outputMu.Unlock()
	if item == m.codec.item {
		return nil
	}
	if err := m.writeTerminal(m.prompts, nil, true); err != nil {
		return err
	}
	m.codec = newTerminalCodec(item)
	m.info.encoding = item.name
	return m.display.SetEncoding(m.info.encodingHint())
}

func (m *terminalMenu) open(ctx context.Context) error {
	m.active = true
	if m.info.management != nil {
		view, err := inspectHost(ctx, m.info.endpoint)
		if err != nil || view.Record != m.info.management.Record || view.Runtime == nil {
			m.home("Cannot verify this Host. Reattach before managing the Session.")
			return m.draw()
		}
		m.info.management = &view
		m.info.kept = view.Runtime.Usage[m.info.id].Kept
		if err := m.display.SetTarget(m.info.fields().Target); err != nil {
			return err
		}
	}
	if err := m.refreshBaud(ctx); err != nil {
		m.home(err.Error())
	} else {
		m.home("")
	}
	if m.info.serial != nil && m.device == "" {
		ports, _ := listSerialPorts(ctx)
		for _, port := range ports {
			if port.Name == m.info.target {
				m.device = port.Product
				break
			}
		}
	}
	return m.draw()
}

func (m *terminalMenu) home(message string) {
	m.input = interactive.MenuInput{}
	m.success = false
	m.notice = message
	m.profileError = ""
	var err error
	m.review, err = reviewProfile(m.info)
	if err != nil {
		m.profileError = err.Error()
	}
}

func (m *terminalMenu) done(message string) {
	m.home(message)
	m.success = true
}

func (m *terminalMenu) confirming() bool {
	return m.input.Page == interactive.MenuConfirmClose || m.input.Page == interactive.MenuConfirmDetach || m.input.Page == interactive.MenuSave || m.input.Page == interactive.MenuConfirmBaud
}

func (m *terminalMenu) close() error {
	m.active = false
	return m.display.Overlay(nil)
}

func (m *terminalMenu) beginSave(ctx context.Context, name string) {
	if m.profileError != "" {
		m.home("")
		if m.profileError != "" {
			return
		}
	}
	if err := validateConnectionAlias(name, m.info.isSerial()); err != nil {
		if m.input.Page == interactive.MenuSaveName {
			m.notice = err.Error()
		} else {
			m.input = interactive.MenuInput{Page: interactive.MenuSaveName}
		}
		return
	}
	if err := m.refreshBaud(ctx); err != nil {
		m.home(err.Error())
		return
	}
	draft := m.info
	draft.name = name
	review, err := reviewProfile(draft)
	if err != nil {
		m.home(err.Error())
		return
	}
	if review.saved && name == m.info.name {
		m.home("Already saved")
		return
	}
	m.review = review
	m.input = interactive.MenuInput{Page: interactive.MenuSave, Name: name, Overwrite: review.exists && !review.saved}
}

// Keep the draft local until the file is confirmed. Saving and renaming a
// shared Session are separate operations, so report a partial success.
func (m *terminalMenu) confirmSave(ctx context.Context) error {
	if !m.reviewShown.Load() {
		return nil
	}
	reviewed := m.info.baud
	if err := m.refreshBaud(ctx); err != nil {
		m.home(err.Error())
		return nil
	}
	if reviewed != m.info.baud {
		m.home("Baud rate changed, press s to review again")
		return nil
	}
	draft := m.info
	draft.name = m.input.Name
	if m.review.saved {
		// An existing, identical profile only needs its live label applied.
		current, err := reviewProfile(draft)
		if err != nil || !current.saved {
			m.home("Profile changed, press s to review again")
			return nil
		}
	} else if err := m.review.save(draft); err != nil {
		m.home(err.Error())
		return nil
	}
	if draft.name != m.info.name {
		if err := m.info.changeName(ctx, draft.name); err != nil {
			m.home(fmt.Sprintf("Profile %s saved. Session rename failed: %v", draft.name, err))
			return nil
		}
		m.info.name = draft.name
		if err := m.display.SetLabel(draft.name); err != nil {
			return err
		}
	}
	if m.review.saved {
		m.done("Alias changed: " + draft.name)
	} else {
		m.done("Profile saved: " + draft.name)
	}
	return nil
}

func (d *attachInputDispatcher) menuKeys(data []byte) bool {
	return d.handleMenuInput(data, true)
}

// A transition consumes its read's remaining bytes. A split CRLF is one
// Enter, even when the first byte changed pages. Queued input can complete
// a VT sequence but may not approve a new review.
func (d *attachInputDispatcher) handleMenuInput(data []byte, allowConfirmation bool) bool {
	m := d.menu
	if m.skipLineFeed && len(data) > 0 {
		m.skipLineFeed = false
		if data[0] == '\n' {
			return true
		}
	}
	wasConfirming := m.confirming()
	m.notice, m.success = "", false
	for i, key := range data {
		page := m.input.Page
		action := m.input.Key(key)
		if !allowConfirmation && wasConfirming && (action == 's' || action == 'b' || action == 'X' || action == 'Q' || action == 'K') {
			break
		}
		// Local exit controls remain available during an Agent command. Never
		// forward a literal escape, Ctrl+C or a settings change into that command.
		if d.terminalCommandInputActive() && (action != 0 || page != m.input.Page) && action != 0x1b &&
			action != 'q' && action != 'Q' && action != 'k' && action != 'K' && action != 'x' && action != 'X' {
			m.home("Command running. Use q to detach or k to keep.")
			break
		}
		if page == interactive.MenuHome && m.input.Page == interactive.MenuBaud {
			if m.info.setBaud == nil || m.info.serial == nil {
				m.home(m.info.baudUnavailable())
				break
			}
			if i+1 == len(data) {
				if err := m.refreshBaud(d.ctx); err != nil {
					m.home(err.Error())
					break
				}
			}
		}
		if page == interactive.MenuHome && m.input.Page == interactive.MenuEncoding {
			m.input.EncodingPage = encodingPage(m.info.encoding)
		}
		if action != 0 && key == '\r' && i+1 == len(data) {
			m.skipLineFeed = true
		}
		switch action {
		case 0:
			continue
		case 0x1b:
			if page == interactive.MenuCustomBaud {
				m.input = interactive.MenuInput{Page: interactive.MenuBaud}
				break
			}
			if page == interactive.MenuHome {
				if m.close() != nil {
					d.cancelAttach()
					return false
				}
				return true
			}
			m.home("")
		case 'k', 'x', 'X':
			if m.info.management == nil {
				m.notice = "Requires a managed local Host"
				break
			}
			if action == 'x' {
				m.input.Page = interactive.MenuConfirmClose
				break
			}
			if action == 'X' {
				if !m.reviewShown.Load() {
					m.home("Expand window to review before closing")
					break
				}
				m.closeRequested.Store(true)
				_ = m.close()
				d.cancelAttach()
				return false
			}
			verb := "keep"
			if m.info.kept {
				verb = "unkeep"
			}
			if err := changeSession(d.ctx, *m.info.management, m.info.id, verb); err != nil {
				m.home(err.Error())
				break
			}
			m.info.kept = !m.info.kept
			if err := m.display.SetTarget(m.info.fields().Target); err != nil {
				d.cancelAttach()
				return false
			}
			m.done("Keep: " + onOff(m.info.kept))
		case 'q', 'Q', 'K':
			if action == 'q' && m.info.management != nil {
				// Work or the number of windows may have changed since menu open.
				v, err := inspectHost(d.ctx, m.info.endpoint)
				if err != nil || v.Record != m.info.management.Record || v.Runtime == nil {
					m.home("Cannot verify Host. Retry before detaching.")
					break
				}
				u := v.Runtime.Usage[m.info.id]
				if v.Runtime.immediate() && !v.Runtime.KeepDetached && !u.Kept && u.Terminals == 1 && u.Busy {
					m.input.Page = interactive.MenuConfirmDetach
					break
				}
			}
			if action != 'q' {
				if !m.reviewShown.Load() || m.info.management == nil {
					m.home("Expand window to review before detaching")
					break
				}
				if action == 'K' {
					if err := changeSession(d.ctx, *m.info.management, m.info.id, "keep"); err != nil {
						m.home(err.Error())
						break
					}
				}
			}
			_ = m.close()
			d.cancelAttach()
			return false
		case ']', 3:
			if m.close() != nil {
				d.cancelAttach()
				return false
			}
			if action == ']' {
				action = interactive.DefaultEscapeByte
			}
			return d.sendInput([]byte{action})
		case 'f':
			if m.info.private {
				m.notice = "Files require a shared connection"
				break
			}
			if page != interactive.MenuFiles {
				m.input.Page = interactive.MenuFiles
				break
			}
			if m.close() != nil {
				d.cancelAttach()
				return false
			}
			d.mode = attachInputModeFileMenu
			d.dispatchFileMenuByte(key)
			return true
		case 't':
			m.outputMu.Lock()
			enabled, err := m.prompts.Toggle()
			m.outputMu.Unlock()
			if err != nil {
				d.cancelAttach()
				return false
			}
			m.timestamps = enabled
			m.done("Prompt time: " + onOff(enabled))
		case 'b':
			if err := m.selectBaud(d.ctx); err != nil {
				d.cancelAttach()
				return false
			}
		case 'e':
			if m.input.Choice == "" {
				m.home("")
				break
			}
			item := encodingChoice(m.input.Choice)
			if item == nil {
				m.input.Choice = ""
				m.notice = "Enter 1-37 or an encoding name"
				break
			}
			previous := m.info.encoding
			if previous == item.name {
				m.home("Encoding unchanged")
				break
			}
			if err := m.setEncoding(item); err != nil {
				d.cancelAttach()
				return false
			}
			m.done("Encoding changed: " + previous + " → " + item.name)
		case 'n':
			name := strings.TrimSpace(m.input.Name)
			if name == "" {
				m.home("")
				break
			}
			if page == interactive.MenuSaveName {
				m.beginSave(d.ctx, name)
				break
			}
			if err := m.info.changeName(d.ctx, name); err != nil {
				m.notice = err.Error()
				break
			}
			if err := m.display.SetLabel(name); err != nil {
				d.cancelAttach()
				return false
			}
			m.info.name = name
			m.done("Alias changed: " + name)
		case 's':
			if page != interactive.MenuSave {
				m.beginSave(d.ctx, m.info.name)
				break
			}
			if err := m.confirmSave(d.ctx); err != nil {
				d.cancelAttach()
				return false
			}
		case 'L':
			m.notice = "Alias exceeds 128 bytes. Backspace to edit or Esc to cancel."
		case '!':
			m.notice = "Invalid input"
			if page == interactive.MenuConfirmBaud {
				m.notice = "Press y to apply or Esc to cancel."
			} else if page == interactive.MenuSave && m.input.Overwrite {
				m.notice = "Press y to update or Esc to cancel."
			}
		}
		if m.input.Pasting() {
			continue
		}
		break
	}
	if m.input.PendingEscape() {
		return true
	}
	if err := m.draw(); err != nil {
		d.cancelAttach()
		return false
	}
	if !wasConfirming && m.confirming() {
		m.reviewReady = time.Now()
	}
	return true
}

func (m *terminalMenu) draw() error {
	// Capture values, never dispatcher-owned mutable state, for resize.
	view := menuView{info: m.info, input: m.input, device: m.device, notice: m.notice,
		profileSummary: m.review.profileSummary, success: m.success, profileError: m.profileError,
		timestamps: m.timestamps, color: os.Getenv("NO_COLOR") == ""}
	m.reviewShown.Store(false)
	return m.display.Overlay(func(cols, rows int) string {
		text, full := view.render(cols, rows)
		m.reviewShown.Store(full && (view.input.Page == interactive.MenuConfirmClose || view.input.Page == interactive.MenuConfirmDetach || view.input.Page == interactive.MenuSave || view.input.Page == interactive.MenuConfirmBaud))
		return text
	})
}

type menuView struct {
	profileSummary
	info                         connectionInfo
	input                        interactive.MenuInput
	device, notice, profileError string
	timestamps, success, color   bool
}

func (v menuView) paint(code, value string) string {
	if !v.color {
		return value
	}
	return "\x1b[" + code + "m" + value + "\x1b[0m"
}

var menuColors = regexp.MustCompile("\\x1b\\[[0-9;]*m")

func (v menuView) render(cols, rows int) (string, bool) {
	hot := func(s string) string { return v.paint("96", s) }
	dim := func(s string) string { return v.paint("2", s) }
	field := func(key, label, value string) string {
		prefix := "    "
		if key != "" {
			prefix = hot("[" + key + "] ")
		}
		return " " + prefix + fmt.Sprintf("%-12s", label) + value
	}
	value := func(s string) string { return overviewValue(s) }
	status := func(on bool, yes, no string) string {
		if on {
			return v.paint("92", yes)
		}
		return dim(no)
	}
	quit := "Detach"
	if v.info.private {
		quit = "Close"
	}
	if v.info.foreground {
		quit = "Stop host"
	}
	title := "ChannelTerm"
	prompt := hot(" ChannelTerm> ")
	cols = max(1, cols)
	rule := dim(" " + strings.Repeat("─", min(54, cols-1)))
	aliasPrompt := func() string {
		name := strings.ToValidUTF8(v.input.Name, "")
		if name != "" {
			name = value(name)
		}
		return hot(" Alias> ") + v.paint("93", name)
	}
	alias := value(v.info.name)
	target := value(v.info.target)
	serial := v.info.isSerial()
	compact := " e Encoding  n Alias  s Save  t Time  ? Help  q " + quit + "  Esc Back"
	if v.info.setBaud != nil {
		compact = " b Baud " + compact
	}
	if !v.info.private {
		compact += "  f Files"
	}
	var body []string
	switch v.input.Page {
	case interactive.MenuBaud:
		title = "Baud Rate"
		body = v.baudList(cols)
		body = append(body, "", hot(" [Enter] ")+"Select    "+hot("[Esc] ")+"Back")
		prompt = hot(" Baud> ") + v.paint("93", v.input.Choice)
		compact = prompt + "  c Custom  Esc Back"
	case interactive.MenuCustomBaud:
		title = "Custom Baud Rate"
		body = []string{field("", "Current", fmt.Sprint(v.info.baud)), "", hot(" [Enter] ") + "Select    " + hot("[Esc] ") + "Back"}
		prompt = hot(" New baud> ") + v.paint("93", v.input.Choice)
		compact = prompt
	case interactive.MenuConfirmDetach:
		title = "Active task"
		body = []string{field("", "Session", value(v.info.reference)), field("", "Target", target), "", " Disconnecting may interrupt work."}
		prompt = " " + hot("[q] ") + "Disconnect   " + hot("[k] ") + "Keep and detach   " + hot("[Esc] ") + "Cancel"
		compact = " Expand to review or Esc"
	case interactive.MenuConfirmClose:
		title = "Close shared Session"
		body = []string{field("", "Session", value(v.info.reference)), field("", "Target", target), "", " All clients will be disconnected."}
		prompt = " Close for everyone?  " + hot("[y] ") + "Close    " + hot("[Esc] ") + "Cancel"
		compact = " Expand to review close. Esc Back"
	case interactive.MenuConfirmBaud:
		title = "Change Shared Baud Rate"
		body = []string{field("", "Port", target), field("", "Baud", fmt.Sprintf("%d -> %d", v.info.baud, v.input.PendingBaud)),
			"", v.paint("93", " Affects all windows and AI using this port.")}
		prompt = " Apply to shared port?  " + hot("[y] ") + "Apply    " + hot("[Esc] ") + "Cancel"
		compact = " Expand to review or Esc"
	case interactive.MenuEncoding:
		return v.encodingList(cols, rows)
	case interactive.MenuFiles:
		title = "Files"
		body = []string{field("s", "Send", "Local to remote"), field("r", "Receive", "Remote to local")}
		compact = " s Send  r Receive  Esc Back"
		prompt = hot(" [Esc] ") + "Back"
	case interactive.MenuSaveName:
		title = "Save Connection"
		if serial {
			body = append(body, field("", "Port", target))
			if v.info.baud > 0 {
				body = append(body, field("", "Baud", fmt.Sprint(v.info.baud)))
			}
		} else {
			body = append(body, field("", "SSH", target))
		}
		body = append(body, field("", "Encoding", v.info.encoding), "",
			" Enter a name for this connection.", dim(" Examples: imx6ull, rk3588, esp32"),
			"", hot(" [Enter] ")+"Continue    "+hot("[Esc] ")+"Cancel")
		prompt = aliasPrompt()
		compact = prompt + dim("  e.g. imx6ull  [Enter] Continue")
	case interactive.MenuSave:
		title = "Save Connection"
		body = append(body, field("", "Alias", v.paint("93", value(v.input.Name))))
		for _, row := range v.rows {
			current := value(row.current)
			if row.previous != row.current {
				current = dim(value(row.previous)) + " → " + v.paint("93", current)
			}
			body = append(body, field("", row.label, current))
		}
		body = append(body, "", field("", "Config", value(v.path)), rule)
		prompt = " Save this connection?  " + hot("[Enter] ") + "Save    " + hot("[Esc] ") + "Cancel"
		if v.saved {
			title = "Use Saved Profile"
			prompt = hot(" [Enter] ") + "Use alias    " + hot("[Esc] ") + "Cancel"
		} else if v.input.Overwrite {
			title = "Update Profile"
			count := fmt.Sprintf(" %d settings changed", v.changes)
			if v.changes == 1 {
				count = " 1 setting changed"
			}
			body = append(body, v.paint("93", count))
			prompt = " Overwrite this alias?  " + hot("[y] ") + "Update    " + hot("[Esc] ") + "Cancel"
		}
		compact = " Expand to review or [Esc]"
	case interactive.MenuHelp:
		title = "Shortcuts"
		body = []string{field("e", "Encoding", "←/→ pages, number or name, e=gbk"), field("n", "Alias", "Edit name or type n=NAME"), field("s", "Save", "Review before saving"), field("t", "Time", "Toggle prompt timestamps"), field("", "]", "Send Ctrl+]"), field("q", quit, "Leave this window")}
		if v.info.management != nil {
			body = append(body, field("k", "Keep", "Toggle until closed"), field("x", "Close", "Close for all clients"))
		}
		if v.info.setBaud != nil {
			body = append([]string{field("b", "Baud", "Preset, c for custom or b=921600")}, body...)
		}
		if !v.info.private {
			body = append(body, field("f", "Files", "Send or receive"))
		}
		prompt = hot(" [Esc] ") + "Back"
		compact = " ] Send Ctrl+]   e=gbk   n=NAME   Esc Back"
	default:
		if serial {
			body = append(body, field("", "Port", target))
			if v.device != "" {
				body = append(body, field("", "Device", value(v.device)))
			}
			if v.info.setBaud != nil {
				body = append(body, field("b", "Baud", fmt.Sprint(v.info.baud)))
			} else if v.info.baud > 0 {
				body = append(body, field("", "Baud", fmt.Sprint(v.info.baud)+dim("  (Read only)")))
			} else {
				body = append(body, field("", "Baud", dim("Unavailable")))
			}
		} else {
			body = append(body, field("", "Target", target))
		}
		profile := status(v.saved, "Saved", "Not saved")
		if v.profileError != "" {
			profile = v.paint("91", "Unavailable")
		} else if v.exists && !v.saved {
			profile = v.paint("93", "Modified")
		}
		body = append(body, field("e", "Encoding", v.info.encoding), field("n", "Alias", v.paint("93", alias)), field("s", "Profile", profile))
		if v.input.Page == interactive.MenuName {
			prompt = aliasPrompt()
			compact = prompt
			body = append(body, "", hot(" [Enter] ")+"Apply    "+hot("[Esc] ")+"Cancel")
		} else {
			body = append(body, "")
			if !v.info.private {
				body = append(body, field("f", "Files", "Send / Receive"))
			}
			body = append(body, field("t", "Prompt time", status(v.timestamps, "On", "Off")))
			if v.info.management != nil {
				body = append(body, field("k", "Keep", status(v.info.kept, "ON", "OFF")), field("x", "Close", "For all clients"))
				compact = " k Keep  x Close " + compact
			}
			body = append(body, rule, hot(" [?] ")+"Help    "+hot("[q] ")+quit+"    "+hot("[Esc] ")+"Back")
		}
	}
	if v.notice != "" && v.notice != v.profileError {
		compact = " " + v.paint("93", value(v.notice))
		if v.success {
			compact = " " + v.paint("92", "✓ "+value(v.notice))
		}
		body = append(body, compact)
	}
	if v.input.Page == interactive.MenuHome && v.profileError != "" {
		warning := " " + v.paint("91", "Profile unavailable: "+value(v.profileError))
		body = append(body, warning)
		if v.success {
			compact += v.paint("91", "  (Profile unavailable)")
		} else {
			compact = warning
		}
	}
	top := " " + v.paint("1;96", title) + "   " + v.paint("94", value(v.info.reference))
	lines := append([]string{top, rule}, body...)
	lines = append(lines, "", prompt)
	height := 0
	for _, line := range lines {
		width := termenv.String(menuColors.ReplaceAllString(line, "")).Width()
		height += max(1, (width+cols-1)/cols)
	}
	// Short windows can drop blank lines but must still show every value
	// before accepting a save or shared baud confirmation.
	if rows < height {
		before := len(lines)
		lines = slices.DeleteFunc(lines, func(line string) bool { return line == "" })
		height -= before - len(lines)
	}
	if rows >= height && cols >= 30 {
		return strings.Join(lines, "\r\n"), true
	}
	// Never wrap across a full-screen application's borrowed footer.
	return clippedMenuLine(compact, cols), false
}

func clippedMenuLine(compact string, cols int) string {
	plain := menuColors.ReplaceAllString(compact, "")
	var clipped strings.Builder
	for _, r := range plain {
		cols -= termenv.String(string(r)).Width()
		if cols < 0 {
			break
		}
		clipped.WriteRune(r)
	}
	return clipped.String()
}
