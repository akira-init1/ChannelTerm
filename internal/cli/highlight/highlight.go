// Package highlight renders bounded streaming ANSI emphasis for terminal output.
//
// It is deliberately a presentation-only layer. Callers retain the original
// terminal bytes in Session and pass a separate output stream to Renderer. Its
// WinTerm-inspired semantic theme adapts to the local terminal's TrueColor,
// 256-color, or 16-color capability.
package highlight

import (
	"bytes"
	"io"
	"regexp"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/muesli/termenv"
)

const maxPendingBytes = 4 * 1024

const styleReset style = "\x1b[0m"

// Option configures one Renderer.
type Option func(*Renderer)

// WithColorProfile selects the ANSI color capability used for generated
// presentation styles. Callers should select the profile from the local output
// terminal; it does not describe the remote terminal.
func WithColorProfile(profile termenv.Profile) Option {
	return func(renderer *Renderer) {
		renderer.theme = newTheme(profile)
	}
}

// Renderer incrementally renders terminal text to one local output stream.
//
// Renderer is not safe for concurrent use. One attached terminal client must
// own one Renderer and serialize Write and Flush calls around any unrelated
// local status output. ReleasePending must use the same serialization. It never
// modifies the caller's input slice.
type Renderer struct {
	disabled      bool
	output        io.Writer
	pending       []byte
	history       []byte // Already displayed context, never emitted again.
	lineMode      lineMode
	vtPassthrough bool
	vt            ControlState
	theme         theme
}

type lineMode uint8

const (
	lineStart      lineMode = iota
	shellPromptEnd          // No echoed command bytes have been forwarded yet.
	logContinuation
	rawLine
)

// printk timestamps have six fractional digits. Require the closing bracket
// and space before treating text immediately after a prompt as a kernel log.
var kernelLogPrefix = regexp.MustCompile(`^[ \t]*\[[ \t]*[0-9]+\.[0-9]{6}\][ \t]+`)

// A partial signature after an idle prompt gets the same bounded wait as any
// unknown prompt fragment. ReleasePending forwards it raw if typing pauses.
var partialKernelLogPrefix = regexp.MustCompile(`^[ \t]*\[[ \t]*(?:[0-9]+(?:\.(?:[0-9]{0,6}|[0-9]{6}\]))?)?$`)

// New creates a Renderer that writes styled terminal output to output. It uses
// TrueColor unless an Option selects another local color profile.
//
// A nil output discards rendered bytes. It is useful for callers that need to
// exercise parser behavior without a local terminal writer.
func New(output io.Writer, options ...Option) *Renderer {
	if output == nil {
		output = io.Discard
	}
	renderer := &Renderer{output: output, theme: newTheme(termenv.TrueColor)}
	for _, option := range options {
		option(renderer)
	}
	return renderer
}

