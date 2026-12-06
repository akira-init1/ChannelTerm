package command

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/highlight"
)

const (
	presentationIdle       = 20 * time.Millisecond
	presentationMaxLatency = 50 * time.Millisecond
)

// A new read can postpone idle release, but never beyond the age of the
// oldest pending window. The owner holds the existing output lock.
type presentationDeadline struct {
	first, last time.Time
}

func (d *presentationDeadline) observe(now time.Time, pending bool) {
	if !pending {
		*d = presentationDeadline{}
		return
	}
	if d.first.IsZero() {
		d.first = now
	}
	d.last = now
}

func (d presentationDeadline) next() time.Time {
	if d.first.IsZero() {
		return time.Time{}
	}
	idle, limit := d.last.Add(presentationIdle), d.first.Add(presentationMaxLatency)
	if idle.Before(limit) {
		return idle
	}
	return limit
}

// startPresentationFlush arms one timer only while either presentation stage
// holds data. Both stages release under the same lock and deadline, so their
// delays cannot add up. Stop joins the worker and reports any write failure.
func startPresentationFlush(ctx context.Context, outputMu *sync.Mutex, timestamps *promptTimestampRenderer, highlighter *highlight.Renderer, cancel context.CancelFunc) func() error {
	flushCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	wake := make(chan struct{}, 1)
	var deadline presentationDeadline
	var flushErr error
	outputMu.Lock()
	observe := func(newLine bool) {
		wasIdle := deadline.first.IsZero()
		if newLine {
			deadline = presentationDeadline{}
		}
		deadline.observe(time.Now(), len(timestamps.pending) > 0 || highlighter != nil && highlighter.Pending())
		if wasIdle && !deadline.first.IsZero() {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}
	timestamps.afterWrite = observe
	observe(false)
	outputMu.Unlock()
	go func() {
		defer close(done)
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		defer timer.Stop()
		var tick <-chan time.Time
		for {
			select {
			case <-flushCtx.Done():
				return
			case <-wake:
			case <-tick:
			}
			outputMu.Lock()
			next := deadline.next()
			if !next.IsZero() && !time.Now().Before(next) && flushCtx.Err() == nil {
				flushErr = timestamps.releasePending()
				if flushErr == nil && highlighter != nil {
					flushErr = highlighter.ReleasePending()
				}
				deadline = presentationDeadline{}
				next = time.Time{}
			}
			outputMu.Unlock()
			if flushErr != nil {
				cancel()
				return
			}
			tick = nil
			if !next.IsZero() {
				timer.Reset(time.Until(next))
				tick = timer.C
			}
		}
	}()
	return func() error {
		stop()
		<-done
		outputMu.Lock()
		timestamps.afterWrite = nil
		outputMu.Unlock()
		if flushErr != nil {
			return fmt.Errorf("flush pending terminal output: %w", flushErr)
		}
		return nil
	}
}
