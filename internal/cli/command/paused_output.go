package command

import (
	"bytes"
	"fmt"
	"sync"
)

// pausedOutput belongs to one terminal view. Session readers, authorization
// and file/debug suppression continue independently of this bounded backlog.
type pausedOutput struct {
	mu             sync.Mutex
	device, notice func([]byte) error
	reset          func()
	paused         bool
	pending        []displayFragment
	size           int
	omitted        uint64
	lossReason     string
}

type displayFragment struct {
	notice bool
	data   []byte
}

const maxPausedBytes = 64 << 10
const maxPausedFragments = 256

func (p *pausedOutput) terminal(data []byte) error { return p.write(data, false) }
func (p *pausedOutput) event(data []byte) error    { return p.write(data, true) }

func (p *pausedOutput) write(data []byte, notice bool) error {
	if len(data) == 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.paused {
		if notice {
			return p.notice(data)
		}
		return p.device(data)
	}
	// After losing any bytes, discard this interval as a whole. Replaying a
	// suffix could start inside a UTF-8 character, control string or VT update.
	if !notice && containsDisplayControl(data) {
		p.lossReason = "binary or VT control data occurred"
	}
	if p.lossReason != "" || len(data) > maxPausedBytes-p.size {
		p.omit(len(data))
		return nil
	}
	last := len(p.pending) - 1
	if last >= 0 && p.pending[last].notice == notice {
		p.pending[last].data = append(p.pending[last].data, data...)
	} else {
		if len(p.pending) == maxPausedFragments {
			p.omit(len(data))
			return nil
		}
		p.pending = append(p.pending, displayFragment{notice, bytes.Clone(data)})
	}
	p.size += len(data)
	return nil
}

func containsDisplayControl(data []byte) bool {
	for _, b := range data {
		if (b < 0x20 && b != '\r' && b != '\n' && b != '\t') || b == 0x7f {
			return true
		}
	}
	return false
}

// historyGap invalidates the decoder and any incomplete interval when the
// Session cursor has fallen behind. The number of lost Session bytes is unknown.
func (p *pausedOutput) historyGap() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.paused {
		p.lossReason = "Session output history was overwritten"
		p.omit(0)
		return nil
	}
	p.reset()
	return p.notice([]byte("\r\n[Output history gap: earlier device output was overwritten]\r\n"))
}

func (p *pausedOutput) omit(n int) {
	if p.lossReason == "" {
		p.lossReason = "local display buffer filled"
	}
	p.omitted += uint64(p.size) + uint64(n)
	p.pending = nil
	p.size = 0
}

func (p *pausedOutput) pause() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.paused = true
	p.mu.Unlock()
}

func (p *pausedOutput) resume() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.paused {
		return nil
	}
	p.paused = false
	defer func() {
		p.pending = nil
		p.size = 0
		p.omitted = 0
		p.lossReason = ""
	}()
	if p.lossReason != "" {
		p.reset()
		return p.notice([]byte(fmt.Sprintf("\r\n[ChannelTerm] Skipped %d paused display bytes (%s). Live display resumed.\r\n", p.omitted, p.lossReason)))
	}
	for _, part := range p.pending {
		write := p.device
		if part.notice {
			write = p.notice
		}
		if err := write(part.data); err != nil {
			return err
		}
	}
	return nil
}
