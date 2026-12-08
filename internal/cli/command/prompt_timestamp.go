package command

import (
	"bytes"
	"fmt"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
)

const (
	maxPromptTimestampPendingBytes = 4 * 1024
	maxTimestampProbeBytes         = 256
)

// promptTimestampRenderer decorates only recognized shell prompts for one
// local CLI output stream. It buffers an incomplete logical line so arbitrary
// Session read boundaries cannot change detection. The bytes it forwards are
// otherwise unchanged and it never owns Session output.
//
// Callers serialize Write, Toggle, Flush, and releasePending with their local
// output writer. Interactive callers periodically release incomplete candidates.
type promptTimestampRenderer struct {
	afterWrite      func(bool) // Refresh the shared pending deadline under the caller's lock.
	write           func([]byte) error
	flush           func() error
	now             func() time.Time
	enabled         bool
	pending         []byte
	rawUntilNewline bool
	control         highlight.ControlState
}

// newPromptTimestampRenderer creates an initially disabled local prompt
// timestamp renderer. write receives terminal bytes after any further local
// presentation processing, while flush releases that processor's pending data.
func newPromptTimestampRenderer(write func([]byte) error, flush func() error, now func() time.Time) *promptTimestampRenderer {
	if write == nil {
		write = func([]byte) error { return nil }
	}
	if flush == nil {
		flush = func() error { return nil }
	}
	if now == nil {
		now = time.Now
	}
	r := &promptTimestampRenderer{flush: flush, now: now}
	r.write = func(data []byte) error {
		if err := write(data); err != nil {
			return err
		}
		r.control.Observe(data)
		return nil
	}
	return r
}

// Enabled reports whether timestamps are currently enabled for this renderer.
func (r *promptTimestampRenderer) Enabled() bool {
	return r.enabled
}

// Toggle flushes preceding remote presentation before changing the local
// setting. This prevents a partly received prompt from being stamped according
// to a setting that was selected after its bytes arrived.
func (r *promptTimestampRenderer) Toggle() (bool, error) {
	if err := r.flushPending(); err != nil {
		return r.enabled, err
	}
	r.enabled = !r.enabled
	return r.enabled, nil
}

// Write forwards remote bytes unchanged when disabled. When enabled, it adds a
// local timestamp only before a conservatively recognized prompt; ordinary
// output remains byte-for-byte unchanged.
func (r *promptTimestampRenderer) Write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if r.afterWrite != nil {
		defer r.afterWrite(bytes.IndexByte(data, '\n') >= 0)
	}
	if !r.enabled {
		return r.write(data)
	}
	for len(data) > 0 {
		if r.rawUntilNewline || !r.control.CanDecorate() {
			if lineEnd := bytes.IndexAny(data, "\r\n"); lineEnd >= 0 {
				if err := r.write(data[:lineEnd+1]); err != nil {
					return err
				}
				data = data[lineEnd+1:]
				r.rawUntilNewline = false
				continue
			}
			return r.write(data)
		}

		room := maxPromptTimestampPendingBytes - len(r.pending)
		chunk := data[:min(room, len(data))]
		if newline := bytes.IndexByte(chunk, '\n'); newline >= 0 {
			chunk = chunk[:newline+1]
		}
		r.pending = append(r.pending, chunk...)
		data = data[len(chunk):]
		if chunk[len(chunk)-1] == '\n' {
			if err := r.write(r.pending); err != nil {
				return err
			}
			r.pending = r.pending[:0]
			continue
		}
		if len(r.pending) == maxPromptTimestampPendingBytes {
			if err := r.releasePending(); err != nil {
				return err
			}
			continue
		}
		// Recognize prompts in a bounded prefix. Long ordinary log lines
		// are still released by the same idle/age timer or their next LF.
		probe := r.pending
		if len(probe) > maxTimestampProbeBytes {
			// A partial escape can also precede the byte that crossed the
			// probe limit. Inspect that prefix once, then only new bytes.
			check := chunk
			if len(r.pending)-len(chunk) <= maxTimestampProbeBytes {
				check = r.pending
			}
			if containsPromptControl(check) {
				if err := r.releasePending(); err != nil {
					return err
				}
				continue
			}
			if len(probe)-len(chunk) > maxTimestampProbeBytes {
				continue
			}
			probe = probe[:maxTimestampProbeBytes+1]
		}
		visible, complete, safe := promptVisibleText(probe)
		if !safe {
			if err := r.releasePending(); err != nil {
				return err
			}
			continue
		}
		if !complete {
			return nil
		}
		interactive, stampPrompt := highlight.ProbeTimestampPrompt(visible, len(probe) >= maxTimestampProbeBytes)
		if interactive {
			// Timestamp only supported shell prompts, but never hold an interactive
			// prompt or its echo while waiting for a newline that needs user input.
			if err := r.write(r.pending); err != nil {
				return err
			}
			r.pending = r.pending[:0]
			r.rawUntilNewline = true
		} else if stampPrompt {
			stamp := []byte(fmt.Sprintf("[%s] ", r.now().Format("15:04:05")))
			stamped := make([]byte, 0, len(stamp)+len(r.pending))
			stamped = append(stamped, stamp...)
			stamped = append(stamped, r.pending...)
			if err := r.write(stamped); err != nil {
				return err
			}
			r.pending = r.pending[:0]
			r.rawUntilNewline = true
		}
	}
	return nil
}

// Flush writes an incomplete candidate as raw remote data, ends prompt-echo
// state, and flushes the downstream renderer before local status output or an
// orderly disconnect.
func (r *promptTimestampRenderer) Flush() error {
	return r.flushPending()
}

// releasePending abandons timestamp recognition for this incomplete line.
// Echo must remain raw until its line boundary; resetting state as Flush does
// would just buffer the next key again. The caller also releases the downstream
// highlighter, without resetting either renderer's presentation boundary.
func (r *promptTimestampRenderer) releasePending() error {
	if len(r.pending) == 0 {
		return nil
	}
	if err := r.write(r.pending); err != nil {
		return err
	}
	r.pending = r.pending[:0]
	r.rawUntilNewline = true
	return nil
}

func (r *promptTimestampRenderer) flushPending() error {
	if len(r.pending) > 0 {
		if err := r.write(r.pending); err != nil {
			return err
		}
		r.pending = r.pending[:0]
	}
	r.rawUntilNewline = false
	err := r.flush()
	if r.afterWrite != nil {
		r.afterWrite(false)
	}
	return err
}

// promptVisibleText removes complete SGR color sequences only for prompt
// recognition. It returns safe=false for editing or screen-control bytes so
// full-screen applications and terminal controls always pass through raw.
func promptVisibleText(data []byte) (visible []byte, complete, safe bool) {
	visible = make([]byte, 0, len(data))
	for index := 0; index < len(data); index++ {
		value := data[index]
		if value == 0x1b {
			if index+1 == len(data) {
				return visible, false, true
			}
			if data[index+1] != '[' {
				return visible, true, false
			}
			end := index + 2
			for end < len(data) && data[end] >= 0x30 && data[end] <= 0x3f {
				end++
			}
			if end == len(data) {
				return visible, false, true
			}
			if data[end] != 'm' {
				return visible, true, false
			}
			index = end
			continue
		}
		if isPromptControl(value) {
			return visible, true, false
		}
		visible = append(visible, value)
	}
	return visible, true, true
}

func isPromptControl(value byte) bool { return value < 0x20 || value == 0x7f }

func containsPromptControl(data []byte) bool {
	for _, b := range data {
		if isPromptControl(b) {
			return true
		}
	}
	return false
}
