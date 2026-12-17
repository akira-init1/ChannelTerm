package command

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

const hostSourceEnv = "CHANNELTERM_INTERNAL_HOST_SOURCE"

// hostLifetime serializes idle shutdown against both MCP calls and local SSH
// setup. The lock is never held during tool execution or network operations.
type hostLifetime struct {
	app      *app.Application
	source   string
	started  time.Time
	timeout  time.Duration
	mu       sync.Mutex
	active   int
	lastBusy time.Time
	stopping bool
}

func newHostLifetime(a *app.Application, settings config.Host, source string) *hostLifetime {
	now := time.Now()
	h := &hostLifetime{app: a, started: now, lastBusy: now, source: source}
	switch h.source {
	case "cli", "agent":
		h.timeout = time.Duration(settings.IdleSeconds()) * time.Second
	case "autostart":
	default:
		h.source = "manual"
	}
	return h
}

func (h *hostLifetime) enter() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping {
		return false
	}
	h.active++
	return true
}

func (h *hostLifetime) leave() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.active--
	h.lastBusy = time.Now()
}

// Closed sessions can retain output. Only discard them if membership still
// matches at BeginShutdown, which also rejects pending physical opens.
func (h *hostLifetime) expire(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping || h.timeout == 0 || h.active != 0 {
		return false
	}
	retained, idle := h.idleSnapshot()
	if !idle {
		h.lastBusy = now
		return false
	}
	if now.Sub(h.lastBusy) < h.timeout || !h.app.BeginShutdown(retained) {
		return false
	}
	h.stopping = true
	return true
}

// Count retained output consistently for status and expiry. The caller holds h.mu.
func (h *hostLifetime) idleSnapshot() (map[string]session.SessionMetadata, bool) {
	if h.app.HasPendingWork() {
		return nil, false
	}
	var retained map[string]session.SessionMetadata
	for _, s := range h.app.ListSessions() {
		if s.State != session.StateClosed && s.State != session.StateFailed {
			return nil, false
		}
		if retained == nil {
			retained = make(map[string]session.SessionMetadata)
		}
		retained[s.ID] = s.Metadata
	}
	return retained, true
}

func (h *hostLifetime) watch(ctx context.Context, stop context.CancelFunc) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if h.expire(now) {
				stop()
				return
			}
		}
	}
}

// Wrap calls only. MCP discovery, pings and status probes must not keep
// an unused Host running indefinitely.
type trackedTool struct {
	tool.Tool
	lifetime *hostLifetime
}

func (t trackedTool) Call(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	if !t.lifetime.enter() {
		return nil, errors.New("Host is shutting down")
	}
	defer t.lifetime.leave()
	return t.Tool.Call(ctx, input)
}

func (h *hostLifetime) track(registry *tool.Registry) (*tool.Registry, error) {
	tracked := tool.NewRegistry()
	for _, t := range registry.List() {
		if err := tracked.Register(trackedTool{Tool: t, lifetime: h}); err != nil {
			return nil, err
		}
	}
	return tracked, nil
}

// The live Host supplies these fields through the verified control channel.
// Older Hosts have no runtime information and remain manageable.
type hostRuntimeInfo struct {
	Source      string `json:"source"`
	Uptime      int64  `json:"uptime_seconds"`
	IdleTimeout int64  `json:"idle_timeout_seconds"`
	Remaining   *int64 `json:"idle_remaining_seconds"`
}

func (h *hostLifetime) info() *hostRuntimeInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	info := &hostRuntimeInfo{Source: h.source, Uptime: int64(time.Since(h.started) / time.Second), IdleTimeout: int64(h.timeout / time.Second)}
	if h.timeout > 0 && h.active == 0 {
		if _, idle := h.idleSnapshot(); !idle {
			return info
		}
		seconds := int64(max(0, h.timeout-time.Since(h.lastBusy)+time.Second-1) / time.Second)
		info.Remaining = &seconds
	}
	return info
}
