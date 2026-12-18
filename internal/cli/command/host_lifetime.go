package command

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
)

const hostSourceEnv = "CHANNELTERM_INTERNAL_HOST_SOURCE"

const hostStartupTimeout = 8 * time.Second

// hostLifetime serializes idle shutdown against both MCP calls and local SSH
// setup. The lock is never held during tool execution or network operations.
type hostLifetime struct {
	app                   *app.Application
	source                string
	started               time.Time
	timeout               time.Duration
	agentTimeout          time.Duration
	wake                  chan struct{}
	awaitingOpen          bool
	mu                    sync.Mutex
	active                int
	opening               int
	keepDetached, reaping bool
	sessions              map[string]*sessionUsage
	lastBusy              time.Time
	stopping              bool
}

func newHostLifetime(a *app.Application, settings config.Host, source string) *hostLifetime {
	now := time.Now()
	h := &hostLifetime{app: a, started: now, lastBusy: now, source: source, keepDetached: settings.KeepDetached, sessions: make(map[string]*sessionUsage)}
	switch h.source {
	case "cli", "agent":
		h.timeout = time.Duration(settings.IdleSeconds()) * time.Second
		h.agentTimeout = time.Duration(settings.AgentIdleSeconds()) * time.Second
		h.awaitingOpen = h.timeout == 0 || source == "agent"
		if h.timeout == 0 {
			h.wake = make(chan struct{}, 1)
		}
	case "autostart":
	default:
		h.source = "manual"
	}
	return h
}

func (h *hostLifetime) automatic() bool {
	return h.source == "cli" || h.source == "agent"
}

// Only the initial empty Host inherits the launcher's startup window.
func (h *hostLifetime) emptyHostDelay() time.Duration {
	if h.awaitingOpen {
		if h.source == "agent" {
			return h.agentTimeout
		}
		if h.timeout == 0 {
			return hostStartupTimeout
		}
	}
	return h.timeout
}

// Status and expiry must use the same clock for each Session.
func (h *hostLifetime) sessionIdleDelay(u *sessionUsage) time.Duration {
	switch u.pending {
	case agentOpen:
		return h.agentTimeout
	case terminalOpen:
		return hostStartupTimeout
	default:
		return h.timeout
	}
}

// Coalesce concurrent releases. Only zero-delay Hosts need to wake between
// ticks. The watcher rechecks all activity before closing anything.
func (h *hostLifetime) notifyIdle() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// The first local terminal permanently ends the initial open policy.
type openOrigin uint8

const (
	noPendingOpen openOrigin = iota
	terminalOpen
	agentOpen
)

// Session usage is keyed by full ID. A stopped or reused short reference must
// never inherit another connection's Keep setting or its open terminals.
type sessionUsage struct {
	terminals     int
	calls         map[*sessionCall]struct{}
	kept, closing bool
	everAttached  bool
	pending       openOrigin
	lastBusy      time.Time
}

// A terminal's own output polls must be cancellable without triggering a
// warning every time the user leaves.
type sessionCall struct {
	cancel context.CancelFunc
	task   bool
}

func (u *sessionUsage) hasTask() bool {
	for call := range u.calls {
		if call.task {
			return true
		}
	}
	return false
}

func (h *hostLifetime) usage(id string) *sessionUsage {
	u := h.sessions[id]
	if u == nil {
		u = &sessionUsage{lastBusy: time.Now()}
		h.sessions[id] = u
	}
	return u
}

// A local terminal holds an authenticated control socket. EOF releases this
// exact registration even when the window closes without sending detach.
func (h *hostLifetime) terminal(id string) (func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	u := h.live(id)
	if u == nil {
		return nil, false
	}
	u.everAttached = true
	u.pending = noPendingOpen
	h.awaitingOpen = false
	u.terminals++
	return func() {
		h.mu.Lock()
		u.terminals--
		u.lastBusy = time.Now()
		h.lastBusy = u.lastBusy
		pending := h.reserveDetachLocked(u)
		h.mu.Unlock()
		for _, cancel := range pending {
			cancel()
		}
		h.notifyIdle()
	}, true
}

