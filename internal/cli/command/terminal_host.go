package command

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/device"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

// terminalHost owns the resources assembled for one serving process. Foreground
// SSH omits device discovery and filesystem grants. HTTP and stdio supply their
// configured dependencies before any adapter can reach the Application.
type terminalHost struct {
	application *app.Application
	tools       *tool.Registry
	manager     *session.Manager
	devices     *device.Registry
	lifecycle   *hostLifecycle
	closeOnce   sync.Once
	closeErr    error
}

// startTerminalHost takes ownership of the optional, unstarted device registry
// and creates its own Manager. Startup failures unwind the same resources as
// shutdown of a published Host.
func startTerminalHost(ctx context.Context, deps app.Dependencies, lifecycle *hostLifecycle) (*terminalHost, error) {
	var observeSession func(string, string, string)
	if lifecycle != nil {
		deps.Lifecycle = lifecycle.observe
		observeSession = func(event, ref, reason string) {
			lifecycle.observe(app.LifecycleEvent{Type: event, Reference: ref, Reason: reason})
		}
	}
	h := &terminalHost{manager: session.NewObservedManager(observeSession), devices: deps.Devices, lifecycle: lifecycle}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, h.Close())
	}
	if h.devices != nil {
		if err := h.devices.Start(ctx); err != nil {
			return nil, errors.Join(fmt.Errorf("initialize device registry: %w", err), h.Close())
		}
	}
	deps.Manager = h.manager
	var err error
	h.application, err = app.New(deps)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("create Host application: %w", err), h.Close())
	}
	h.tools, err = newMCPRegistryForApplication(h.application)
	if err != nil {
		return nil, errors.Join(err, h.Close())
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(err, h.Close())
	}
	return h, nil
}

// Close gives transfer workers their recovery interval before releasing
// Sessions. All callers wait for the cleanup owner and receive its errors.
func (h *terminalHost) Close() error {
	h.closeOnce.Do(func() {
		if h.application != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			h.closeErr = h.application.CloseFileTransfers(ctx)
			cancel()
			if h.closeErr != nil {
				h.lifecycle.record(lifecycleRecord{Event: "host_cleanup_error", Reason: "transfers"})
			}
		}
		if h.devices != nil {
			h.devices.Close()
		}
		closeSessions := h.manager.Close
		if h.application != nil {
			closeSessions = h.application.CloseSessions
		}
		if err := closeSessions(); err != nil {
			h.lifecycle.record(lifecycleRecord{Event: "host_cleanup_error", Reason: "sessions"})
			h.closeErr = errors.Join(h.closeErr, fmt.Errorf("close Host terminal sessions: %w", err))
		}
	})
	return h.closeErr
}
