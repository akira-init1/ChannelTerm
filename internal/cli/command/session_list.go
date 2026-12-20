package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"golang.org/x/term"
)

const (
	enterListScreen = "\x1b[?1049h\x1b[?25l\x1b[?2004h"
	leaveListScreen = "\x1b[?2004l\x1b[0m\x1b[?25h\x1b[?1049l"
)

// Redraw only within the visible area. Labels, targets and errors are external
// data and must never inject terminal control sequences into the action list.
func drawListScreen(out *os.File, lines []string) error {
	size, err := terminalinput.ReadSize(out)
	if err != nil {
		return err
	}
	var buf strings.Builder
	buf.WriteString("\x1b[H")
	for i, line := range lines[:min(len(lines), int(size.Rows))] {
		if i > 0 {
			buf.WriteString("\r\n")
		}
		buf.WriteString("\x1b[2K")
		if line != "" {
			if os.Getenv("NO_COLOR") == "" {
				switch {
				case i == 0:
					buf.WriteString("\x1b[1;96m")
				case strings.HasPrefix(line, "> "):
					buf.WriteString("\x1b[7m")
				case strings.HasPrefix(line, "[y]"):
					buf.WriteString("\x1b[93m")
				}
			}
			buf.WriteString(clippedMenuLine(overviewValue(line), int(size.Columns)-1))
			buf.WriteString("\x1b[0m")
		}
	}
	buf.WriteString("\x1b[J")
	_, err = io.WriteString(out, buf.String())
	return err
}

