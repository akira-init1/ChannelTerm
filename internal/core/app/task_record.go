package app

import (
	"context"
	"errors"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// Serving Hosts publish the ID before device work. An embedded Application
// without durable storage still uses the same admission and cleanup sequence.
type taskRecord func(context.Context) error

func beginTaskRecord(ctx context.Context, store config.TaskInterruptions, id string) (taskRecord, error) {
	record, err := openTaskRecord(ctx, store, id)
	if err != nil || record == nil {
		return nil, err
	}
	return record.Finish, nil
}

func openTaskRecord(ctx context.Context, store config.TaskInterruptions, id string) (*config.ActiveTaskRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store.Directory == "" {
		return nil, nil
	}
	record, err := store.Begin(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cannot record task admission; check Host storage and outstanding interruption records")
	}
	return record, nil
}

// Cleanup has its own deadline so cancellation of the device operation cannot
// prevent a normally stopped worker from retiring its marker.
func (record taskRecord) finish() error {
	if record == nil {
		return nil
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := record(ctx); err != nil {
		return errors.New("could not clear the Host interruption record; verify the device outcome before acknowledging it")
	}
	return nil
}

// finishTaskRecord retires a marker after its executor releases the captured
// resources. Unconfirmed cleanup leaves an unlocked marker for operator review.
func finishTaskRecord(record *config.ActiveTaskRecord, unconfirmed bool) error {
	if record == nil {
		return nil
	}
	if unconfirmed {
		if record.Interrupt() != nil {
			return errors.New("could not unlock the interrupted task record; inspect Host storage")
		}
		return nil
	}
	return taskRecord(record.Finish).finish()
}

// A lease admission may still be rolling back its journal after its original
// registration has left lookup. Shutdown waits for those operations as well as
// releases that took their lease out of the coordinator before updating storage.
func (a *Application) waitLeaseOperations() {
	c := a.leases
	c.mu.Lock()
	var drains []<-chan struct{}
	for _, entry := range c.gates {
		if entry.drained == nil {
			entry.drained = make(chan struct{})
		}
		drains = append(drains, entry.drained)
	}
	c.mu.Unlock()
	for _, drained := range drains {
		<-drained
	}
}
