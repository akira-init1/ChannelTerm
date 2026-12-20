package presentation

import (
	"bytes"
	"regexp"
	"unicode/utf8"
)

// Keep only lookbehind for a continuation, never a second output queue.
const maxHistoryBytes = 128

// The timer controls when bytes become visible. Only a line boundary, local
// flush or terminal control resets a recognized log, however long it pauses.
type lineMode uint8

const (
	lineStart lineMode = iota
	lineProbe          // A short, inconclusive prefix has already been emitted.
	lineLog            // Later independent tokens can still be styled.
	lineRaw            // An interactive prompt, echo or unsafe control owns this line.
)

const bootField = `(?:cpu|board|model|dram|ram|mmc|nand|flash|net|i2c|usb|mdio|ethernet|eth\d+|init):`

// These are display hints, never evidence that a device is ready for input.
var logPrefix = regexp.MustCompile(`(?i)^[ \t]*(?:` +
	`\[[ \t]*[0-9]|rebooting\.\.\.|(?:error|warning|failed|panic|u-boot|linux version)\b|` +
	bootField + `|(?:starting|stopping|booting|loading|reading|writing|checking|mounting|unmounting|` +
	`remounting|uncompressing|decompressing|initializing|waiting for|running init|verifying|` +
	`setting up|generating|configuring|bringing up|saving environment|running local)[ \t]+|` +
	`(?:eth\d+|lo)[ \t]+link |[0-9]+: [[:alnum:]_.-]+: |link/|inet6?[ \t]|` +
	`(?:rx|tx)[ \t]+(?:bytes|packets)|(?:up|down)[ \t]+(?:broadcast|loopback)|(?:collisions|interrupt):)`)

var completeBootField = regexp.MustCompile(`(?i)^[ \t]*` + bootField + `$`)
var promptSuffix = regexp.MustCompile(`(?i)(?:\?|\[y/n\]|\(y/n\)|password:|login:)[ \t]*$`)