// Write accepts terminal bytes and forwards complete safe lines with ANSI
// emphasis. Unsafe line controls are forwarded unchanged. Remote escape
// sequences switch presentation to byte-transparent output until their line
// and any persistent SGR or alternate-screen state safely end.
//
// A recognized shell or bootloader prompt is emitted before a newline so the
// remote console remains interactive. A printk record can follow an idle
// shell prompt directly. Otherwise the command echo is forwarded unchanged.
func (r *Renderer) Write(p []byte) (int, error) {
	if r.disabled {
		for _, b := range p {
			r.vt.feed(b)
		}
		if err := writeAll(r.output, p); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	writtenInput := len(p)
	for len(p) > 0 {
		if r.vtPassthrough {
			consumed, err := r.writeVTPassthrough(p)
			if err != nil {
				return 0, err
			}
			p = p[consumed:]
			continue
		}

		escape := bytes.IndexByte(p, '\x1b')
		end := len(p)
		if escape >= 0 {
			end = escape
		}
		if err := r.writePlain(p[:end]); err != nil {
			return 0, err
		}
		if escape < 0 {
			break
		}
		if err := writeAll(r.output, r.pending); err != nil {
			return 0, err
		}
		r.pending = r.pending[:0]
		r.history = r.history[:0]
		r.lineMode = lineStart
		r.vtPassthrough = true
		p = p[escape:]
	}
	return writtenInput, nil
}

// SetEnabled changes local styling while retaining remote parser state. A
// partially styled line or alternate screen remains transparent on resumption.
func (r *Renderer) SetEnabled(enabled bool) error {
	if r.disabled == !enabled {
		return nil
	}
	if err := r.ReleasePending(); err != nil {
		return err
	}
	r.history = r.history[:0]
	r.lineMode = lineStart
	r.disabled = !enabled
	r.vtPassthrough = !r.vt.canResumeHighlighting() || r.vt.lineHasText
	return nil
}

// writeVTPassthrough forwards one raw segment while tracking enough VT state
// to resume semantic highlighting only at a safe line boundary. It deliberately
// does not emulate the terminal screen.
func (r *Renderer) writeVTPassthrough(p []byte) (int, error) {
	consumed := len(p)
	resume := false
	for index, value := range p {
		if r.vt.feed(value) {
			consumed = index + 1
			resume = true
			break
		}
		if value == '\n' && r.vt.canResumeHighlighting() {
			consumed = index + 1
			resume = true
			break
		}
	}
	if err := writeAll(r.output, p[:consumed]); err != nil {
		return 0, err
	}
	if resume {
		r.vtPassthrough = false
	}
	return consumed, nil
}

// Flush writes any incomplete terminal line and ends prompt-echo state.
// Callers invoke it before local status output or orderly disconnect so later
// remote prompts are rendered independently and output remains ordered.
func (r *Renderer) Flush() error {
	if len(r.pending) > 0 {
		// Flush is also used before local ChannelTerm status output. An incomplete
		// remote line cannot be classified safely because more bytes may follow, so
		// preserve it rather than injecting styles into a partial terminal record.
		if err := writeAll(r.output, r.pending); err != nil {
			return err
		}
		r.pending = r.pending[:0]
	}
	r.history = r.history[:0]
	r.lineMode = lineStart
	// Local status output establishes a new prompt presentation boundary.
	r.vt.lineHasText = false
	return nil
}

// drain emits complete lines and recognized no-newline console prompts while
// keeping a bounded suffix for output that arrives in arbitrary read chunks.
func (r *Renderer) drain() error {
	for len(r.pending) > 0 {
		if r.lineMode == lineStart && r.pending[0] == '\r' {
			// Some serial consoles send LF then CR. Forward the carriage
			// return at the start of the new line before matching its text.
			// A CR after text still takes the raw cursor-editing path below.
			text := bytes.TrimLeft(r.pending, "\r")
			if err := writeAll(r.output, r.pending[:len(r.pending)-len(text)]); err != nil {
				return err
			}
			r.pending = text
			continue
		}
		line := r.pending
		newline := bytes.IndexByte(line, '\n')
		if newline >= 0 {
			line = line[:newline+1]
		} else if (r.lineMode == lineStart || r.lineMode == logContinuation) && line[len(line)-1] == '\r' {
			// A serial read can end between CR and LF.
			return nil
		}
		if r.lineMode != rawLine && r.unsafeText(line) {
			r.lineMode = rawLine
		}
		if r.lineMode == lineStart {
			// A lone marker may still become a heading such as "## Boot".
			// The idle deadline resolves a genuinely bare prompt.
			switch string(line) {
			case "#", "$", ">", "...", "===", ">>>":
				return nil
			}
			// Include the next real byte when available so a regexp cannot
			// mistake the probe boundary for the end of a prompt.
			prompt := line[:min(len(line), maxPromptPrefix+1)]
			bounded := len(line) >= maxPromptPrefix
			if hasInteractivePrompt(prompt, bounded) {
				r.lineMode = rawLine
			} else if rendered, n := r.renderPrompt(prompt); n > 0 && confirmedPromptEnd(prompt, n, bounded) {
				if err := writeAll(r.output, rendered); err != nil {
					return err
				}
				r.pending = r.pending[n:]
				line = line[n:]
				r.lineMode = shellPromptEnd
			}
		}
		if r.lineMode == shellPromptEnd {
			if kernelLogPrefix.Match(line) {
				r.lineMode = logContinuation
			} else if newline < 0 && partialKernelLogPrefix.Match(line) {
				return nil
			} else if len(bytes.Trim(line, " \t")) > 0 {
				r.lineMode = rawLine
			}
		}
		data := line
		if r.lineMode == lineStart || r.lineMode == logContinuation {
			if newline < 0 {
				return nil
			}
			data = r.renderWindow(line, false)
		}
		if err := writeAll(r.output, data); err != nil {
			return err
		}
		r.pending = r.pending[len(line):]
		if newline >= 0 {
			r.history = r.history[:0]
			r.lineMode = lineStart
		}
	}
	r.pending = nil
	return nil
}

func splitLineEnding(line []byte) ([]byte, []byte) {
	if bytes.HasSuffix(line, []byte("\n")) {
		start := len(line) - 1
		// Serial console output may acquire more than one CR during newline
		// translation. Keep the entire ending intact and outside prompt matching.
		for start > 0 && line[start-1] == '\r' {
			start--
		}
		return line[:start], line[start:]
	}
	return line, nil
}

// containsScreenControl identifies bytes whose presentation cannot be safely
// reconstructed by a line-oriented renderer. Tab, newline, and CR runs directly
// before LF are retained; carriage returns within text still force raw output.
func containsScreenControl(data []byte) bool {
	// Ignore only a potentially valid, incomplete trailing rune. A later LF
	// makes a truncated character inside a record unambiguously invalid.
	end := len(data)
	if end > 0 && data[end-1] >= utf8.RuneSelf {
		start := end - 1
		for start > 0 && end-start < utf8.UTFMax && !utf8.RuneStart(data[start]) {
			start--
		}
		if !utf8.FullRune(data[start:]) {
			end = start
		}
	}
	if !utf8.Valid(data[:end]) {
		return true
	}
	for index := 0; index < len(data); index++ {
		value := data[index]
		if value == '\t' || value == '\n' {
			continue
		}
		if value == '\r' {
			for index+1 < len(data) && data[index+1] == '\r' {
				index++
			}
			if index+1 < len(data) && data[index+1] == '\n' {
				continue
			}
			return true
		}
		if value < 0x20 || value == 0x7f {
			return true
		}
	}
	return false
}

// renderPrompt styles user@host prompts and forwards minimal shell prompts raw.
// Both forms must end line buffering so subsequent key echo is visible before
// Enter. The styled path uses bright blue for contrast on dark backgrounds.
func (r *Renderer) renderPrompt(line []byte) ([]byte, int) {
	content, _ := splitLineEnding(line)
	index := promptPattern.FindSubmatchIndex(content)
	if index == nil {
		if prefix := minimalShellPromptPattern.Find(content); prefix != nil {
			return prefix, len(prefix)
		}
		return nil, 0
	}
	userStart, userEnd := index[2], index[3]
	markerStart, markerEnd := index[8], index[9]
	return renderMatches(line[:index[1]], []match{
		{start: userStart, end: userEnd, style: r.theme.promptUser, priority: 1},
		{start: index[4], end: index[5], style: r.theme.promptHost, priority: 1},
		{start: index[6], end: index[7], style: r.theme.promptPath, priority: 1},
		{start: markerStart, end: markerEnd, style: r.theme.promptUser, priority: 1},
	}), index[1]
}

// renderMatches gives higher-priority tokens ownership of their exact byte
// ranges. Lower-priority spans are retained around those ranges, allowing a
// field such as mmcblk0boot1 to keep its field/interface color while each
// embedded number uses the shared numeric color.
func renderMatches(line []byte, matches []match) []byte {
	if len(matches) == 0 {
		return line
	}
	sort.Slice(matches, func(left, right int) bool {
		if matches[left].priority != matches[right].priority {
			return matches[left].priority > matches[right].priority
		}
		if matches[left].start != matches[right].start {
			return matches[left].start < matches[right].start
		}
		return matches[left].end > matches[right].end
	})
	// Each byte belongs to the first (highest-priority) match covering it.
	// Adjacent captures stay distinct even when they have the same color.
	owners := make([]int, len(line))
	for i, m := range matches {
		if m.style == "" {
			continue
		}
		for pos := m.start; pos < m.end; pos++ {
			if owners[pos] == 0 {
				owners[pos] = i + 1
			}
		}
	}
	rendered := make([]byte, 0, len(line)+len(matches)*12)
	for start := 0; start < len(line); {
		owner := owners[start]
		end := start + 1
		for end < len(line) && owners[end] == owner {
			end++
		}
		if owner != 0 {
			rendered = append(rendered, matches[owner-1].style...)
		}
		rendered = append(rendered, line[start:end]...)
		if owner != 0 {
			rendered = append(rendered, styleReset...)
		}
		start = end
	}
	return rendered
}

// writeAll preserves io.Writer's short-write contract for rendered output.
func writeAll(output io.Writer, data []byte) error {
	for len(data) > 0 {
		written, err := output.Write(data)
		if written > len(data) {
			written = len(data)
		}
		data = data[written:]
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

type style string

type tokenKind string

const (
	tokenError     tokenKind = "error"
	tokenWarning   tokenKind = "warning"
	tokenSuccess   tokenKind = "success"
	tokenHeading   tokenKind = "heading"
	tokenField     tokenKind = "field"
	tokenAddress   tokenKind = "address"
	tokenNumber    tokenKind = "number"
	tokenVersion   tokenKind = "version"
	tokenTimestamp tokenKind = "timestamp"
	tokenUnit      tokenKind = "unit"
	tokenString    tokenKind = "string"
	tokenInfo      tokenKind = "info"
	tokenDebug     tokenKind = "debug"
	tokenInterface tokenKind = "interface"
	tokenDelimiter tokenKind = "delimiter"
)

type theme struct {
	styles     map[tokenKind]style
	promptUser style
	promptHost style
	promptPath style
}

func newTheme(profile termenv.Profile) theme {
	styles := make(map[tokenKind]style, len(defaults.Palette))
	for kind, color := range defaults.Palette {
		styles[tokenKind(kind)] = color.render(profile)
	}
	return theme{
		styles:     styles,
		promptUser: styles["promptUser"],
		promptHost: styles["promptHost"],
		promptPath: styles["promptPath"],
	}
}

func (t theme) style(kind tokenKind) style {
	return t.styles[kind]
}

func colorStyle(profile termenv.Profile, hex string) style {
	color := profile.Color(hex)
	if color == nil {
		return ""
	}
	sequence := color.Sequence(false)
	if sequence == "" {
		return ""
	}
	return style("\x1b[" + sequence + "m")
}

func ansiPaletteStyle(profile termenv.Profile, code int) style {
	if profile == termenv.Ascii {
		return ""
	}
	return style("\x1b[" + strconv.Itoa(code) + "m")
}

type rule struct {
	pattern  *regexp.Regexp
	group    int
	kind     tokenKind
	priority int
}

type match struct {
	start    int
	end      int
	style    style
	priority int
}

var builtinRules = compileRules(defaults)

var promptPattern = regexp.MustCompile(defaults.Prompts["promptPattern"])

// Minimal prompts end buffering but stay unstyled, including any echoed input.
var minimalShellPromptPattern = regexp.MustCompile(defaults.Prompts["minimalShellPromptPattern"])

// HasBootloaderPromptPrefix recognizes a plain line starting with "=> " or a
// name followed by "> ", including an already echoed command. Trailing prompt
// whitespace is required so an incomplete marker cannot trigger recognition.
// This is only a presentation heuristic, never evidence of device boot state.
// Timestamp and highlighting renderers share it to avoid buffering each other.
func HasBootloaderPromptPrefix(line []byte) bool {
	return bootloaderPromptPattern.Match(line)
}

var bootloaderPromptPattern = regexp.MustCompile(defaults.Prompts["bootloaderPromptPattern"])

var defaultTheme = newTheme(termenv.TrueColor)

var (
	styleError      = defaultTheme.style(tokenError)
	styleWarning    = defaultTheme.style(tokenWarning)
	styleSuccess    = defaultTheme.style(tokenSuccess)
	styleInfo       = defaultTheme.style(tokenInfo)
	styleDebug      = defaultTheme.style(tokenDebug)
	stylePromptUser = defaultTheme.promptUser
	stylePromptHost = defaultTheme.promptHost
	stylePromptPath = defaultTheme.promptPath
)
