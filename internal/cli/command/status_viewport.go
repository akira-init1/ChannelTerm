package command

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// statusViewport owns the device's display cursor, pending escape sequences,
// primary screen and alternate screen. Its emulator has no device writer.
// Callers serialize all methods with the status bar's display lock.
type statusViewport struct {
	*cvt.Emulator
	done       chan struct{}
	inputModes map[ansi.Mode]bool
	bell       bool
	queries    strings.Builder
	parseState parser.State
	utf8Tail   []byte
}

func newStatusViewport(cols, rows int) *statusViewport {
	v := &statusViewport{Emulator: cvt.NewEmulator(cols, rows), done: make(chan struct{}), inputModes: make(map[ansi.Mode]bool)}
	// Queries in received output can produce terminal replies. Drain them locally
	// so they cannot block output or become unsolicited serial/SSH input.
	go func() {
		defer close(v.done)
		_, _ = io.Copy(io.Discard, v.Emulator)
	}()
	v.SetCallbacks(cvt.Callbacks{
		Bell:        func() { v.bell = true },
		EnableMode:  func(m ansi.Mode) { v.setInputMode(m, true) },
		DisableMode: func(m ansi.Mode) { v.setInputMode(m, false) },
	})
	// Let the real terminal answer device-requested identity and cursor queries,
	// using its existing input route. Capture the logical cursor at the query,
	// since subsequent bytes in the same read may already have moved it.
	for _, q := range []struct {
		cmd int
		seq string
		arg int
	}{
		{'n', "\x1b[5n", 5}, {'n', "\x1b[6n", 6},
		{ansi.Command('?', 0, 'n'), "\x1b[?6n", 6},
		{'c', "\x1b[c", 0}, {ansi.Command('>', 0, 'c'), "\x1b[>c", 0},
	} {
		v.RegisterCsiHandler(q.cmd, func(params ansi.Params) bool {
			arg, _, _ := params.Param(0, 0)
			if len(params) > 1 || arg != q.arg {
				return false
			}
			v.cursor(&v.queries)
			v.queries.WriteString(q.seq)
			return true
		})
	}
	return v
}

// writeDevice feeds cvt complete UTF-8 characters. Its byte parser otherwise
// counts an ESC or ASCII byte after a truncated character as a continuation.
// Follow cvt's own transition table: control strings may contain opaque bytes,
// and standalone 8-bit controls must reach their handlers unchanged.
func (v *statusViewport) writeDevice(data []byte) error {
	if len(v.utf8Tail) > 0 {
		data = append(v.utf8Tail, data...)
		v.utf8Tail = nil
	}
	start := 0
	for i := 0; i < len(data); {
		next, _ := parser.Table.Transition(v.parseState, data[i])
		if next != parser.Utf8State {
			v.parseState = next
			i++
			continue
		}

		char := data[i:]
		if !utf8.FullRune(char) {
			v.utf8Tail = append([]byte(nil), char...)
			data = data[:i]
			break
		}
		r, n := utf8.DecodeRune(char)
		if r == utf8.RuneError && n == 1 {
			// Replace just the incomplete prefix. Reprocess the offending
			// byte so it can start the prompt's color or another character.
			for n < len(char) && !utf8.FullRune(char[:n+1]) {
				n++
			}
			if _, err := v.Emulator.Write(data[start:i]); err != nil {
				return err
			}
			if _, err := v.Emulator.WriteString("\uFFFD"); err != nil {
				return err
			}
			start = i + n
		}
		v.parseState = parser.GroundState
		i += n
	}
	_, err := v.Emulator.Write(data[start:])
	return err
}

// A shorter primary screen must retain the line being edited. Resize clamps
// the cursor to the new bottom, so move its row there first. Copy cells directly
// to preserve rendition and an escape sequence split across the resize.
func (v *statusViewport) resize(cols, rows int) {
	drop := max(0, v.CursorPosition().Y-rows+1)
	if drop > 0 && !v.IsAltScreen() {
		line := make(uv.Line, v.Width())
		for y := 0; y < drop; y++ {
			for x := range line {
				line[x] = *v.CellAt(x, y)
			}
			v.Scrollback().Push(line)
		}
		for y := 0; y < rows; y++ {
			for x := 0; x < v.Width(); x++ {
				*v.CellAt(x, y) = *v.CellAt(x, y+drop)
			}
		}
	}
	v.Resize(cols, rows)
}

