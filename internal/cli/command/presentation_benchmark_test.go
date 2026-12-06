package command

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
)

type firstDisplayWrite chan time.Time

func (w firstDisplayWrite) Write(p []byte) (int, error) {
	select {
	case w <- time.Now():
	default:
	}
	return len(p), nil
}

// Measure arrival to the first local writer call, including the real worker
// timer. OS paint time, transport latency and terminal emulation are excluded.
func BenchmarkPresentationFirstWrite(b *testing.B) {
	for _, input := range []string{"    ", "root@board:~# ", "custom PS1"} {
		b.Run(input, func(b *testing.B) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var mu sync.Mutex
			out := make(firstDisplayWrite, 1)
			color := highlight.New(out)
			stamps := newPromptTimestampRenderer(terminalOutputWriter(out, color), color.Flush, time.Now)
			stop := startPresentationFlush(ctx, &mu, stamps, color, cancel)
			defer stop()
			var latency time.Duration
			for b.Loop() {
				mu.Lock()
				if err := stamps.Flush(); err != nil {
					b.Fatal(err)
				}
				start := time.Now()
				if err := stamps.Write([]byte(input)); err != nil {
					b.Fatal(err)
				}
				mu.Unlock()
				latency += (<-out).Sub(start)
			}
			b.ReportMetric(float64(latency.Microseconds())/float64(b.N), "us/first-write")
		})
	}
}
