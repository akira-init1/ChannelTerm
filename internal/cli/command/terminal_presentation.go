package command

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
)

// terminalPresentation owns the incremental renderers of one attachment.
// The dispatcher owns input encoding. Changes to either direction are made
// by that dispatcher while the output lock excludes the reader and timer.
type terminalPresentation struct {
	generation uint64 // Increments under mu when a writer can move the display cursor.
	mu         sync.Mutex
	out        io.Writer
	codec      terminalCodec
	line       *presentationLineState
	timestamps *promptTimestampRenderer
	renderer   *highlight.Renderer
	highlight  bool
	bar        *statusBar
}

func newTerminalPresentation(original, out io.Writer, bar *statusBar, d attachmentDisplay) *terminalPresentation {
	p := &terminalPresentation{out: out, codec: d.codec, line: newPresentationLineState(), bar: bar}
	if p.codec.name == "" {
		p.codec.name = "utf-8"
	}
	p.renderer = resolveHighlightRenderer(true, original, out)
	p.highlight = d.highlight && p.renderer != nil
	if p.renderer != nil {
		_ = p.renderer.SetEnabled(p.highlight && !p.codec.hex)
	}
	render := terminalOutputWriter(out, p.renderer)
	p.timestamps = newPromptTimestampRenderer(func(data []byte) error {
		if len(data) > 0 {
			p.generation++
		}
		if err := render(data); err != nil {
			return err
		}
		p.line.observe(data)
		return nil
	}, terminalOutputFlusher(p.renderer), time.Now)
	p.timestamps.enabled = d.timestamps
	return p
}

func (p *terminalPresentation) writeTerminal(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	decoded, err := p.codec.output(data, false)
	if err != nil {
		return err
	}
	return p.timestamps.Write(decoded)
}

func (p *terminalPresentation) flushLocked() error {
	tail, err := p.codec.output(nil, true)
	if err != nil {
		return err
	}
	if err := p.timestamps.Write(tail); err != nil {
		return err
	}
	return p.timestamps.Flush()
}

func (p *terminalPresentation) flush() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.flushLocked()
}

func (p *terminalPresentation) resetOutput() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.codec.resetOutput()
}

// setMenu flushes pending device text into its own viewport before the first
// menu frame. Keep partial transport characters in the streaming decoder.
func (p *terminalPresentation) setMenu(menu bool) error {
	if p.bar == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if menu {
		if err := p.timestamps.Flush(); err != nil {
			return err
		}
	}
	return p.bar.setMenu(menu)
}

func (p *terminalPresentation) writeLocal(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.timestamps.Flush(); err != nil {
		return err
	}
	return p.writePlain(data)
}

func (p *terminalPresentation) writePlain(data []byte) error {
	p.generation++
	if err := writeAll(p.out, data); err != nil {
		return err
	}
	p.line.observe(data)
	return nil
}

func (p *terminalPresentation) writeStatus(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.timestamps.Flush(); err != nil {
		return err
	}
	if prefix := p.line.lineStartPrefix(); len(prefix) > 0 {
		if err := p.writePlain(prefix); err != nil {
			return err
		}
	}
	if err := p.writePlain(data); err != nil {
		return err
	}
	if !p.line.atLineStart {
		return p.writePlain([]byte("\r\n"))
	}
	return nil
}

func (p *terminalPresentation) toggleTimestamp() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	enabled, err := p.timestamps.Toggle()
	if err != nil {
		return err
	}
	return p.writePlain(promptTimestampStatusText(enabled))
}

func (p *terminalPresentation) isHex() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.codec.hex
}

var errDisplayChanged = errors.New("display setting changed; refresh and review")

func (p *terminalPresentation) setReviewedDisplay(key, val string, previous *bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if key == "s" {
		return p.bar.setReviewedEnabled(val == "true", previous)
	}
	if key == "t" {
		current := p.timestamps.Enabled()
		if previous != nil && current != *previous {
			return errDisplayChanged
		}
		want := val == "true"
		if current == want {
			return nil
		}
		if err := p.timestamps.flushPending(); err != nil {
			return err
		}
		p.timestamps.enabled = want
		return p.writePlain(promptTimestampStatusText(want))
	}
	if key == "h" {
		if previous != nil && *previous != p.highlight {
			return errDisplayChanged
		}
		if p.renderer == nil {
			return errors.New("this output has no color support")
		}
		want := val == "true"
		if want == p.highlight {
			return nil
		}
		if err := p.timestamps.flushPending(); err != nil {
			return err
		}
		if err := p.renderer.SetEnabled(want && !p.codec.hex); err != nil {
			return err
		}
		p.highlight = want
		return nil
	}
	pref := terminalPreferences{encoding: p.codec.name, view: "text"}
	if p.codec.hex {
		pref.view = "hex"
	}
	switch key {
	case "e":
		pref.encoding = val
	case "v":
		pref.view = val
	default:
		return errors.New("unknown display setting")
	}
	next, err := pref.codec()
	if err != nil {
		return &fieldValueError{err}
	}
	if next.name == p.codec.name && next.hex == p.codec.hex {
		return nil
	}
	if err := p.flushLocked(); err != nil {
		return err
	}
	if len(p.codec.inputTail) > 0 {
		if err := p.writePlain([]byte("Incomplete local input character discarded.\r\n")); err != nil {
			return err
		}
	}
	p.codec = *next
	if p.renderer != nil {
		return p.renderer.SetEnabled(p.highlight && !p.codec.hex)
	}
	return nil
}
