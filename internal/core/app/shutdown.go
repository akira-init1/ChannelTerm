package app

import (
	"context"
	"errors"
)

// Shutdown seals device-work admission, cancels foreground work and transfers,
// and detaches managed debuggers. Expiry of grace closes the underlying Sessions
// to unblock I/O. Even then, callers wait for cleanup and share its final result.
func (a *Application) Shutdown(grace context.Context) error {
	a.shutdownOnce.Do(func() {
		foreground := a.drainHostWork()
		defer func() {
			a.access.mu.Lock()
			for _, r := range a.access.collabs {
				if r.State != "ended" {
					a.access.changeCollaboration(r, "ended")
				}
			}
			a.access.mu.Unlock()
		}()
		transfers := a.stopFileTransfers()
		cleanup := make(chan error, 1)
		go func() {
			err := a.stopDebuggers()
			<-foreground
			for _, done := range transfers {
				<-done
			}
			cleanup <- err
		}()

		var graceErr, workerErr error
		select {
		case workerErr = <-cleanup:
		case <-grace.Done():
			graceErr = grace.Err()
		}
		sessionErr := a.manager.Close()
		if graceErr != nil {
			workerErr = <-cleanup
		}
		a.waitLeaseOperations()
		a.shutdownErr = errors.Join(graceErr, workerErr, sessionErr)
	})
	return a.shutdownErr
}

func (a *Application) hostDraining() bool {
	a.instances.mu.Lock()
	defer a.instances.mu.Unlock()
	return a.idle.draining
}

func (a *Application) drainHostWork() <-chan struct{} {
	a.instances.mu.Lock()
	a.idle.draining = true
	for _, e := range a.instances.entries {
		e.stopObservations()
	}
	done := make(chan struct{})
	a.idle.drained = done
	stop := a.idle.stop
	a.signalHostDrainLocked()
	a.instances.mu.Unlock()
	if stop != nil {
		stop(ErrHostDraining)
	}
	a.instances.observers.Wait()
	return done
}

// stopDebuggers runs each registration's existing recovery under its operation
// lock. A slow target must not consume the grace period of unrelated targets.
func (a *Application) stopDebuggers() error {
	var stops []func() error
	a.debug.mu.Lock()
	for _, run := range a.debug.runs {
		stops = append(stops, func() error {
			run.op.Lock()
			defer run.op.Unlock()
			select {
			case <-run.finished:
				return nil
			default:
				return run.stop(nil)
			}
		})
	}
	a.debug.mu.Unlock()
	a.bridges.mu.Lock()
	for _, run := range a.bridges.runs {
		stops = append(stops, func() error {
			run.op.Lock()
			defer run.op.Unlock()
			select {
			case <-run.finished:
				return nil
			default:
				run.end("closed", nil)
				if status := run.snapshot(); status.Error != "" {
					return errors.New(status.Error)
				}
				return nil
			}
		})
	}
	a.bridges.mu.Unlock()
	results := make(chan error, len(stops))
	for _, stop := range stops {
		go func() { results <- stop() }()
	}
	var err error
	for range stops {
		err = errors.Join(err, <-results)
	}
	return err
}