// reserveDetachLocked applies the same zero-delay policy to the last terminal
// leaving and to removal of its temporary Keep. Seal admission before unlock,
// then cancel the captured calls outside the lock. Agent-only Sessions retain
// their own idle period until a terminal has actually joined.
func (h *hostLifetime) reserveDetachLocked(u *sessionUsage) []context.CancelFunc {
	if !u.everAttached || u.terminals != 0 || !h.automatic() || h.timeout != 0 || h.keepDetached || u.kept {
		return nil
	}
	u.closing = true
	var pending []context.CancelFunc
	for call := range u.calls {
		pending = append(pending, call.cancel)
	}
	return pending
}

func (h *hostLifetime) live(id string) *sessionUsage {
	if h.stopping || id == "" {
		return nil
	}
	for _, s := range h.app.ListSessions() {
		if s.ID == id && s.State == session.StateOpen {
			u := h.usage(id)
			if !u.closing {
				return u
			}
		}
	}
	return nil
}

// beginKeepChange keeps the control socket alive until the caller finishes
// its reply. A cancelled tool may wake the watcher before the reply is sent.
// The Session itself can still close immediately.
func (h *hostLifetime) beginKeepChange(id string, keep bool) (finish func(), ok bool) {
	h.mu.Lock()
	u := h.live(id)
	if u == nil {
		h.mu.Unlock()
		return nil, false
	}
	h.active++
	wasKept := u.kept
	u.kept = keep
	if u.pending == terminalOpen {
		u.pending = noPendingOpen
	}
	h.awaitingOpen = false
	u.lastBusy = time.Now()
	h.lastBusy = u.lastBusy
	var pending []context.CancelFunc
	if wasKept && !keep {
		pending = h.reserveDetachLocked(u)
	}
	h.mu.Unlock()
	for _, cancel := range pending {
		cancel()
	}
	return func() {
		h.mu.Lock()
		h.active--
		h.mu.Unlock()
		h.notifyIdle()
	}, true
}

// Serial or SSH opens can reuse a Session whose ID is unknown until the call
// completes. Exclude independent expiry while that decision is in progress.
func (h *hostLifetime) enter() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping || h.reaping {
		return false
	}
	h.opening++
	return true
}

func (h *hostLifetime) opened(id string, origin openOrigin, reused bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id != "" {
		// Persistent Hosts do not run the idle ticker. Drop old state on open
		// so repeated connect/close cycles cannot accumulate stale IDs.
		if !h.automatic() {
			h.prune()
		}
		u := h.usage(id)
		// Reuse can finish before the original open returns. Only the
		// creator sets the initial timer, and registration always wins.
		if h.automatic() && !reused && !u.everAttached {
			if origin == agentOpen {
				u.pending = agentOpen
			} else if h.timeout == 0 && !u.kept {
				u.pending = terminalOpen
			}
		}
		u.lastBusy = time.Now()
	}
}

func (h *hostLifetime) prune() {
	live := make(map[string]bool)
	for _, s := range h.app.ListSessions() {
		live[s.ID] = true
	}
	for id := range h.sessions {
		if !live[id] {
			delete(h.sessions, id)
		}
	}
}

func (h *hostLifetime) leave() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.opening--
	h.awaitingOpen = false
	h.lastBusy = time.Now()
	h.notifyIdle()
}

func (h *hostLifetime) reason(id string, u *sessionUsage) string {
	switch {
	case u.closing:
		return "closing"
	case u.terminals > 0:
		return "terminal attached"
	case len(u.calls) > 0:
		return "tool running"
	case h.app.HasSessionWork(id):
		return "transfer, lease or debug"
	case u.kept:
		return "session kept"
	case h.keepDetached:
		return "keep-detached enabled"
	}
	return ""
}

