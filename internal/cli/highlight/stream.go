package highlight

import (
	"bytes"
	"unicode/utf8"
)

// History supplies left context to regexps after a timed or capacity release.
// A leading NUL marks discarded context so ^ never matches a synthetic start.
const maxHistoryBytes = 128

// Bound speculative prompt parsing on repeated punctuation before a newline.
const maxPromptPrefix = 256

// A match that consumes the last byte of a bounded probe must include its
// own delimiter. Otherwise wait for more text or the attachment deadline.
func confirmedPromptEnd(probe []byte, end int, bounded bool) bool {
	return !bounded || end < len(probe) || probe[end-1] == ' ' || probe[end-1] == '\t'
}

// Pending reports whether a deadline is needed for this output stream.
// Like Write, it must be called under the attachment's presentation lock.
func (r *Renderer) Pending() bool { return len(r.pending) != 0 }

// writePlain scans only newly received bytes for line ends, controls and prompt
// markers. Regexps can span reads. Ordinary byte-at-a-time input does not
// repeatedly search the entire pending line.
func (r *Renderer) writePlain(p []byte) error {
	for len(p) > 0 {
		if len(r.pending) == 0 && (r.lineMode == lineStart || r.lineMode == logContinuation) {
			rest := bytes.TrimLeft(p, " \t")
			indent := p[:len(p)-len(rest)]
			if len(indent) > 0 {
				for _, b := range indent {
					r.vt.feed(b)
				}
				if err := writeAll(r.output, indent); err != nil {
					return err
				}
				r.remember(indent)
				r.lineMode = logContinuation
				p = rest
				continue
			}
		}
		n := min(len(p), maxPendingBytes-len(r.pending))
		chunk := p[:n]
		if lf := bytes.IndexByte(chunk, '\n'); lf >= 0 {
			chunk = chunk[:lf+1]
		}
		for _, b := range chunk {
			r.vt.feed(b)
		}
		p = p[len(chunk):]
		old := len(r.pending)
		if size := old + len(chunk); size > cap(r.pending) {
			buf := make([]byte, old, min(maxPendingBytes, max(64, size, 2*cap(r.pending))))
			copy(buf, r.pending)
			r.pending = buf
		}
		r.pending = append(r.pending, chunk...)
		// A reusable slice keeps capacity bounded even for a multi-megabyte Write.
		backing := r.pending[:0]
		if r.lineMode == shellPromptEnd || r.lineMode == rawLine || r.pending[0] == '\r' || chunk[len(chunk)-1] == '\n' ||
			needsInspection(chunk, r.lineMode == lineStart && old <= maxPromptPrefix) || old > 0 && r.pending[old-1] == '\r' {
			if err := r.drain(); err != nil {
				return err
			}
		}
		if len(r.pending) == maxPendingBytes {
			if err := r.releaseCapacity(); err != nil {
				return err
			}
		}
		if len(r.pending) == 0 {
			r.pending = backing
		}
	}
	return nil
}

// Keep a trailing token when the window fills between two delimiters. A
// single token as large as the entire window has to be released as-is.
func (r *Renderer) releaseCapacity() error {
	cut := len(r.pending)
	for cut > 0 && tokenByte(r.pending[cut-1]) {
		cut--
	}
	if cut == 0 || cut == len(r.pending) {
		return r.ReleasePending()
	}
	window := r.pending
	r.pending = window[:cut]
	if err := r.ReleasePending(); err != nil {
		return err
	}
	n := copy(window, window[cut:])
	r.pending = window[:n]
	return nil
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

func needsInspection(chunk []byte, checkPrompt bool) bool {
	for _, b := range chunk {
		// Punctuation/whitespace can finish one of the existing prompt grammars.
		if b < ' ' && b != '\t' || b == 127 || checkPrompt && bytes.IndexByte([]byte(" \t#$>:=)./"), b) >= 0 {
			return true
		}
	}
	return false
}

// ReleasePending emits the pending window at the idle, age or capacity limit.
// Only a token straddling this boundary loses its eligibility. Screen edits,
// interactive questions and recognized command echo retain their raw path.
func (r *Renderer) ReleasePending() error {
	if !r.Pending() {
		return nil
	}
	data := r.pending
	switch {
	case r.unsafeText(data), r.lineMode == shellPromptEnd, r.lineMode == rawLine:
		r.lineMode = rawLine
	case r.lineMode == lineStart && (HasInteractivePromptPrefix(data) || minimalShellPromptPattern.Match(data) || bytes.HasSuffix(bytes.TrimRight(data, " \t"), []byte("?"))):
		r.lineMode = rawLine
	default:
		data = r.renderWindow(r.pending, true)
		r.remember(r.pending)
		r.lineMode = logContinuation
	}
	if err := writeAll(r.output, data); err != nil {
		return err
	}
	r.pending = r.pending[:0]
	return nil
}

func (r *Renderer) remember(data []byte) {
	if len(r.history)+len(data) <= maxHistoryBytes {
		r.history = append(r.history, data...)
		return
	}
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

func (r *Renderer) renderWindow(data []byte, partial bool) []byte {
	line := data
	offset := len(r.history)
	if offset > 0 {
		line = make([]byte, offset+len(data))
		copy(line, r.history)
		copy(line[offset:], data)
	}
	first := offset
	if offset > 0 && tokenByte(line[offset-1]) {
		for first < len(line) && tokenByte(line[first]) {
			first++
		}
	}
	last := len(line)
	if partial {
		for last > first && tokenByte(line[last-1]) {
			last--
		}
	}
	if first == len(line) || first == last && !ethernetAddress(line[first:]) {
		return data
	}
	var matches []match
	for _, rule := range builtinRules {
		for _, index := range rule.pattern.FindAllSubmatchIndex(line, -1) {
			g := rule.group * 2
			start, end := index[g], index[g+1]
			if start < first || start >= end {
				continue
			}
			if rule.kind == tokenField && end < len(line) && tokenByte(line[end]) {
				continue
			}
			if rule.kind == tokenAddress && !validAddressMatch(line, start, end) {
				continue
			}
			// A fixed-width Ethernet address can be colored at the deadline
			// even when its trailing space has not arrived.
			if end > last && !(rule.kind == tokenAddress && ethernetAddress(line[start:end])) {
				continue
			}
			matches = append(matches, match{start - offset, end - offset, r.theme.style(rule.kind), rule.priority})
		}
	}
	matches = r.networkMatches(matches, line, offset, first, last)
	return renderMatches(data, matches)
}