func (v *statusViewport) close() {
	_ = v.Close()
	<-v.done
}

// Mirror only modes that govern how the native terminal encodes operator input.
// Screen layout, scrolling and cursor addressing belong to the emulator.
func (v *statusViewport) setInputMode(m ansi.Mode, enabled bool) {
	switch m {
	case ansi.ModeCursorKeys, ansi.ModeNumericKeypad, ansi.ModeBracketedPaste,
		ansi.ModeMouseX10, ansi.ModeMouseNormal, ansi.ModeMouseButtonEvent, ansi.ModeMouseAnyEvent,
		ansi.ModeMouseExtSgr, ansi.ModeFocusEvent:
		if enabled {
			v.inputModes[m] = true
		} else {
			delete(v.inputModes, m)
		}
	}
}

func (v *statusViewport) cursor(frame *strings.Builder) {
	p := v.CursorPosition()
	fmt.Fprintf(frame, "\x1b[%d;%dH", p.Y+1, p.X+1)
}

// statusFrame caches the rows actually painted in the native terminal.
type statusFrame struct {
	lines     []string
	modes     map[ansi.Mode]bool
	alternate bool
}

func (f *statusFrame) syncModes(frame *strings.Builder, want map[ansi.Mode]bool) {
	for mode := range f.modes {
		if !want[mode] {
			frame.WriteString(ansi.ResetMode(mode))
			delete(f.modes, mode)
		}
	}
	for mode := range want {
		if !f.modes[mode] {
			if f.modes == nil {
				f.modes = make(map[ansi.Mode]bool)
			}
			frame.WriteString(ansi.SetMode(mode))
			f.modes[mode] = true
		}
	}
}

func paintStatusRow(frame *strings.Builder, row int, line string) {
	fmt.Fprintf(frame, "\x1b[%d;1H\x1b[0m\x1b[2K%s", row, line)
}

// Project scrolled-off lines into the native primary scrollback before drawing
// changed rows. The physical footer never becomes a device history line.
func (f *statusFrame) paint(v *statusViewport, rows int, footer string) string {
	var frame strings.Builder
	f.syncModes(&frame, v.inputModes)
	wantAlt := v.IsAltScreen()
	history := v.Scrollback()
	if f.alternate && (!wantAlt || history.Len() > 0) {
		frame.WriteString("\x1b[?1049l")
		f.alternate = false
		f.lines = nil
	}
	if history.Len() > 0 {
		for i := 0; i < history.Len(); i++ {
			line := history.Line(i)
			for len(line) > v.Width() {
				// Never divide a wide glyph between two physical history rows.
				end := v.Width()
				if line[end].Width == 0 && end > 1 {
					end--
				}
				paintStatusRow(&frame, 1, line[:end].Render())
				fmt.Fprintf(&frame, "\x1b[%d;1H\n", rows)
				line = line[end:]
			}
			paintStatusRow(&frame, 1, line.Render())
			fmt.Fprintf(&frame, "\x1b[%d;1H\n", rows)
		}
		f.lines = nil
	}
	history.Clear()
	if !f.alternate && wantAlt {
		frame.WriteString("\x1b[?1049h")
		f.alternate = true
		f.lines = nil
	}
	lines := strings.Split(v.Render(), "\n")
	if len(lines) < rows {
		lines = append(lines, footer)
	}
	cursor := v.CursorPosition()
	for i, line := range lines {
		trimmed := strings.TrimRight(line, " ")
		if i == cursor.Y && len(trimmed) < len(line) {
			// Keep spaces already echoed in the prompt, up to its typing cursor.
			spaces := min(len(line)-len(trimmed), max(0, cursor.X-ansi.StringWidth(trimmed)))
			trimmed = line[:len(trimmed)+spaces]
		}
		line = trimmed
		lines[i] = line
		if i >= len(f.lines) || line != f.lines[i] {
			paintStatusRow(&frame, i+1, line)
		}
	}
	f.lines = lines
	if v.bell {
		frame.WriteByte('\a')
		v.bell = false
	}
	frame.WriteString(v.queries.String())
	v.queries.Reset()
	v.cursor(&frame)
	if v.CursorHidden() {
		frame.WriteString("\x1b[?25l")
	} else {
		frame.WriteString("\x1b[?25h")
	}
	return frame.String()
}