// Reserve expired IDs under the same lock as new attachments and tool calls.
// Release it before closing physical channels. An empty Host can stop on this
// same tick, after rechecking membership and any intervening work.
func (h *hostLifetime) expire(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping || !h.automatic() || h.reaping {
		return false
	}
	var expired []string
	live := make(map[string]bool)
	for _, s := range h.app.ListSessions() {
		if s.State == session.StateClosed || s.State == session.StateFailed {
			continue
		}
		live[s.ID] = true
		u := h.usage(s.ID)
		if u.closing {
			expired = append(expired, s.ID)
			continue
		}
		if h.opening > 0 {
			continue
		}
		if s.State != session.StateOpen || h.reason(s.ID, u) != "" {
			u.lastBusy = now
			h.lastBusy = now
			continue
		}
		if now.Sub(u.lastBusy) >= h.sessionIdleDelay(u) {
			u.closing = true
			expired = append(expired, s.ID)
		}
	}
	for id := range h.sessions {
		if !live[id] {
			delete(h.sessions, id)
		}
	}
	if len(expired) > 0 {
		h.reaping = true
		h.mu.Unlock()
		for _, id := range expired {
			// CloseSession removes the ID before closing the channel. A
			// concurrent explicit close may already have removed it.
			_, _ = h.app.CloseSession(id)
		}
		h.mu.Lock()
		h.reaping = false
		for _, id := range expired {
			delete(h.sessions, id)
		}
	}
	if h.active != 0 || h.opening != 0 {
		return false
	}
	// Expiry of the final Session already paid its own idle delay.
	if len(expired) == 0 && now.Sub(h.lastBusy) < h.emptyHostDelay() {
		return false
	}
	if h.app.HasPendingWork() {
		h.lastBusy = now
		return false
	}
	retained := make(map[string]session.SessionMetadata)
	for _, s := range h.app.ListSessions() {
		if s.State != session.StateClosed && s.State != session.StateFailed {
			return false
		}
		retained[s.ID] = s.Metadata
	}
	if !h.app.BeginShutdown(retained) {
		return false
	}
	h.stopping = true
	return true
}

func (h *hostLifetime) watch(ctx context.Context, stop context.CancelFunc) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-h.wake:
		}
		if h.expire(time.Now()) {
			stop()
			return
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
	h := t.lifetime
	name := t.Name()
	if name == "terminal_open_serial" || name == "terminal_open_ssh" {
		if !h.enter() {
			return nil, errors.New("Host is closing a Session")
		}
		defer h.leave()
		result, err := t.Tool.Call(ctx, input)
		if err == nil {
			id, _ := result["session_id"].(string)
			reused, _ := result["reused"].(bool)
			origin := agentOpen
			if name == "terminal_open_serial" && mcp.TerminalHandoff(ctx) {
				origin = terminalOpen
			}
			h.opened(id, origin, reused)
		}
		return result, err
	}
	var args struct {
		ID string `json:"session_id"`
	}
	_ = json.Unmarshal(input, &args)
	id := strings.TrimSpace(args.ID)
	h.mu.Lock()
	if h.stopping {
		h.mu.Unlock()
		return nil, errors.New("Host is shutting down")
	}
	var u *sessionUsage
	var call *sessionCall
	if id != "" {
		for _, s := range h.app.ListSessions() {
			if s.ID == id || s.Metadata.Reference == id {
				u = h.usage(s.ID)
				if u.closing {
					h.mu.Unlock()
					return nil, errors.New("Session is closing")
				}
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				call = &sessionCall{cancel: cancel, task: true}
				switch name {
				case "terminal_wait", "terminal_read", "terminal_wait_activity", "terminal_read_activity",
					"terminal_session_events", "terminal_session_attach", "terminal_session_detach":
					call.task = false
				}
				if u.calls == nil {
					u.calls = make(map[*sessionCall]struct{})
				}
				u.calls[call] = struct{}{}
				break
			}
		}
	}
	h.active++
	h.mu.Unlock()
	if call != nil {
		defer call.cancel()
	}
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.active--
		h.lastBusy = time.Now()
		if u != nil {
			delete(u.calls, call)
			u.lastBusy = h.lastBusy
		}
		if u == nil || u.terminals == 0 {
			h.notifyIdle()
		}
	}()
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
	AgentIdleTimeout int64                     `json:"agent_idle_timeout_seconds,omitempty"`
	Source           string                    `json:"source"`
	Uptime           int64                     `json:"uptime_seconds"`
	IdleTimeout      int64                     `json:"idle_timeout_seconds"`
	Remaining        *int64                    `json:"idle_remaining_seconds"`
	KeepDetached     bool                      `json:"keep_detached"`
	Reason           string                    `json:"idle_reason,omitempty"`
	ActiveCalls      int                       `json:"active_calls"`
	Usage            map[string]sessionRuntime `json:"usage"`
}

