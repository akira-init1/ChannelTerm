package command

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/muesli/termenv"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
)

// terminalMenu lives on the existing input dispatcher. The display owns
// screen restoration, including when output ends before the next keystroke.
type terminalMenu struct {
	display               *connectionDisplay
	reviewShown           atomic.Bool
	info                  connectionInfo
	input                 interactive.MenuInput
	active, saveAfterName bool
	review                profileReview
	notice, device        string
	timestamps            bool
	outputMu              *sync.Mutex
	prompts               *promptTimestampRenderer
	codec                 terminalCodec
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
	m.saveAfterName = false
	m.notice = message
	var err error
	m.review, err = reviewProfile(m.info)
	if err != nil {
		m.notice = err.Error()
	}
}

func (m *terminalMenu) close() error {
	m.active = false
	return m.display.Overlay(nil)
}

func (m *terminalMenu) beginSave(ctx context.Context) {
	if err := m.refreshBaud(ctx); err != nil {
		m.home(err.Error())
		return
	}
	if err := validateConnectionAlias(m.info.name, m.info.isSerial()); err != nil {
		m.input = interactive.MenuInput{Page: interactive.MenuName}
		m.notice = "Choose an alias to save"
		m.saveAfterName = true
		return
	}
	review, err := reviewProfile(m.info)
	if err != nil {
		m.home(err.Error())
		return
	}
	m.review = review
	if review.saved {
		m.home("Already saved")
		return
	}
	m.input = interactive.MenuInput{Page: interactive.MenuSave, Overwrite: review.exists}
}

// A transition that commits a name, requests a review, or leaves the menu
// consumes the rest of that read. A pasted command cannot approve its own
// overwrite or leak a trailing newline to the shell.
func (d *attachInputDispatcher) menuKeys(data []byte) bool {
	m := d.menu
	for i, key := range data {
		page := m.input.Page
		action := m.input.Key(key)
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
		m.notice = ""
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
		case 'q':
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
			if err := m.setEncoding(item); err != nil {
				d.cancelAttach()
				return false
			}
			m.home("")
		case 'n':
			name := strings.TrimSpace(m.input.Name)
			if name == "" {
				m.home("")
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
			save := m.saveAfterName
			m.home("")
			if save {
				m.beginSave(d.ctx)
			}
		case 's':
			if page != interactive.MenuSave {
				m.beginSave(d.ctx)
				break
			}
			if !m.reviewShown.Load() {
				break
			}
			reviewed := m.info.baud
			if err := m.refreshBaud(d.ctx); err != nil {
				m.home(err.Error())
				break
			}
			if reviewed != m.info.baud {
				m.home("Baud rate changed, press s to review again")
				break
			}
			if err := m.review.save(m.info); err != nil {
				m.home(err.Error())
				break
			}
			m.home("")
		case '!':
			m.notice = "Invalid input"
		}
		break
	}
	if err := m.draw(); err != nil {
		d.cancelAttach()
		return false
	}
	return true
}

func (m *terminalMenu) draw() error {
	// Capture values, never dispatcher-owned mutable state, for resize.
	view := menuView{info: m.info, input: m.input, device: m.device, notice: m.notice,
		saved: m.review.saved, key: m.review.key, previous: m.review.previous, path: m.review.path,
		timestamps: m.timestamps, color: os.Getenv("NO_COLOR") == ""}
	m.reviewShown.Store(false)
	return m.display.Overlay(func(cols, rows int) string {
		text, full := view.render(cols, rows)
		m.reviewShown.Store(full && (view.input.Page == interactive.MenuSave || view.input.Page == interactive.MenuConfirmBaud))
		return text
	})
}

