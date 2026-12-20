package command

import (
	"io"
	"os"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/presentation"
	"github.com/muesli/termenv"
	"golang.org/x/term"
)

// resolveHighlightRenderer enables local ANSI processing and chooses whether
// one CLI terminal consumer receives presentation-only semantic styling. It
// never changes Session or MCP output. Remote ANSI remains usable when local
// semantic highlighting is disabled.
func resolveHighlightRenderer(enabled bool, output io.Writer) *presentation.Renderer {
	terminal := output
	if display, ok := output.(*connectionDisplay); ok {
		terminal = display.terminal
	}
	if file, ok := terminal.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		if !enableANSIOutput(file) {
			return nil
		}
	}
	if !enabled {
		return nil
	}
	profile := termenv.NewOutput(terminal).EnvColorProfile()
	if profile == termenv.Ascii {
		return nil
	}
	return presentation.New(output, presentation.WithColorProfile(profile))
}

// terminalOutput wires the per-attachment presentation state to the local
// display. The caller serializes output, menu changes and timed releases with
// outputMu. Only the input dispatcher encodes keystrokes or changes encoding.
type terminalOutput struct {
	prompts     *presentation.Timestamps
	highlighter *presentation.Renderer
	codec       presentation.Codec
	deadline    presentationDeadline
	wake        chan struct{}
}

func newTerminalOutput(out io.Writer, hi *presentation.Renderer, lines *presentationLineState, now func() time.Time) *terminalOutput {
	var flush func() error
	if hi != nil {
		flush = hi.Flush
	}
	write := func(data []byte) error {
		if hi != nil {
			if _, err := hi.Write(data); err != nil {
				return err
			}
		} else if err := writeAll(out, data); err != nil {
			return err
		}
		if lines != nil {
			lines.observe(data)
		}
		return nil
	}
	stream := &terminalOutput{
		highlighter: hi,
		prompts:     presentation.NewTimestamps(write, flush, now),
	}
	// Redirected output bypasses transcoding, even for a named profile.
	if display, ok := out.(*connectionDisplay); ok {
		item := findEncoding(display.info.encoding)
		if item == nil {
			item = &terminalEncodings[0]
		}
		stream.codec = presentation.NewCodec(item)
	}
	return stream
}

// Write receives only visible device bytes. Local notices bypass this path.
func (s *terminalOutput) Write(data []byte) error {
	decoded, err := s.codec.Decode(data, false)
	if err != nil || len(decoded) == 0 {
		return err
	}
	if err := s.prompts.Write(decoded); err != nil {
		return err
	}
	s.schedule(decoded)
	return nil
}

// Flush orders a local status message after pending terminal text. The codec
// retains any partial character until more device bytes arrive.
func (s *terminalOutput) Flush() error {
	s.deadline = presentationDeadline{}
	return s.prompts.Flush()
}

// Finish drains the old decoder before switching encodings or disconnecting.
func (s *terminalOutput) Finish() error {
	data, err := s.codec.Decode(nil, true)
	if err != nil {
		return err
	}
	if len(data) > 0 {
		if err := s.prompts.Write(data); err != nil {
			return err
		}
	}
	return s.Flush()
}

// Toggle flushes the previous prompt before changing timestamp settings.
func (s *terminalOutput) Toggle() (bool, error) {
	s.deadline = presentationDeadline{}
	return s.prompts.Toggle()
}