func watchHost(ctx context.Context, endpoint string, out io.Writer) (err error) {
	file := connectionTerminal(out)
	if file == nil {
		return errors.New("--watch requires a terminal")
	}
	defer func() { _, e := io.WriteString(file, leaveListScreen); err = errors.Join(err, e) }()
	if _, err = io.WriteString(file, enterListScreen); err != nil {
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		view, e := inspectHost(ctx, endpoint)
		if ctx.Err() != nil {
			return nil
		}
		if e != nil {
			if hostConnectionRefused(e) {
				return fmt.Errorf("no Host listening at %s", endpoint)
			}
			return e
		}
		var buf bytes.Buffer
		if err = printHostReports(&buf, []hostView{view}, false); err != nil {
			return err
		}
		lines := append([]string{"ChannelTerm   Host status    Ctrl+C to exit", ""}, strings.Split(buf.String(), "\n")...)
		if err = drawListScreen(file, lines); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

type sessionList struct {
	view     hostView
	selected int
	confirm  bool
	notice   string
}

// Keep the one-line notice specific to the terminal user. Only the Agent
// needs instructions for reloading shared stdio.
func sessionListErrorNotice(err error) string {
	if errors.Is(err, incompatibleHostError{}) {
		return "Upgrade and restart Host after sessions end."
	}
	return err.Error()
}

// Preserve identity across refreshes. Never let a replacement row, Host or
// renamed device inherit an outstanding close confirmation.
func (m *sessionList) refresh(view hostView, filter map[string]bool) {
	var old hostSession
	if m.selected < len(m.view.Sessions) {
		old = m.view.Sessions[m.selected]
	}
	rows := make([]hostSession, 0, len(view.Sessions))
	m.selected = 0
	matched := false
	for _, item := range view.Sessions {
		if len(filter) > 0 && !filter[item.Metadata.Transport] {
			continue
		}
		if item.ID == old.ID && m.view.Record == view.Record {
			m.selected = len(rows)
			matched = item == old
		}
		rows = append(rows, item)
	}
	if !matched {
		m.confirm = false
	}
	view.Sessions = rows
	m.view = view
}

func (m *sessionList) lines(rows int) []string {
	v := m.view
	lines := []string{fmt.Sprintf("ChannelTerm   %s   PID %d", v.Record.endpoint(), v.Record.PID),
		"  SESSION    TERMS  KEEP   TARGET / LABEL"}
	capacity := max(1, rows-6)
	first := max(0, m.selected-capacity+1)
	for i := first; i < min(len(v.Sessions), first+capacity); i++ {
		item := v.Sessions[i]
		mark := " "
		if i == m.selected {
			mark = ">"
		}
		state := "    -    - "
		if v.Runtime != nil {
			if u, ok := v.Runtime.Usage[item.ID]; ok {
				state = fmt.Sprintf("%5d  %-4s", u.Terminals, onOff(u.Kept))
			}
		}
		lines = append(lines, fmt.Sprintf("%s %-9s  %s  %s  %s", mark, item.Metadata.Reference, state, item.Metadata.Endpoint, item.Metadata.Label))
	}
	if len(v.Sessions) == 0 {
		lines = append(lines, "  No matching Sessions")
	}
	notice := m.notice
	if notice == "" && len(v.Sessions) > 0 && v.Runtime != nil {
		selected := v.Sessions[m.selected]
		if usage, ok := v.Runtime.Usage[selected.ID]; ok {
			notice = fmt.Sprintf("%d/%d   %s   %s", m.selected+1, len(v.Sessions), selected.Metadata.Reference, usage.summary())
		}
	}
	lines = append(lines, "", notice)
	if m.confirm {
		return append(lines, "[y] Close for all clients   [n] Cancel", v.Sessions[m.selected].description())
	}
	return append(lines, "[Up/Down] Select    [Enter] Attach    [k] Keep", "[x] Close    [r] Refresh    [q] Quit")
}

type listKey struct {
	value byte
	at    time.Time
}

// The terminal has a single raw reader for the entire manager lifetime.
// Before returning to the list, cancel and join any blocked attachment read.
// This prevents the old attachment from swallowing the next menu key.
type listAttachmentInput struct {
	mu   sync.Mutex
	ctx  context.Context
	keys <-chan listKey
}

func (r *listAttachmentInput) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	if r.ctx.Err() != nil {
		return 0, io.EOF
	}
	select {
	case <-r.ctx.Done():
		return 0, io.EOF
	case k, ok := <-r.keys:
		if !ok {
			return 0, io.EOF
		}
		p[0] = k.value
		return 1, nil
	}
}

// Return the alternate screen to the terminal before attaching. The local
// Ctrl+] overlay and remote full-screen applications may use it themselves.
func attachFromList(ctx context.Context, keys <-chan listKey, out *os.File, v hostView, id string) error {
	if _, err := io.WriteString(out, leaveListScreen); err != nil {
		return err
	}
	child, cancel := context.WithCancel(ctx)
	reader := &listAttachmentInput{ctx: child, keys: keys}
	factory := func(ctx context.Context, endpoint, id string) (attachSession, error) {
		token, err := loadHTTPAuthToken()
		if err != nil {
			return nil, err
		}
		remote, host, err := connectPinnedMCP(ctx, endpoint, token, v.Record.Instance)
		if err != nil {
			return nil, err
		}
		return (&mcpAttachSession{client: remote, host: host}).attach(ctx, id)
	}
	err := runAttachSession(child, []string{id, "--endpoint", v.Record.endpoint()}, reader, out, factory)
	cancel()
	reader.mu.Lock()
	reader.mu.Unlock()
	_, e := io.WriteString(out, enterListScreen)
	return errors.Join(err, e)
}

func runSessionList(ctx context.Context, endpoint string, filter map[string]bool, input io.Reader, output io.Writer) (err error) {
	file, ok := input.(*os.File)
	out := connectionTerminal(output)
	if !ok || !term.IsTerminal(int(file.Fd())) || out == nil {
		return errors.New("list -i requires terminal input and output")
	}
	view, err := inspectHost(ctx, endpoint)
	if err != nil {
		return fmt.Errorf("inspect local Host: %w", err)
	}
	_, restore, err := terminalinput.MakeRaw(file)
	if err != nil {
		return err
	}
	defer func() {
		_, e := io.WriteString(out, leaveListScreen)
		err = errors.Join(err, e, restore())
	}()
	if _, err = io.WriteString(out, enterListScreen); err != nil {
		return err
	}
	readCtx, stop := context.WithCancel(ctx)
	keys := make(chan listKey)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(keys)
		next := terminalinput.RawByteReader(readCtx, file)
		for {
			b, e := next()
			if e != nil {
				return
			}
			select {
			case keys <- listKey{b, time.Now()}:
			case <-readCtx.Done():
				return
			}
		}
	}()
	defer func() { stop(); <-done }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	parser := interactive.MenuInput{Page: interactive.MenuSessions}
	var m sessionList
	m.refresh(view, filter)
	var reviewed time.Time
	var expectExit bool
	for {
		size, e := terminalinput.ReadSize(out)
		if e != nil {
			return e
		}
		small := size.Columns < 48 || size.Rows < 8
		lines := m.lines(int(size.Rows))
		if small {
			m.confirm = false
			lines = []string{"Expand to 48x8 or press q"}
		}
		if err = drawListScreen(out, lines); err != nil {
			return err
		}
		if m.confirm && reviewed.IsZero() {
			reviewed = time.Now()
		}
		if !m.confirm {
			reviewed = time.Time{}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		case k, ok := <-keys:
			if !ok {
				return nil
			}
			action := parser.Key(k.value)
			if action == 'q' || action == 3 {
				return nil
			}
			if small || action == 0 {
				continue
			}
			m.notice = ""
			if m.confirm {
				m.confirm = false
				if action != 'y' || !k.at.After(reviewed) {
					continue
				}
				action = 'X'
			}
			switch action {
			case 'A':
				m.selected = max(0, m.selected-1)
				continue
			case 'B':
				m.selected = max(0, min(len(m.view.Sessions)-1, m.selected+1))
				continue
			case 'r':
			default:
				if len(m.view.Sessions) == 0 {
					continue
				}
				s := m.view.Sessions[m.selected]
				expectExit = false
				switch action {
				case 'x':
					m.confirm = true
					continue
				case 'X':
					e = changeSession(ctx, m.view, s.ID, "close")
				case 'k':
					if m.view.Runtime == nil || m.view.Runtime.Usage == nil {
						m.notice = "Update the Host to enable Keep"
						continue
					}
					verb := "keep"
					if m.view.Runtime.Usage[s.ID].Kept {
						verb = "unkeep"
					}
					e = changeSession(ctx, m.view, s.ID, verb)
				case '\r', '\n':
					e = attachFromList(ctx, keys, out, m.view, s.ID)
				default:
					continue
				}
				if e != nil {
					m.notice = sessionListErrorNotice(e)
				} else if len(view.Sessions) == 1 && view.Runtime.immediate() {
					// A successful final close, unkeep or detach can retire the
					// endpoint before the next refresh, even from inside attach.
					expectExit = action != 'k' || view.Runtime.Usage[s.ID].Kept
				}
			}
		}
		view, err = inspectHost(ctx, endpoint)
		if expectExit && err != nil && ctx.Err() == nil {
			// A connection accepted just before shutdown can return EOF.
			// Require a refused connection, not an authentication failure.
			if !hostConnectionRefused(err) {
				view, err = inspectHost(ctx, endpoint)
			}
			if hostConnectionRefused(err) {
				return nil
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return fmt.Errorf("Host unavailable: %w", err)
		}
		if view.Record != m.view.Record {
			return errors.New("Host replaced; reopen list -i")
		}
		if expectExit {
			if len(view.Sessions) == 0 {
				return nil
			}
			if len(view.Sessions) > 1 || !view.Runtime.immediate() || view.Runtime.KeepDetached || view.Runtime.Usage[view.Sessions[0].ID].Kept {
				expectExit = false
			}
		}
		m.refresh(view, filter)
	}
}
