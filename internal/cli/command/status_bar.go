package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
	"github.com/muesli/termenv"
	"golang.org/x/term"
)

// statusBar serializes local display updates. Device output and the local menu
// have separate terminal state so neither can consume the other's escape bytes.
type statusBar struct {
	mu                   sync.Mutex
	output               io.Writer
	size                 terminalinput.Size
	measure              func() (terminalinput.Size, error)
	device, menuView     *statusViewport
	frame                statusFrame
	passthrough          *ansi.Parser
	nativeAlternate      bool
	active, closed, menu bool
	text                 string
	footer               string
	failure              error
}

// newConsoleStatusBar requires real interactive input/output and known geometry.
// Pipes, dumb terminals and explicit opt-out retain exactly the old output path.
func newConsoleStatusBar(input io.Reader, output io.Writer, enabled bool) *statusBar {
	in, inOK := input.(*os.File)
	out, outOK := output.(*os.File)
	if !inOK || !outOK || !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) || os.Getenv("TERM") == "dumb" {
		return nil
	}
	size, err := terminalinput.ReadSize(out)
	if err != nil || size.Columns < 40 || size.Rows < 4 || size.Columns > 1000 || size.Rows > 1000 || !enableANSIOutput(out) {
		return nil
	}
	return &statusBar{output: output, size: size, measure: func() (terminalinput.Size, error) { return terminalinput.ReadSize(out) }, active: enabled, text: "Control unknown | Ctrl+] Menu"}
}

func statusCells(text string, width int) string {
	var s strings.Builder
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			r = ' '
		}
		candidate := s.String() + string(r)
		if termenv.String(candidate).Width() > width {
			break
		}
		s.WriteRune(r)
		if s.Len() > 2048 {
			break
		}
	}
	return s.String()
}

func (b *statusBar) view() *statusViewport {
	if b.menu {
		return b.menuView
	}
	return b.device
}

// prepareLocked measures the physical terminal and sizes both logical screens.
// A one-row window gives its only row to the device until space returns.
func (b *statusBar) prepareLocked() (bool, error) {
	changed := false
	if b.measure != nil {
		size, err := b.measure()
		if err == nil && size.Columns > 0 && size.Rows > 0 && size.Columns <= 1000 && size.Rows <= 1000 && size != b.size {
			b.size = size
			changed = true
		}
	}
	rows := max(1, int(b.size.Rows)-1)
	cols := int(b.size.Columns)
	if b.device == nil {
		b.device = newStatusViewport(cols, rows)
		// Move existing shell output into native scrollback before taking the display.
		if err := writeAll(b.output, []byte(strings.Repeat("\r\n", int(b.size.Rows)))); err != nil {
			return false, err
		}
		changed = true
	}
	if b.menu && b.menuView == nil {
		b.menuView = newStatusViewport(cols, rows)
		changed = true
	}
	if changed {
		b.footer = statusCells(b.text, cols-1)
		for _, v := range []*statusViewport{b.device, b.menuView} {
			if v != nil && (v.Width() != cols || v.Height() != rows) {
				v.resize(cols, rows)
			}
		}
		b.frame.lines = nil
	}
	return changed, nil
}

func (b *statusBar) paintLocked() error {
	return writeAll(b.output, []byte(b.frame.paint(b.view(), int(b.size.Rows), b.footer, b.menu)))
}

func (b *statusBar) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return b.output.Write(p)
	}
	if !b.active {
		n, err := b.output.Write(p)
		b.observePassthrough(p[:n])
		return n, err
	}
	if _, err := b.prepareLocked(); err != nil {
		return 0, err
	}
	// Bound the amount of screen history accumulated between paints even when a
	// caller supplies a complete boot transcript in a single write.
	written := 0
	for len(p) > 0 {
		n := min(4096, len(p))
		if _, err := b.view().Write(p[:n]); err != nil {
			return written, err
		}
		if err := b.paintLocked(); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (b *statusBar) update(text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.active {
		return nil
	}
	changed, err := b.prepareLocked()
	if err != nil {
		return err
	}
	if text == b.text && !changed {
		return nil
	}
	b.text = text
	b.footer = statusCells(text, int(b.size.Columns)-1)
	if changed {
		return b.paintLocked()
	}
	if b.size.Rows < 2 {
		return nil
	}
	var frame strings.Builder
	paintStatusRow(&frame, int(b.size.Rows), b.footer)
	b.view().cursor(&frame)
	if len(b.frame.lines) == int(b.size.Rows) {
		b.frame.lines[len(b.frame.lines)-1] = b.footer
	}
	return writeAll(b.output, []byte(frame.String()))
}

func (b *statusBar) setMenu(menu bool) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.menu == menu || b.closed {
		return nil
	}
	b.menu = menu
	if !b.active {
		return nil
	}
	if _, err := b.prepareLocked(); err != nil {
		return err
	}
	if !menu && b.menuView != nil {
		b.menuView.close()
		b.menuView = nil
	}
	b.frame.lines = nil
	return b.paintLocked()
}

