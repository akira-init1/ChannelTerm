package highlight

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// StatusLine reserves the last visible row of a VT terminal for a local
// connection description. Writes and window changes may arrive concurrently.
// It never owns the underlying writer or sends control sequences to the peer.
type StatusLine struct {
	mu            sync.Mutex
	out           io.Writer
	text          string
	cols, rows    uint16
	drawnRow      uint16
	vt            vtTracker
	continuations int
	dirty         bool
	setMargins    bool
	closed        bool
}

// ContentRows leaves space for a footer only when scrolling still has at
// least two rows and the last column can be left unused to avoid auto-wrap.
func ContentRows(cols, rows uint16) uint16 {
	if rows < 3 || cols < 2 {
		return rows
	}
	return rows - 1
}

// NewStatusLine prepares a local display. Resize installs the initial margins.
func NewStatusLine(out io.Writer, text string) *StatusLine {
	return &StatusLine{out: out, text: text}
}

// SetText refreshes only the footer when additional connection details arrive.
// Like Resize it waits for a safe boundary in a fragmented terminal stream.
func (s *StatusLine) SetText(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.text == text {
		return nil
	}
	s.text = text
	s.dirty = true
	return s.paint()
}

// Resize updates the scroll region even when the remote console is idle.
// Defer painting across fragmented escape sequences or UTF-8 characters.
func (s *StatusLine) Resize(cols, rows uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.cols, s.rows = cols, rows
	s.dirty = true
	s.setMargins = true
	return s.paint()
}

// Write forwards the terminal stream. Ordinary scrolling stays within the
// margins without per-line redraws. Clears and screen switches invalidate the
// footer, including when their escape sequences span multiple writes.
func (s *StatusLine) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	start := 0
	for i, b := range p {
		state, alternate := s.vt.state, s.vt.alternateScreen
		var correction string
		if state == vtCSI && s.drawnRow != 0 {
			correction = s.limitToContent(b)
		}
		s.vt.feed(b)
		switch {
		case b < 0x80:
			s.continuations = 0
		case b < 0xc0:
			s.continuations = max(0, s.continuations-1)
		case b < 0xe0:
			s.continuations = 1
		case b < 0xf0:
			s.continuations = 2
		default:
			s.continuations = 3
		}
		if state == vtCSI && b == 'J' {
			s.dirty = true
		}
		reset := state == vtEscape && b == 'c'
		switched := alternate != s.vt.alternateScreen
		if correction == "" && !reset && !switched {
			continue
		}
		if err := writeAll(s.out, p[start:i+1]); err != nil {
			return 0, err
		}
		start = i + 1
		if correction != "" {
			if err := writeAll(s.out, []byte(correction)); err != nil {
				return 0, err
			}
		}
		if reset || switched {
			s.dirty = true
			s.setMargins = true
			if err := s.paint(); err != nil {
				return 0, err
			}
		}
	}
	if err := writeAll(s.out, p[start:]); err != nil {
		return 0, err
	}
	return len(p), s.paint()
}

// Absolute positioning ignores the scroll region. A shell's size probe or
// a larger owner's full-screen program can therefore land on the footer.
// Correct the row before the next byte without touching the saved cursor.
func (s *StatusLine) limitToContent(final byte) string {
	switch final {
	case 'H', 'f', 'd':
		first, _, _ := strings.Cut(string(s.vt.csiParameters), ";")
		if row, err := strconv.Atoi(first); err == nil && row >= int(s.drawnRow) {
			return fmt.Sprintf("\x1b[%dd", s.drawnRow-1)
		}
	case 'r':
		first, last, _ := strings.Cut(string(s.vt.csiParameters), ";")
		if last != "" {
			bottom, err := strconv.Atoi(last)
			if err != nil || bottom > 0 && bottom < int(s.drawnRow) {
				return ""
			}
		}
		top, err := strconv.Atoi(first)
		if first != "" && err != nil {
			return ""
		}
		if top >= int(s.drawnRow)-1 {
			top = 1
		}
		return fmt.Sprintf("\x1b[%d;%dr", max(1, top), s.drawnRow-1)
	}
	return ""
}

// paint uses DECSC/DECRC to restore both cursor and attributes. After a
// resize the terminal may have moved a live prompt onto the last row.
func (s *StatusLine) paint() error {
	if !s.dirty || s.vt.state != vtGround || s.continuations != 0 {
		return nil
	}
	s.dirty = false
	if ContentRows(s.cols, s.rows) == s.rows {
		if s.drawnRow == 0 {
			return nil
		}
		clear := ""
		if s.drawnRow <= s.rows {
			clear = fmt.Sprintf("\x1b[%d;1H\x1b[2K", s.drawnRow)
		}
		s.drawnRow = 0
		return writeAll(s.out, []byte("\x1b7\x1b[r"+clear+"\x1b8"))
	}
	var buf strings.Builder
	if s.setMargins {
		// Reset stale margins before indexing down and moving back up.
		// At the bottom this scrolls the prompt up one row. Elsewhere it
		// leaves the cursor unchanged, including its horizontal position.
		if s.drawnRow != 0 {
			buf.WriteString("\x1b7\x1b[r\x1b8")
		}
		buf.WriteString("\x1bD")
		if s.drawnRow != 0 && !s.vt.alternateScreen {
			// Reflow can move the old bar or wrap it across several rows.
			// Clear below the live prompt, never at an old absolute row
			// that can now contain scrollback. Full-screen apps own their
			// own redraws on the alternate screen.
			buf.WriteString("\x1b[2K\x1b[J")
		}
		buf.WriteString("\x1b[A")
	}
	buf.WriteString("\x1b7")
	if s.setMargins {
		fmt.Fprintf(&buf, "\x1b[1;%dr", s.rows-1)
		s.setMargins = false
	}
	fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[0m\x1b[2K\x1b[7m", s.rows)
	buf.WriteString(statusText(s.text, int(s.cols)-1))
	buf.WriteString("\x1b[0m\x1b8")
	s.drawnRow = s.rows
	return writeAll(s.out, []byte(buf.String()))
}

// statusText treats metadata as plain text. Budget two cells for non-ASCII
// characters so a wide glyph cannot wrap the bar onto another row.
func statusText(text string, cols int) string {
	var line strings.Builder
	for _, r := range text {
		if !unicode.IsPrint(r) {
			r = '?'
		}
		width := 1
		if r > 127 {
			width = 2
		}
		if width > cols {
			break
		}
		line.WriteRune(r)
		cols -= width
	}
	return line.String()
}

// Close restores the full terminal scroll region on detach or connection loss.
func (s *StatusLine) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.drawnRow == 0 {
		return nil
	}
	var buf strings.Builder
	if s.vt.state != vtGround {
		buf.WriteByte(0x18)
	}
	fmt.Fprintf(&buf, "\x1b7\x1b[r\x1b[%d;1H\x1b[2K\x1b8", s.drawnRow)
	return writeAll(s.out, []byte(buf.String()))
}
