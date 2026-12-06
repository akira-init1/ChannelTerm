package command

import (
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/rivo/uniseg"
	"golang.org/x/term"
)

// A region starts on a fresh line. Only page frames and the local editor's
// echoes may be erased. An ordinary write (receipt, warning, or another
// attachment writer) ends ownership before any new cursor movement.
type matrixRegion struct {
	out                  io.Writer
	screen               *terminalPresentation
	generation           uint64
	measure              func() (terminalinput.Size, error)
	size                 terminalinput.Size
	lines, column        int
	owned, inline, color bool
}

func newMatrixRegion(file *os.File, out io.Writer, path string, screen *terminalPresentation) *matrixRegion {
	termName := os.Getenv("TERM")
	if file == nil || !term.IsTerminal(int(file.Fd())) || termName == "dumb" || runtime.GOOS != "windows" && termName == "" || !enableANSIOutput(file) {
		return nil
	}
	if path == "" {
		path, _ = config.DefaultPath()
	}
	d, err := config.ReadDefaults(path)
	measure := func() (terminalinput.Size, error) {
		size, err := terminalinput.ReadSize(file)
		if err == nil && screen != nil && screen.bar != nil && screen.bar.enabled() && size.Rows > 1 {
			size.Rows--
		}
		return size, err
	}
	return &matrixRegion{out: out, screen: screen, measure: measure, inline: err == nil && (d.CLI.MenuRefresh == nil || *d.CLI.MenuRefresh == "inline"), color: os.Getenv("NO_COLOR") == ""}
}

// With an attachment, compare and write under its presentation lock. A notice
// delivered by another goroutine between prompts makes the old anchor unusable.
func (r *matrixRegion) output(build func() string) error {
	if r.screen == nil {
		_, err := io.WriteString(r.out, build())
		if err != nil {
			r.owned = false
		}
		return err
	}
	p := r.screen
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.timestamps.Flush(); err != nil {
		return err
	}
	if p.generation != r.generation {
		r.owned = false
	}
	data := build()
	err := p.writePlain([]byte(strings.ReplaceAll(strings.ReplaceAll(data, "\r\n", "\n"), "\n", "\r\n")))
	r.generation = p.generation
	if err != nil {
		r.owned = false
	}
	return err
}

func (r *matrixRegion) frame(body string) error {
	return r.output(func() string {
		size, err := r.measure()
		valid := err == nil && size.Columns > 1 && size.Rows > 1
		var result strings.Builder
		if r.owned && valid && r.size == size && r.lines < int(size.Rows) {
			// Each previous line was proven to fit; never erase a row below the
			// cursor or jump to a saved absolute coordinate.
			result.WriteString("\r")
			for i := 0; i < r.lines; i++ {
				result.WriteString("\x1b[1A\x1b[2K")
			}
		} else {
			result.WriteString("\r\n")
		}
		r.size, r.lines, r.column, r.owned = size, 0, 0, valid && r.inline
		for _, line := range strings.SplitAfter(body, "\n") {
			if line == "" {
				continue
			}
			s := strings.TrimSuffix(line, "\n")
			// Reserve the last column to avoid terminal-specific delayed wrapping.
			// Explicit breaks keep each grapheme cluster on one physical line.
			if strings.ContainsAny(s, "\t\r\x1b") {
				s = interactive.CellText(s)
				r.owned = false
			}
			if valid && r.inline && uniseg.StringWidth(s) >= int(size.Columns) {
				clusters := uniseg.NewGraphemes(s)
				var part strings.Builder
				used := 0
				for clusters.Next() {
					cells := clusters.Width()
					if cells >= int(size.Columns) {
						r.owned = false
					}
					if used > 0 && used+cells >= int(size.Columns) {
						result.WriteString(r.style(part.String()))
						result.WriteByte('\n')
						r.lines++
						part.Reset()
						used = 0
					}
					part.WriteString(clusters.Str())
					used += cells
				}
				result.WriteString(r.style(part.String()))
			} else {
				result.WriteString(r.style(s))
			}
			if strings.HasSuffix(line, "\n") {
				r.lines++
				result.WriteByte('\n')
			}
		}
		if r.lines >= int(size.Rows) {
			r.owned = false
		}
		return result.String()
	})
}

func (r *matrixRegion) style(line string) string {
	if !r.color {
		return line
	}
	if strings.HasPrefix(line, "[ChannelTerm]") || strings.HasPrefix(line, "ChannelTerm") && strings.HasSuffix(line, "> ") {
		return "\x1b[1;36m" + line + "\x1b[0m"
	}
	// Match complete status cells so names and arbitrary values keep their text.
	var b strings.Builder
	for i, word := range strings.Split(line, " ") {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch word {
		case "ON", "Online", "Open", "Connected", "Verified":
			word = "\x1b[32m" + word + "\x1b[0m"
		case "Offline", "Warning", "Pending", "Unknown":
			word = "\x1b[33m" + word + "\x1b[0m"
		case "Blocked", "ERROR:":
			word = "\x1b[31m" + word + "\x1b[0m"
		}
		b.WriteString(word)
	}
	return b.String()
}

// Ordinary output commits the current menu to history.
func (r *matrixRegion) Write(p []byte) (int, error) {
	err := r.output(func() string {
		r.owned = false
		s := string(p)
		if r.color && strings.HasPrefix(s, "[ChannelTerm] ERROR:") {
			return "\x1b[31m" + strings.TrimSuffix(s, "\n") + "\x1b[0m\n"
		}
		return s
	})
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

// echo accounts only for a short, single-line command. Edited, pasted or
// multibyte input still works, and conservatively releases the old frame.
type matrixEcho struct{ r *matrixRegion }

func (w matrixEcho) Write(p []byte) (int, error) {
	r := w.r
	err := r.output(func() string {
		s := string(p)
		if s == "\r\n" {
			r.lines++
			r.column = 0
			return s
		}
		for _, v := range p {
			if v < 32 || v > 126 {
				r.owned = false
			}
		}
		r.column += len(p)
		if r.column >= int(r.size.Columns) {
			r.owned = false
		}
		return r.style(s)
	})
	if err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c matrixConsole) frame(body string) error {
	// A child frame replaces the parent menu even when the child is later
	// cancelled. Restore that menu independently of any saved changes.
	if c.review != nil {
		c.review.shown = true
	}
	if c.region != nil {
		return c.region.frame(body)
	}
	_, err := io.WriteString(c.out, body)
	return err
}

// terminalOutput transfers the display to a command that requires the original
// file descriptor (raw mode, window size or a new attachment).
func (c matrixConsole) terminalOutput() io.Writer {
	if c.review != nil {
		c.review.shown = true
	}
	if c.region != nil {
		c.region.owned = false
		return c.region.out
	}
	return c.out
}
