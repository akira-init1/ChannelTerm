package command

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"time"
)

const (
	presentationIdle       = 20 * time.Millisecond
	presentationMaxLatency = 50 * time.Millisecond
)

// A new fragment can extend the idle deadline, but the oldest pending byte
// still bounds the total wait across both timestamping and highlighting.
type presentationDeadline struct {
	first, last time.Time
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

// schedule runs under outputMu. An already armed timer rechecks the deadline
// on waking, so a burst of short reads never has to wait for the worker.
func (s *terminalOutput) schedule(data []byte) {
	if !s.prompts.Pending() && (s.highlighter == nil || !s.highlighter.Pending()) {
		s.deadline = presentationDeadline{}
		return
	}
	idle := s.deadline.first.IsZero()
	now := time.Now()
	if idle || bytes.IndexByte(data, '\n') >= 0 {
		s.deadline.first = now
	}
	s.deadline.last = now
	if idle {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}

// startPresentationFlush arms one timer only while either stage holds data.
// A write failure cancels the CLI operation. Stop joins the worker before
// the caller emits final status output and can safely be called again.
func startPresentationFlush(ctx context.Context, outputMu *sync.Mutex, stream *terminalOutput, cancel context.CancelFunc) func() error {
	flushCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	wake := make(chan struct{}, 1)
	outputMu.Lock()
	stream.wake = wake
	if !stream.deadline.first.IsZero() {
		wake <- struct{}{}
	}
	outputMu.Unlock()
	var flushErr error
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
			next := stream.deadline.next()
			if !next.IsZero() && !time.Now().Before(next) && flushCtx.Err() == nil {
				flushErr = stream.prompts.ReleasePending()
				if flushErr == nil && stream.highlighter != nil {
					flushErr = stream.highlighter.ReleasePending()
				}
				stream.deadline = presentationDeadline{}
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
		if flushErr != nil {
			return fmt.Errorf("flush pending terminal output: %w", flushErr)
		}
		return nil
	}
}
