// Package presentation prepares terminal output for a single attachment.
// Visibility filtering, decoding, prompt timestamps and ANSI highlighting
// operate on the display path only. The caller retains raw Session data and
// owns local terminal capabilities, timing and synchronization.
package presentation

import (
	"bytes"
	"io"
	"regexp"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/muesli/termenv"
)

const maxPendingBytes = 8 * 1024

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
	output        io.Writer
	pending       []byte
	history       []byte // Already displayed prefix, used only for recognition.
	mode          lineMode
	vtPassthrough bool
	vt            ControlState
	theme         theme
}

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
// remote console remains interactive. The following echoed command is forwarded
// unchanged until its newline.
func (r *Renderer) Write(p []byte) (int, error) {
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
		if escape < 0 {
			if err := r.writePlain(p); err != nil {
				return 0, err
			}
			break
		}
		if err := r.writePlain(p[:escape]); err != nil {
			return 0, err
		}
		// Never decorate a partial record immediately preceding a remote escape.
		if err := WriteAll(r.output, r.pending); err != nil {
			return 0, err
		}
		r.resetLine()
		r.vtPassthrough = true
		p = p[escape:]
	}
	return writtenInput, nil
}

// writeVTPassthrough forwards one raw segment while tracking enough VT state
// to resume semantic highlighting only at a safe line boundary. It deliberately
// does not emulate the terminal screen.
func (r *Renderer) writeVTPassthrough(p []byte) (int, error) {
	consumed := len(p)
	resume := false
	for index, value := range p {
		if r.vt.Feed(value) {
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
	if err := WriteAll(r.output, p[:consumed]); err != nil {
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
		if err := WriteAll(r.output, r.pending); err != nil {
			return err
		}
		r.pending = nil
	}
	r.resetLine()
	// Local status output establishes a new prompt presentation boundary.
	r.vt.lineHasText = false
	return nil
}

// Pending reports whether output still needs a release deadline.
func (r *Renderer) Pending() bool { return len(r.pending) != 0 }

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
func (r *Renderer) renderPrompt(line []byte) ([]byte, bool) {
	index := promptPattern.FindSubmatchIndex(line)
	if index == nil {
		if minimalShellPromptPattern.Match(line) {
			return line, true
		}
		return nil, false
	}
	userStart, userEnd := index[2], index[3]
	markerStart, markerEnd := index[8], index[9]
	return r.renderMatches(line, []match{
		{start: userStart, end: userEnd, kind: tokenPromptUser, priority: 1},
		{start: index[4], end: index[5], kind: tokenPromptHost, priority: 1},
		{start: index[6], end: index[7], kind: tokenPromptPath, priority: 1},
		{start: markerStart, end: markerEnd, kind: tokenPromptUser, priority: 1},
	}), true
}

// renderMatches gives higher-priority tokens ownership of their exact byte
// ranges. Lower-priority spans are retained around those ranges, allowing a
// field such as mmcblk0boot1 to keep its field/interface color while each
// embedded number uses the shared numeric color.
func (r *Renderer) renderMatches(line []byte, matches []match) []byte {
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
	selected := make([]match, 0, len(matches))
	for _, candidate := range matches {
		if candidate.start == candidate.end || r.theme.style(candidate.kind) == "" {
			continue
		}
		selected = appendUncovered(selected, candidate)
	}
	sort.Slice(selected, func(left, right int) bool {
		return selected[left].start < selected[right].start
	})

	size := len(line)
	for _, m := range selected {
		size += len(r.theme.style(m.kind)) + len(styleReset)
	}
	rendered := make([]byte, 0, size)
	next := 0
	for _, candidate := range selected {
		rendered = append(rendered, line[next:candidate.start]...)
		rendered = append(rendered, r.theme.style(candidate.kind)...)
		rendered = append(rendered, line[candidate.start:candidate.end]...)
		rendered = append(rendered, styleReset...)
		next = candidate.end
	}
	rendered = append(rendered, line[next:]...)
	return rendered
}

// appendUncovered subtracts ranges already owned by earlier,
// higher-priority matches without discarding the candidate's remaining text.
func appendUncovered(selected []match, candidate match) []match {
	fragments := []match{candidate}
	for _, blocker := range selected {
		// Every surviving fragment is a subset of the original candidate.
		if candidate.end <= blocker.start || blocker.end <= candidate.start {
			continue
		}
		if blocker.start <= candidate.start && blocker.end >= candidate.end {
			return selected
		}
		next := make([]match, 0, len(fragments)+1)
		for _, fragment := range fragments {
			if fragment.end <= blocker.start || blocker.end <= fragment.start {
				next = append(next, fragment)
				continue
			}
			if fragment.start < blocker.start {
				left := fragment
				left.end = blocker.start
				next = append(next, left)
			}
			if blocker.end < fragment.end {
				right := fragment
				right.start = blocker.end
				next = append(next, right)
			}
		}
		fragments = next
		if len(fragments) == 0 {
			break
		}
	}
	return append(selected, fragments...)
}

// WriteAll preserves io.Writer's short-write contract for rendered output.
func WriteAll(output io.Writer, data []byte) error {
	for len(data) > 0 {
		written, err := output.Write(data)
		if written < 0 {
			return io.ErrShortWrite
		}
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

type tokenKind uint8

const (
	tokenError tokenKind = iota
	tokenWarning
	tokenSuccess
	tokenHeading
	tokenField
	tokenAddress
	tokenNumber
	tokenVersion
	tokenTimestamp
	tokenUnit
	tokenString
	tokenInfo
	tokenDebug
	tokenInterface
	tokenDelimiter
	tokenPromptUser
	tokenPromptHost
	tokenPromptPath
)

type theme struct {
	styles map[tokenKind]style
}

func newTheme(profile termenv.Profile) theme {
	numberStyle := colorStyle(profile, "#AF87FF")
	errorStyle := colorStyle(profile, "#FF5F5F")
	return theme{
		styles: map[tokenKind]style{
			tokenError:     errorStyle,
			tokenWarning:   errorStyle,
			tokenSuccess:   colorStyle(profile, "#5FFF87"),
			tokenHeading:   colorStyle(profile, "#CBA94B"),
			tokenField:     colorStyle(profile, "#569CD6"),
			tokenAddress:   numberStyle,
			tokenNumber:    numberStyle,
			tokenVersion:   numberStyle,
			tokenTimestamp: colorStyle(profile, "#87D7AF"),
			tokenUnit:      colorStyle(profile, "#CBA94B"),
			tokenString:    colorStyle(profile, "#CBA94B"),
			tokenInfo:      colorStyle(profile, "#5FD7FF"),
			tokenDebug:     ansiPaletteStyle(profile, 95),
			tokenInterface: colorStyle(profile, "#4EC9B0"),
			tokenDelimiter: delimiterStyle(profile),
			// Keep the original shell-prompt palette while omitting its former SGR 1
			// attribute: red user/marker, cyan host, and bright-blue path.
			tokenPromptUser: ansiPaletteStyle(profile, 31),
			tokenPromptHost: ansiPaletteStyle(profile, 36),
			tokenPromptPath: ansiPaletteStyle(profile, 94),
		},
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

func delimiterStyle(profile termenv.Profile) style {
	if profile == termenv.TrueColor {
		// Keep the user-selected #6DB129 exact. termenv's generic hex
		// conversion rounds this color's blue channel down by one.
		return "\x1b[38;2;109;177;41m"
	}
	return colorStyle(profile, "#6DB129")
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
	kind     tokenKind
	priority int
}

var builtinRules = []rule{
	{regexp.MustCompile(`(?:^|[^[:alnum:]_])('[^'\r\n]*'|"[^"\r\n]*"|“[^”\r\n]*”|‘[^’\r\n]*’)`), 1, tokenString, 160},
	{regexp.MustCompile(`(?:\(|\)|\[|\]|\{|\})`), 0, tokenDelimiter, 150},
	{regexp.MustCompile(`(?i)\b(?:fatal|panic|critical|abort|error|failed|failure|unable|denied|invalid|disabled|unknown)\b`), 0, tokenError, 120},
	{regexp.MustCompile(`(?i)\bcan(?:[ \t]*not|['’]t|[ \t]+n['’]t)(?:[ \t]+open)?\b`), 0, tokenError, 119},
	{regexp.MustCompile(`(?i)\bnot(?:[ \t]+(?:properly|started|done|found|open|ready|available|connected|enabled|mounted|running|configured|valid))?\b`), 0, tokenError, 118},
	{regexp.MustCompile(`(?i)\bno(?:[ \t]+such)?\b`), 0, tokenError, 117},
	{regexp.MustCompile(`(?i)\b(?:warn|warning|timeout|retry|skipped)\b`), 0, tokenWarning, 110},
	{regexp.MustCompile(`(?i)\b(?:ok|ready|success|passed|connected|started|enabled|available|done)\b`), 0, tokenSuccess, 105},
	{regexp.MustCompile(`\b(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[ \t]+[0-9]{1,2}[ \t]+[0-9]{4}[ \t]+-[ \t]+[0-9]{2}:[0-9]{2}:[0-9]{2}(?:[ \t]+[+-][0-9]{4})?\b`), 0, tokenTimestamp, 130},
	{regexp.MustCompile(`\b(?:(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun)[ \t]+)?(?:Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[ \t]+[0-9]{1,2}[ \t]+[0-9]{2}:[0-9]{2}:[0-9]{2}(?:[ \t]+[A-Z]{2,5})?(?:[ \t]+[0-9]{4})?\b`), 0, tokenTimestamp, 130},
	{regexp.MustCompile(`\b[0-9]{4}-[0-9]{2}-[0-9]{2}(?:[ T][0-9]{2}:[0-9]{2}:[0-9]{2}(?:Z|[+-][0-9]{2}:?[0-9]{2})?)?\b`), 0, tokenTimestamp, 129},
	{regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b`), 0, tokenAddress, 95},
	{regexp.MustCompile(`(?i)\b0b[01]+\b`), 0, tokenNumber, 95},
	{regexp.MustCompile(`(?i)\b0o[0-7]+\b`), 0, tokenNumber, 95},
	{regexp.MustCompile(`(?i)\b[0-9]+'[hbod][0-9a-f_xz]+\b`), 0, tokenNumber, 95},
	{regexp.MustCompile(`\b[0-9A-Fa-f]{8,16}\b`), 0, tokenAddress, 92},
	{regexp.MustCompile(`(?i)\bv?[0-9]+(?:\.[0-9]+){1,4}(?:[-+._][[:alnum:]-]+)*\b`), 0, tokenVersion, 90},
	{regexp.MustCompile(`\[[ \t]*[0-9]+(?:\.[0-9]+)?\]`), 0, tokenTimestamp, 88},
	{regexp.MustCompile(`\b[0-9]{2}:[0-9]{2}:[0-9]{2}\b|\b(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun|Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec|UTC)\b|[+-][0-9]{4}\b`), 0, tokenTimestamp, 86},
	{regexp.MustCompile(`(?i)\b(?:spi(?:-nor|flash)?|can|i2c|i2s|uart|serial|tty(?:ps|s)?|mmc(?:blk)?|sdhci|mtd|nand|nor|usb(?:core|hid|-storage)?|ehci|xhci|pcie?|gpio|alsa|ethernet|eth|macb|mdio|rgmii|phy|fpga|dmac?|adma|vdma|jtag|rtc|watchdog|wdt|scsi|sata|net|tcp|udp|ipv[46]|rpc|nfs|cpu|smp|srcu|rcu|gic|l2c|vfp|armv[4-9]|mips|riscv)\b`), 0, tokenInterface, 80},
	{regexp.MustCompile(`(?i)\b(mmcblk|ttyps|ttys|sdhci|serial|pcie|uart|spi|can|i2c|i2s|tty|mmc|mtd|usb|ehci|xhci|pci|gpio|eth|mdio|fpga|dmac|dma|adma|vdma|rtc|cpu|armv)[0-9]`), 1, tokenInterface, 80},
	{regexp.MustCompile(`(?i)[0-9]+(?:\.[0-9]+)?(?:e[+-]?[0-9]+)?`), 0, tokenNumber, 70},
	{regexp.MustCompile(`(?i)\b(?:bytes?|KiB|MiB|GiB|KB|MB|GB|kB/s|MB/s|MHz|GHz|BogoMIPS|ms|ns|us|jiffies|bits?)\b`), 0, tokenUnit, 68},
	// A progress message such as "Rebooting... " is separate from the next field.
	{regexp.MustCompile(`^[ \t]*(?:[[:alpha:]]+\.\.\.[ \t]+)?([[:alpha:]_][[:alnum:]_./ -]{0,30}:)`), 1, tokenField, 60},
	{regexp.MustCompile(`(?i)\b(?:U-Boot|Linux version|Starting kernel|Booting Linux|Booting kernel|Loading Kernel Image|Loading Device Tree|Flattened Device Tree)\b`), 0, tokenHeading, 58},
	{regexp.MustCompile(`\*\*\*`), 0, tokenHeading, 56},
	{regexp.MustCompile(`##`), 0, tokenDelimiter, 56},
	{regexp.MustCompile(`(?i)\b(?:info|notice)\b`), 0, tokenInfo, 40},
	{regexp.MustCompile(`(?i)\b(?:debug|trace)\b`), 0, tokenDebug, 30},
}

var promptPattern = regexp.MustCompile(`^(?:\[[0-9]{2}:[0-9]{2}:[0-9]{2}\][ \t]+)?(?:\([^)\r\n]+\)[ \t]+)?([A-Za-z0-9_.-]+)@([A-Za-z0-9_.-]+):([^ \t\r\n]+)([$#])[ \t]*`)

// Minimal prompts are kept unstyled. Accept a local
// timestamp and already echoed input, but require whitespace before that input
// so ordinary text beginning with a similar marker does not become a prompt.
var minimalShellPromptPattern = regexp.MustCompile(`^(?:\[[0-9]{2}:[0-9]{2}:[0-9]{2}\][ \t]+)?(?:(?:ba)?sh-[0-9]+(?:\.[0-9]+)*[$#]|/[ \t]+#|\[[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+[ \t]+[^ \t\r\n\]]+\][$#])(?:[ \t]+|$)`)

// HasBootloaderPromptPrefix recognizes a plain line starting with "=> " or a
// name followed by "> ", including an already echoed command. Trailing prompt
// whitespace is required so an incomplete marker cannot trigger recognition.
// This is only a presentation heuristic, never evidence of device boot state.
// Timestamp and highlighting renderers share it to avoid buffering each other.
func HasBootloaderPromptPrefix(line []byte) bool {
	return bootloaderPromptPattern.Match(line)
}

var bootloaderPromptPattern = regexp.MustCompile(`^(?:=>|[A-Za-z0-9_.-]+>)[ \t]+`)

var defaultTheme = newTheme(termenv.TrueColor)

var (
	styleError      = defaultTheme.style(tokenError)
	styleWarning    = defaultTheme.style(tokenWarning)
	styleSuccess    = defaultTheme.style(tokenSuccess)
	styleInfo       = defaultTheme.style(tokenInfo)
	styleDebug      = defaultTheme.style(tokenDebug)
	stylePromptUser = defaultTheme.style(tokenPromptUser)
	stylePromptHost = defaultTheme.style(tokenPromptHost)
	stylePromptPath = defaultTheme.style(tokenPromptPath)
)