// writePlain inspects incoming bytes for line and prompt boundaries. Avoid
// rechecking the entire buffered log on every short serial read.
func (r *Renderer) writePlain(data []byte) error {
	for len(data) > 0 {
		n := min(len(data), maxPendingBytes-len(r.pending))
		if lf := bytes.IndexByte(data[:n], '\n'); lf >= 0 {
			n = lf + 1
		}
		chunk := data[:n]
		data = data[n:]
		control := false
		for _, b := range chunk {
			r.vt.Feed(b)
			if b < ' ' && b != '\t' && b != '\r' && b != '\n' || b == 0x7f {
				control = true
			}
		}
		complete := chunk[n-1] == '\n'
		// LF CR is common during boot. A reset at column zero belongs to
		// neither the next log nor its deadline. Preserve it even in isolation.
		if r.mode == lineStart && len(r.pending) == 0 && chunk[0] == '\r' {
			text := bytes.TrimLeft(chunk, "\r")
			if err := WriteAll(r.output, chunk[:len(chunk)-len(text)]); err != nil {
				return err
			}
			chunk = text
			if len(chunk) == 0 {
				continue
			}
		}
		if r.mode == lineProbe {
			r.classifyPrefix(chunk)
		}
		if r.mode == lineRaw || r.mode == lineProbe {
			if err := WriteAll(r.output, chunk); err != nil {
				return err
			}
			if complete {
				r.resetLine()
			}
			continue
		}
		r.pending = append(r.pending, chunk...)
		// A split U-Boot prompt can initially look like a banner.
		if r.mode == lineLog && bytes.IndexByte(chunk, '>') >= 0 && HasInteractivePromptPrefix(append(r.history, r.pending...)) {
			if err := r.passthrough(); err != nil {
				return err
			}
			if complete {
				r.resetLine()
			}
			continue
		}
		switch {
		case complete:
			err := r.writeLine()
			r.resetLine()
			if err != nil {
				return err
			}
		case control:
			if err := r.passthrough(); err != nil {
				return err
			}
		case len(r.pending) == maxPendingBytes:
			if err := r.ReleasePending(); err != nil {
				return err
			}

		// Prompt patterns have a distinct marker, except a barebox path
		// which can become complete as soon as the path starts.
		case r.mode == lineStart && (bytes.IndexAny(chunk, " \t#$>:=)./") >= 0 || bytes.HasPrefix(r.pending, []byte("barebox@"))):
			if err := r.tryPrompt(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Renderer) resetLine() {
	r.mode = lineStart
	r.pending = r.pending[:0]
	r.history = r.history[:0]
}

func (r *Renderer) writeLine() error {
	line := r.pending
	if r.unsafeText(line) {
		return WriteAll(r.output, line)
	}
	if r.mode == lineStart {
		if HasInteractivePromptPrefix(line) {
			return WriteAll(r.output, line)
		}
		content, ending := splitLineEnding(line)
		if rendered, ok := r.renderPrompt(content); ok {
			if err := WriteAll(r.output, rendered); err != nil {
				return err
			}
			return WriteAll(r.output, ending)
		}
	}
	return WriteAll(r.output, r.renderWindow(line, false))
}

func (r *Renderer) tryPrompt() error {
	line := r.pending
	if line[len(line)-1] == '\r' {
		return nil
	}
	if containsScreenControl(line) || HasInteractivePromptPrefix(line) {
		return r.passthrough()
	}
	rendered, ok := r.renderPrompt(line)
	if !ok {
		return nil
	}
	r.pending = r.pending[:0]
	r.mode = lineRaw
	return WriteAll(r.output, rendered)
}

// classifyPrefix inspects at most the existing lookbehind budget. Until
// the beginning of a log is unambiguous, forward every byte immediately.
// Never reclassify the echo of a question or a completed unknown prompt.
func (r *Renderer) classifyPrefix(chunk []byte) {
	prefix := append(r.history, chunk[:min(len(chunk), maxHistoryBytes-len(r.history))]...)
	switch {
	case containsScreenControl(prefix) || promptSuffix.Match(prefix):
		r.mode = lineRaw
	case logPrefix.Match(prefix):
		r.mode = lineLog
		return // History must exclude the new, still unrendered bytes.
	case len(prefix) < maxHistoryBytes && unfinishedPrefix(prefix):
		r.history = prefix
		r.mode = lineProbe
		return
	default:
		r.mode = lineRaw
	}
	r.history = r.history[:0]
}

func unfinishedPrefix(prefix []byte) bool {
	word := bytes.TrimLeft(prefix, " \t")
	// A kernel timestamp can start with a bracket and several spaces.
	return !bytes.ContainsAny(word, " \t:#$>?") || bytes.Equal(bytes.TrimRight(word, " \t"), []byte("["))
}

// ReleasePending emits incomplete text without closing a logical log line.
// A prefix that has not yet identified itself as a log never delays echo.
func (r *Renderer) ReleasePending() error {
	data := r.pending
	if len(data) == 0 {
		return nil
	}
	if r.unsafeText(data) || promptSuffix.Match(data) {
		return r.passthrough()
	}
	if r.mode == lineStart && !logPrefix.Match(data) {
		if len(data) >= maxHistoryBytes || !unfinishedPrefix(data) {
			return r.passthrough()
		}
		r.mode = lineProbe
		r.remember(data)
		r.pending = r.pending[:0]
		return WriteAll(r.output, data)
	}
	r.mode = lineLog
	rendered := r.renderWindow(data, true)
	r.remember(data)
	r.pending = r.pending[:0]
	return WriteAll(r.output, rendered)
}

// passthrough abandons recognition for the rest of this logical line.
func (r *Renderer) passthrough() error {
	data := r.pending
	r.pending = r.pending[:0]
	r.history = r.history[:0]
	r.mode = lineRaw
	return WriteAll(r.output, data)
}

func (r *Renderer) remember(data []byte) {
	if len(r.history)+len(data) <= maxHistoryBytes {
		r.history = append(r.history, data...)
		return
	}
	// A sentinel prevents a truncated prefix from matching a line-start rule.
	keep := maxHistoryBytes - 1
	if len(data) >= keep {
		r.history = append(r.history[:0], 0)
		r.history = append(r.history, data[len(data)-keep:]...)
		return
	}
	n := keep - len(data)
	copy(r.history[1:], r.history[len(r.history)-n:])
	r.history = r.history[:n+1]
	r.history[0] = 0
	r.history = append(r.history, data...)
}

// Token bytes keep addresses, paths, interface names and identifiers together
// across a release. Whitespace and log punctuation start independent matches.
func tokenByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
		b >= utf8.RuneSelf || bytes.IndexByte([]byte("_.:/-@"), b) >= 0
}

// At a deadline the output can end inside a UTF-8 rune. Include at most
// its three previously emitted bytes when validating the new window.
func (r *Renderer) unsafeText(data []byte) bool {
	if len(data) > 0 && !utf8.RuneStart(data[0]) && len(r.history) > 0 {
		start := len(r.history) - 1
		for start > 0 && len(r.history)-start < utf8.UTFMax && !utf8.RuneStart(r.history[start]) {
			start--
		}
		if !utf8.FullRune(r.history[start:]) {
			data = append(bytes.Clone(r.history[start:]), data...)
		}
	}
	return containsScreenControl(data)
}

// A boot field colon or a progress ellipsis can precede a pause with
// no following space. Other dots and colons may be inside an IP or MAC.
func openToken(line []byte) bool {
	last := line[len(line)-1]
	if last == ':' && completeBootField.Match(line) {
		return false
	}
	if last == '.' && bytes.HasSuffix(line, []byte("...")) {
		return false
	}
	return tokenByte(last)
}

// renderWindow matches in the original context but emits only new bytes.
// Ignore both halves of a token split by a forced release. A subsequent
// delimited token on the same log line remains eligible for styling.
func (r *Renderer) renderWindow(data []byte, partial bool) []byte {
	offset := len(r.history)
	line := data
	if offset > 0 {
		line = append(bytes.Clone(r.history), data...)
	}
	first, last := offset, len(line)
	if offset > 0 && openToken(line[:offset]) {
		for first < last && tokenByte(line[first]) {
			first++
		}
	}
	if partial && openToken(line) {
		for last > first && tokenByte(line[last-1]) {
			last--
		}
	}
	if first >= last {
		return data
	}
	var matches []match
	for _, rule := range builtinRules {
		for _, idx := range rule.pattern.FindAllSubmatchIndex(line, -1) {
			group := 2 * rule.group
			start, end := idx[group], idx[group+1]
			if start < first || end > last || start >= end {
				continue
			}
			if rule.kind == tokenError && end-start == 2 && noErrorsFound.Match(line[start:]) {
				continue
			}
			// "done" is also shell syntax. Limit its success color to log results.
			if rule.kind == tokenSuccess && bytes.EqualFold(line[start:end], []byte("done")) && r.mode != lineLog && !logPrefix.Match(line) {
				continue
			}
			matches = append(matches, match{start - offset, end - offset, rule.kind, rule.priority})
		}
	}
	matches = networkMatches(matches, line, offset, first, last)
	return r.renderMatches(data, matches)
}

// Keep standalone negatives such as "no lease" red.
var noErrorsFound = regexp.MustCompile(`(?i)^no[ \t]+errors[ \t]+found\b`)
