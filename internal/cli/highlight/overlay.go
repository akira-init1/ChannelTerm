package highlight

import (
	"fmt"
	"io"

	"github.com/akira-init1/ChannelTerm/internal/presentation"
)

// SetTarget updates the peer address or serial rate without undoing a rename.
func (s *StatusLine) SetTarget(target string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.fields.Target == target {
		return nil
	}
	s.fields.Target = target
	s.dirty = true
	return s.paint()
}

// SetEncoding changes the local encoding hint independently of SSH peer lookup.
func (s *StatusLine) SetEncoding(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.fields.Encoding == name {
		return nil
	}
	s.fields.Encoding = name
	s.dirty = true
	return s.paint()
}

// SetLabel updates only the name, retaining any newly resolved peer address.
func (s *StatusLine) SetLabel(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	s.fields.Label = name
	s.dirty = true
	return s.paint()
}

// Overlay displays local controls until called with nil. The renderer must
// capture a snapshot because resize can invoke it on the watcher goroutine.
// Background writes remain ordered and bounded independently of the Session.
func (s *StatusLine) Overlay(render func(cols, rows int) string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return io.ErrClosedPipe
	}
	if render == nil {
		return s.hideOverlay()
	}
	s.overlay = render
	return s.drawOverlay()
}

func (s *StatusLine) drawOverlay() error {
	if !s.vt.AtBoundary() || s.continuations != 0 {
		return nil
	}
	prefix := ""
	if !s.overlayVisible {
		// A remote full-screen program already owns the alternate screen.
		// In this case only borrow the local footer, never clear the program.
		s.footerOnly = s.vt.AlternateScreen()
		if !s.footerOnly {
			prefix = "\x1b[?1049h\x1b[r"
		}
		s.overlayVisible = true
	}
	cols := max(1, int(s.cols)-1)
	if s.footerOnly {
		if s.drawnRow == 0 || s.rows < 3 {
			return nil
		}
		return presentation.WriteAll(s.out, []byte(fmt.Sprintf("\x1b7\x1b[%d;1H\x1b[0m\x1b[2K%s\x1b[0m\x1b8", s.rows, s.overlay(cols, 1))))
	}
	return presentation.WriteAll(s.out, []byte(prefix+"\x1b[0m\x1b[H\x1b[J"+s.overlay(cols, int(s.rows))))
}

func (s *StatusLine) hideOverlay() error {
	if s.overlay == nil {
		return nil
	}
	s.overlay = nil
	if s.overlayVisible && !s.footerOnly {
		// Restore margins explicitly. Some terminals share them across screens.
		restore := "\x1b[0m\x1b[?1049l"
		if s.drawnRow != 0 && !s.setMargins {
			restore += fmt.Sprintf("\x1b7\x1b[1;%dr\x1b8", s.contentRows)
		}
		if err := presentation.WriteAll(s.out, []byte(restore)); err != nil {
			return err
		}
	}
	s.overlayVisible = false
	s.dirty = true
	if err := s.paint(); err != nil {
		return err
	}
	pending := s.deferred
	s.deferred = nil
	if len(pending) > 0 {
		if _, err := s.write(pending); err != nil {
			return err
		}
	}
	if s.overflow {
		s.overflow = false
		// Reset any incomplete sequence before the local omission notice.
		_, err := s.write([]byte("\x18\r\n[ChannelTerm] Output skipped while menu was open.\r\n"))
		return err
	}
	return nil
}