// Track only the native alternate screen and incomplete control sequences during
// opt-out. A Settings change may take ownership at the next normal-screen boundary.
func (b *statusBar) observePassthrough(p []byte) {
	if b.passthrough == nil {
		b.passthrough = ansi.NewParser()
		b.passthrough.SetDataSize(1)
		b.passthrough.SetHandler(ansi.Handler{
			HandleCsi: func(cmd ansi.Cmd, params ansi.Params) {
				set := int(cmd) == ansi.Command('?', 0, 'h')
				if !set && int(cmd) != ansi.Command('?', 0, 'l') {
					return
				}
				for _, p := range params {
					switch p.Param(0) {
					case 47, 1047, 1049:
						b.nativeAlternate = set
					}
				}
			},
			HandleEsc: func(cmd ansi.Cmd) {
				if cmd == 'c' {
					b.nativeAlternate = false
				}
			},
		})
	}
	for _, c := range p {
		b.passthrough.Advance(c)
	}
}

func (b *statusBar) setReviewedEnabled(want bool, previous *bool) error {
	if b == nil {
		return errors.New("status bar requires an interactive ANSI terminal with known dimensions")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || previous != nil && b.active != *previous {
		return errDisplayChanged
	}
	if b.active == want {
		return nil
	}
	if want && (b.nativeAlternate || b.passthrough != nil && b.passthrough.State() != parser.GroundState) {
		return errors.New("wait for the primary screen and a complete display sequence before enabling the status bar")
	}
	b.active = want
	if !want {
		return b.releaseLocked()
	}
	if _, err := b.prepareLocked(); err != nil {
		return err
	}
	return b.paintLocked()
}

func (b *statusBar) enabled() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.active && !b.closed
}

func (b *statusBar) releaseLocked() error {
	if b.device == nil {
		return nil
	}
	changed, err := b.prepareLocked()
	if err == nil && changed {
		err = b.paintLocked()
	}
	var cleanup strings.Builder
	b.frame.syncModes(&cleanup, nil)
	if b.frame.alternate {
		cleanup.WriteString("\x1b[?1049l")
	}
	if b.size.Rows > 1 {
		fmt.Fprintf(&cleanup, "\x1b7\x1b[%d;1H\x1b[0m\x1b[2K\x1b8", b.size.Rows)
	}
	err = errors.Join(err, writeAll(b.output, []byte(cleanup.String())))
	// Restore typing visibility even after a failed screen cleanup.
	err = errors.Join(err, writeAll(b.output, []byte("\x1b[?25h")))
	b.device.close()
	b.device = nil
	if b.menuView != nil {
		b.menuView.close()
		b.menuView = nil
	}
	b.frame = statusFrame{}
	return err
}

// Close releases local screen state and leaves the caller's output open.
func (b *statusBar) Close() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	return errors.Join(b.failure, b.releaseLocked())
}

// runStatusBar polls only public observations, never an input/control/lease API.
// One bounded request at a time avoids queues; cancellation joins before cleanup.
func runStatusBar(ctx context.Context, b *statusBar, read func(context.Context) (string, error), cancelOutput context.CancelFunc) func() {
	if b == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if !b.enabled() {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					continue
				}
			}
			request, stop := context.WithTimeout(ctx, 750*time.Millisecond)
			text, err := read(request)
			stop()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				text = "Control unknown (Host unavailable) | Ctrl+] Menu"
			}
			if err := b.update(text); err != nil {
				b.mu.Lock()
				b.failure = err
				b.mu.Unlock()
				cancelOutput()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
