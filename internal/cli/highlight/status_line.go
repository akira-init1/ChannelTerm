// Package highlight draws the local CLI status bar and menu overlay.
package highlight

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/akira-init1/ChannelTerm/internal/presentation"
)

// StatusFields holds plain, untrusted display text. Only the renderer supplies VT sequences.
type StatusFields struct {
	Label, Reference, Target string
	Encoding                 string
	Private                  bool
}

// StatusLine reserves a local connection bar and, when space permits, a blank
// row above it. Writes and window changes may arrive concurrently.
// It never owns the underlying writer or sends control sequences to the peer.
type StatusLine struct {
	mu                                   sync.Mutex
	out                                  io.Writer
	fields                               StatusFields
	contentRows                          uint16
	cols, rows                           uint16
	drawnRow                             uint16
	vt                                   presentation.ControlState
	continuations                        int
	dirty                                bool
	setMargins                           bool
	closed                               bool
	overlay                              func(int, int) string
	overlayVisible, footerOnly, overflow bool
	deferred                             []byte
}

// ContentRows keeps at least two scrolling rows. Drop the blank separator
// before dropping the footer, and leave the last column free to avoid wrap.
func ContentRows(cols, rows uint16) uint16 {
	if rows < 3 || cols < 2 {
		return rows
	}
	return max(2, rows-2)
}

// NewStatusLine prepares a local display. Resize installs the initial margins.
func NewStatusLine(out io.Writer, fields StatusFields) *StatusLine {
	return &StatusLine{out: out, fields: fields}
}

// SetFields refreshes only the footer when additional connection details arrive.
// Like Resize it waits for a safe boundary in a fragmented terminal stream.
func (s *StatusLine) SetFields(fields StatusFields) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.fields == fields {
		return nil
	}
	s.fields = fields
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
	if s.overlay != nil {
		return s.drawOverlay()
	}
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
	if s.overlay != nil {
		// Finish a split UTF-8 character or control sequence before entering
		// the menu. Its escape codes must never become part of remote output.
		size := len(p)
		for len(p) > 0 && !s.overlayVisible {
			if _, err := s.write(p[:1]); err != nil {
				return 0, err
			}
			p = p[1:]
			if err := s.drawOverlay(); err != nil {
				return 0, err
			}
		}
		const limit = 1 << 20
		if len(s.deferred)+len(p) > limit {
			s.overflow = true
		}
		if !s.overflow {
			s.deferred = append(s.deferred, p...)
		}
		return size, nil
	}
	return s.write(p)
}

