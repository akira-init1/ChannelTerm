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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store.Directory == "" {
		return nil, nil
	}
	clear, err := store.Begin(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cannot record task admission; check Host storage and outstanding interruption records")
	}
	return clear, nil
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
