package command

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestPausedOutputReplaysOnlyVisibleBytesInOrder(t *testing.T) {
	var records []string
	write := func(prefix string) func([]byte) error {
		return func(b []byte) error { records = append(records, prefix+string(b)); return nil }
	}
	p := pausedOutput{device: write("device "), notice: write("notice "), reset: func() { t.Fatal("unexpected reset") }}
	p.pause()
	data := []byte("hello \xe4\xb8")
	p.terminal(data)
	data[0] = 'x'
	p.terminal([]byte("\xad"))
	p.event([]byte("activity"))
	p.terminal([]byte("world"))
	if len(records) != 0 {
		t.Fatalf("printed while paused: %v", records)
	}
	if err := p.resume(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(records, "|"); got != "device hello \u4e2d|notice activity|device world" {
		t.Fatal(got)
	}
}

func TestPausedOutputReportsDiscardedIntervalAndResetsOnce(t *testing.T) {
	for _, kind := range []string{"capacity", "fragments", "VT", "binary", "gap"} {
		t.Run(kind, func(t *testing.T) {
			var screen bytes.Buffer
			write := func(data []byte) error { _, err := screen.Write(data); return err }
			resets := 0
			p := pausedOutput{device: write, notice: write, reset: func() { resets++ }}
			p.pause()
			p.terminal([]byte("before"))
			n := 6
			switch kind {
			case "capacity":
				data := bytes.Repeat([]byte{'z'}, maxPausedBytes)
				p.terminal(data)
				n += len(data)
			case "fragments":
				for range maxPausedFragments {
					p.event([]byte("a"))
					p.terminal([]byte("b"))
					n += 2
				}
			case "VT", "binary":
				b := byte(0x1b)
				if kind == "binary" {
					b = 0x07
				}
				p.terminal([]byte{b})
				n++
			case "gap":
				if err := p.historyGap(); err != nil {
					t.Fatal(err)
				}
			}
			p.terminal([]byte("after"))
			n += 5
			if p.size != 0 || len(p.pending) != 0 || resets != 0 || screen.Len() != 0 {
				t.Fatal("retained or rendered lost interval")
			}
			if err := p.resume(); err != nil {
				t.Fatal(err)
			}
			if err := p.resume(); err != nil {
				t.Fatal(err)
			}
			got := screen.String()
			if kind == "gap" && !strings.Contains(got, "Session output history was overwritten") {
				t.Fatal("missing overwrite reason", got)
			}
			if resets != 1 || !strings.Contains(got, fmt.Sprintf("Skipped %d paused display bytes", n)) || strings.Contains(got, "before") || strings.Contains(got, "after") {
				t.Fatalf("resets=%d, output=%q", resets, got)
			}
			p.terminal([]byte("live"))
			if !strings.HasSuffix(screen.String(), "live") {
				t.Fatal("next live write was lost")
			}
		})
	}
}