// Only on-demand Hosts with no grace period release work on terminal loss.
func (r *hostRuntimeInfo) immediate() bool {
	return r != nil && (r.Source == "cli" || r.Source == "agent") && r.IdleTimeout == 0
}

type sessionRuntime struct {
	Busy      bool   `json:"busy,omitempty"`
	Terminals int    `json:"terminals"`
	Kept      bool   `json:"kept"`
	Reason    string `json:"reason,omitempty"`
	Remaining *int64 `json:"idle_remaining_seconds"`
}

func remainingSeconds(deadline time.Time) *int64 {
	seconds := int64(max(0, time.Until(deadline)+time.Second-1) / time.Second)
	return &seconds
}

func (h *hostLifetime) info() *hostRuntimeInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	info := &hostRuntimeInfo{
		Source: h.source, Uptime: int64(time.Since(h.started) / time.Second),
		AgentIdleTimeout: int64(h.agentTimeout / time.Second), IdleTimeout: int64(h.timeout / time.Second), KeepDetached: h.keepDetached,
		ActiveCalls: h.active + h.opening, Usage: map[string]sessionRuntime{},
	}
	var latest time.Time
	for _, s := range h.app.ListSessions() {
		if s.State == session.StateClosed || s.State == session.StateFailed {
			continue
		}
		u := h.usage(s.ID)
		row := sessionRuntime{Busy: u.hasTask() || h.app.HasSessionWork(s.ID), Kept: u.kept, Terminals: u.terminals, Reason: h.reason(s.ID, u)}
		if h.opening > 0 && row.Reason == "" {
			row.Reason = "opening session"
		}
		if row.Reason == "" && u.pending == terminalOpen && time.Since(u.lastBusy) < hostStartupTimeout {
			row.Reason = "waiting for first terminal"
		}
		if h.automatic() && row.Reason == "" {
			deadline := u.lastBusy.Add(h.sessionIdleDelay(u))
			row.Remaining = remainingSeconds(deadline)
			if deadline.After(latest) {
				latest = deadline
			}
		}
		if row.Reason != "" && (info.Reason == "" || u.terminals > 0) {
			info.Reason = row.Reason
		}
		info.Usage[s.ID] = row
	}
	switch {
	case !h.automatic():
		info.Reason = "disabled"
	case h.opening != 0:
		info.Reason = "opening session"
	case info.Reason != "":
		// Prefer the reason attached to the Session over a generic call count.
	case h.active > 0:
		info.Reason = "tool running"
	case h.app.HasPendingWork():
		info.Reason = "transfer, lease or debug"
	case h.source == "cli" && h.awaitingOpen && time.Since(h.lastBusy) < hostStartupTimeout:
		info.Reason = "waiting for first open"
	default:
		if latest.IsZero() {
			latest = h.lastBusy.Add(h.emptyHostDelay())
		}
		info.Remaining = remainingSeconds(latest)
	}
	return info
}