type menuView struct {
	info                                connectionInfo
	input                               interactive.MenuInput
	device, notice, key, previous, path string
	timestamps, saved, color            bool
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
		body = append(body, "", dim(" Enter  Select    Esc  Back"))
		prompt = hot(" Baud> ") + v.paint("93", v.input.Choice)
		compact = prompt + "  c Custom  Esc Back"
	case interactive.MenuCustomBaud:
		title = "Custom Baud Rate"
		body = []string{field("", "Current", fmt.Sprint(v.info.baud)), "", dim(" Enter  Select    Esc  Back")}
		prompt = hot(" New baud> ") + v.paint("93", v.input.Choice)
		compact = prompt
	case interactive.MenuConfirmBaud:
		title = "Change Shared Baud Rate"
		body = []string{field("", "Port", target), field("", "Baud", fmt.Sprintf("%d -> %d", v.info.baud, v.input.PendingBaud)),
			"", v.paint("93", " Affects all windows and AI using this port.")}
		prompt = hot(" Apply to shared port? [y/N] ")
		compact = " Expand to review or Esc"
	case interactive.MenuEncoding:
		return v.encodingList(cols, rows)
	case interactive.MenuFiles:
		title = "Files"
		body = []string{field("s", "Send", "Local to remote"), field("r", "Receive", "Remote to local")}
		compact = " s Send  r Receive  Esc Back"
		prompt = dim(" Esc  Back")
	case interactive.MenuSave:
		title = "Save connection"
		body = append(body, field("", "Alias", v.paint("93", alias)))
		if serial {
			p := v.info.serial
			body = append(body, field("", "Port", target), field("", "Baud", fmt.Sprint(p.BaudRate)),
				field("", "Format", fmt.Sprintf("%d data bits, %s parity, %s stop", p.DataBits, value(p.Parity), value(p.StopBits))),
				field("", "Flow", value(p.FlowControl)), field("", "Wake", fmt.Sprint(p.Wake)))
		} else {
			body = append(body, field("", "SSH", target), field("", "Login key", value(v.key)))
		}
		body = append(body, field("", "Encoding", v.info.encoding), field("", "Config", value(v.path)))
		prompt = hot(" Save this connection? [Y/n] ")
		if v.input.Overwrite {
			body = append(body, field("", "Replaces", v.paint("93", value(v.previous))))
			prompt = hot(" Overwrite this alias? [y/N] ")
		}
		compact = " Expand terminal or exit full screen to review. Esc Back"
	case interactive.MenuHelp:
		title = "Shortcuts"
		body = []string{field("e", "Encoding", "←/→ pages, number or name, e=gbk"), field("n", "Alias", "Edit name or type n=NAME"), field("s", "Save", "Review before saving"), field("t", "Time", "Toggle prompt timestamps"), field("", "]", "Send Ctrl+]"), field("q", quit, "Leave this window")}
		if v.info.setBaud != nil {
			body = append([]string{field("b", "Baud", "Preset, c for custom or b=921600")}, body...)
		}
		if !v.info.private {
			body = append(body, field("f", "Files", "Send or receive"))
		}
		prompt = dim(" Esc  Back")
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
		body = append(body, field("e", "Encoding", v.info.encoding), field("n", "Alias", v.paint("93", alias)), field("s", "Profile", status(v.saved, "Saved", "Not saved")))
		if v.input.Page == interactive.MenuName {
			name := strings.ToValidUTF8(v.input.Name, "")
			if name != "" {
				name = overviewValue(name)
			}
			prompt = hot(" Alias> ") + v.paint("93", name)
			compact = prompt
			body = append(body, "", dim(" Enter  Apply     Esc  Cancel"))
		} else {
			body = append(body, "")
			if !v.info.private {
				body = append(body, field("f", "Files", "Send / Receive"))
			}
			body = append(body, field("t", "Prompt time", status(v.timestamps, "On", "Off")))
			body = append(body, "", hot(" [?] ")+"Help    "+hot("[q] ")+quit+"    "+dim("Esc  Back"))
		}
	}
	if v.notice != "" {
		body = append(body, " "+v.paint("93", value(v.notice)))
		compact = " " + value(v.notice)
	}
	cols = max(1, cols)
	top := " " + v.paint("1;96", title) + "   " + v.paint("94", value(v.info.reference))
	rule := dim(" " + strings.Repeat("─", min(54, cols-1)))
	lines := append([]string{top, rule}, body...)
	lines = append(lines, "", prompt)
	height := 0
	for _, line := range lines {
		width := termenv.String(menuColors.ReplaceAllString(line, "")).Width()
		height += max(1, (width+cols-1)/cols)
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