func (s *StatusLine) write(p []byte) (int, error) {
	start := 0
	for i, b := range p {
		inCSI, afterEscape := s.vt.InCSI(), s.vt.AfterEscape()
		alternate := s.vt.AlternateScreen()
		var correction string
		if inCSI && s.drawnRow != 0 {
			correction = s.limitToContent(b)
		}
		s.vt.Feed(b)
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
		if inCSI && b == 'J' {
			s.dirty = true
		}
		reset := afterEscape && b == 'c'
		switched := alternate != s.vt.AlternateScreen()
		if correction == "" && !reset && !switched {
			continue
		}
		if err := presentation.WriteAll(s.out, p[start:i+1]); err != nil {
			return 0, err
		}
		start = i + 1
		if correction != "" {
			if err := presentation.WriteAll(s.out, []byte(correction)); err != nil {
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
	if err := presentation.WriteAll(s.out, p[start:]); err != nil {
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
		first, _, _ := strings.Cut(s.vt.Parameters(), ";")
		if row, err := strconv.Atoi(first); err == nil && row > int(s.contentRows) {
			return fmt.Sprintf("\x1b[%dd", s.contentRows)
		}
	case 'r':
		first, last, _ := strings.Cut(s.vt.Parameters(), ";")
		if last != "" {
			bottom, err := strconv.Atoi(last)
			if err != nil || bottom > 0 && bottom <= int(s.contentRows) {
				return ""
			}
		}
		top, err := strconv.Atoi(first)
		if first != "" && err != nil {
			return ""
		}
		if top >= int(s.contentRows) {
			top = 1
		}
		return fmt.Sprintf("\x1b[%d;%dr", max(1, top), s.contentRows)
	}
	return ""
}

// paint uses DECSC/DECRC to restore both cursor and attributes. After a
// resize the terminal may have moved a live prompt onto the last row.
func (s *StatusLine) paint() error {
	if s.overlay != nil || !s.dirty || !s.vt.AtBoundary() || s.continuations != 0 {
		return nil
	}
	s.dirty = false
	content := ContentRows(s.cols, s.rows)
	if content == s.rows {
		if s.drawnRow == 0 {
			return nil
		}
		clear := ""
		if s.drawnRow <= s.rows {
			clear = fmt.Sprintf("\x1b[%d;1H\x1b[2K", s.drawnRow)
		}
		s.drawnRow = 0
		return presentation.WriteAll(s.out, []byte("\x1b7\x1b[r"+clear+"\x1b8"))
	}
	var buf strings.Builder
	if s.setMargins {
		// Index once per reserved row before moving back. This scrolls a
		// prompt at the bottom just enough to clear both reserved rows.
		if s.drawnRow != 0 {
			buf.WriteString("\x1b7\x1b[r\x1b8")
		}
		buf.WriteString("\x1bD")
		if s.drawnRow != 0 && !s.vt.AlternateScreen() {
			// Reflow may move the old bar. Only clear below the live prompt.
			buf.WriteString("\x1b[2K\x1b[J")
		}
		if s.rows-content == 2 {
			buf.WriteString("\x1bD\x1b[A")
		}
		buf.WriteString("\x1b[A")
	}
	buf.WriteString("\x1b7")
	if s.setMargins {
		fmt.Fprintf(&buf, "\x1b[1;%dr", content)
		s.setMargins = false
	}
	if s.rows-content == 2 {
		fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[0m\x1b[2K", content+1)
	}
	fmt.Fprintf(&buf, "\x1b[%d;1H", s.rows)
	s.fields.render(&buf, int(s.cols)-1)
	buf.WriteString("\x1b[0m\x1b8")
	s.contentRows = content
	s.drawnRow = s.rows
	return presentation.WriteAll(s.out, []byte(buf.String()))
}

// render fills the row using background erase, without writing the last
// cell. Reserve the reference and private marker before optional details.
func (f StatusFields) render(buf *strings.Builder, cols int) {
	const (
		base   = "\x1b[0;48;2;30;43;56;38;2;185;202;219m"
		badge  = "\x1b[1;48;2;143;200;247;38;2;14;33;51m"
		accent = "\x1b[38;2;158;212;254m"
		menu   = "Ctrl+] Menu"
	)
	buf.WriteString(base + "\x1b[2K" + badge)
	ref, refWidth := statusText(f.Reference, cols)
	if refWidth+2 > cols {
		buf.WriteString(ref)
		return
	}
	remaining := cols - refWidth - 2
	private := ""
	if f.Private {
		private = " | private"
		if remaining < len(private) {
			private = " private"
		}
		if remaining < len(private) {
			private = ""
		}
		remaining -= len(private)
	}
	// Only show a complete label. A clipped name could identify a different board.
	label := strings.TrimSpace(f.Label)
	name, width := statusText(label, remaining-1)
	separator := " "
	buf.WriteByte(' ')
	if label != "" && label != ref && name == label {
		buf.WriteString(name + " " + base + accent + " " + ref + base)
		remaining -= width + 1
		separator = " | "
	} else {
		buf.WriteString(ref + " " + base)
	}
	// Never display a partial IP address, port or baud rate as a real target.
	target, used := statusText(f.Target, remaining-1)
	if target == "" || len(target) != len(f.Target) {
		buf.WriteString(private)
		return
	}
	if remaining < len(separator)+used {
		separator = " "
	}
	buf.WriteString(separator + target)
	remaining -= len(separator) + used
	buf.WriteString(private)
	if f.Encoding != "" {
		if name, width := statusText(f.Encoding, remaining-3); name == f.Encoding {
			buf.WriteString(" | " + name)
			remaining -= width + 3
		}
	}
	if remaining >= len(menu)+2 {
		fmt.Fprintf(buf, "\x1b[%dG%s%s", cols-len(menu)+1, accent, menu)
	}
}

// statusText treats metadata as plain text. Budget two cells for non-ASCII
// characters so a wide glyph cannot wrap the bar onto another row.
func statusText(text string, cols int) (string, int) {
	limit := cols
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
	return line.String(), limit - cols
}

// Close restores the full terminal scroll region on detach or connection loss.
func (s *StatusLine) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if err := s.hideOverlay(); err != nil {
		return err
	}
	s.closed = true
	if s.drawnRow == 0 {
		return nil
	}
	var buf strings.Builder
	if !s.vt.AtBoundary() {
		buf.WriteByte(0x18)
	}
	fmt.Fprintf(&buf, "\x1b7\x1b[r\x1b[%d;1H\x1b[2K\x1b8", s.drawnRow)
	return presentation.WriteAll(s.out, []byte(buf.String()))
}
