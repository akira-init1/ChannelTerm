package app

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

const (
	agentActivityHistoryLimit  = 512
	agentActivityRelationLimit = 2048
	agentActivityRelationTTL   = 24 * time.Hour
)

// AgentCallStatus is the outcome of a single dispatched tool call.
type AgentCallStatus string

const (
	// AgentCallRunning indicates that the dispatcher is still executing the call.
	AgentCallRunning AgentCallStatus = "running"
	// AgentCallCompleted indicates that the tool returned a successful response.
	AgentCallCompleted AgentCallStatus = "completed"
	// AgentCallFailed indicates that the tool returned an error.
	AgentCallFailed AgentCallStatus = "failed"
	// AgentCallCancelled indicates that execution was cancelled.
	AgentCallCancelled AgentCallStatus = "cancelled"
	// AgentCallTimeout indicates that execution reached a deadline.
	AgentCallTimeout AgentCallStatus = "timeout"
)

// Valid reports whether s is a supported call status.
func (s AgentCallStatus) Valid() bool {
	switch s {
	case AgentCallRunning, AgentCallCompleted, AgentCallFailed, AgentCallCancelled, AgentCallTimeout:
		return true
	}
	return false
}

// AgentOperationDetails admits only display-safe fields. Enum values must be
// selected from tool-owned constants. Device is a resolved serial device name.
type AgentOperationDetails struct {
	Action         string `json:"action,omitempty"`
	Kind           string `json:"kind,omitempty"`
	Device         string `json:"device,omitempty"`
	Baud           int    `json:"baud,omitempty"`
	Transport      string `json:"transport,omitempty"`
	Direction      string `json:"direction,omitempty"`
	TimeoutMS      int64  `json:"timeout_ms,omitempty"`
	RequestedBytes int64  `json:"requested_bytes,omitempty"`
	BytesRead      *int64 `json:"bytes_read,omitempty"`
	BytesWritten   *int64 `json:"bytes_written,omitempty"`
	SizeBytes      *int64 `json:"size_bytes,omitempty"`
	Count          *int64 `json:"count,omitempty"`
	ExitCode       *int64 `json:"exit_code,omitempty"`
}

// AgentCallProgress projects existing transfer evidence. A zero total denotes
// an unknown total. JobState is separate from the tool's call outcome.
type AgentCallProgress struct {
	Bytes    int64  `json:"bytes"`
	Total    int64  `json:"total_bytes,omitempty"`
	JobState string `json:"job_state,omitempty"`
}

// AgentCallActivity is a credential-free snapshot of one MCP invocation.
type AgentCallActivity struct {
	CallID           string                `json:"call_id"`
	AgentID          string                `json:"agent_id"`
	DisplayName      string                `json:"display_name"`
	ChannelID        string                `json:"channel_id,omitempty"`
	SessionID        string                `json:"session_id,omitempty"`
	ToolName         string                `json:"tool_name"`
	OperationDetails AgentOperationDetails `json:"operation_details"`
	StartedAt        time.Time             `json:"started_at"`
	FinishedAt       time.Time             `json:"finished_at,omitzero"`
	Status           AgentCallStatus       `json:"status"`
	DurationMS       int64                 `json:"duration_ms"`
	Progress         AgentCallProgress     `json:"progress,omitzero"`
	TransferID       string                `json:"-"`
}

// AgentChannelUse records the most recent observed use of one Channel by an Agent.
type AgentChannelUse struct {
	AgentID      string    `json:"agent_id"`
	ChannelID    string    `json:"channel_id,omitempty"`
	SessionID    string    `json:"session_id"`
	LastActiveAt time.Time `json:"last_active_at"`
}

// AgentActivityQuery selects call and relationship pages. Cursors are exclusive
// and scoped to a list; filters should stay fixed while paging.
type AgentActivityQuery struct {
	AgentID, ChannelID, SessionID           string
	Status                                  AgentCallStatus
	Limit                                   int
	RunningBefore, RecentBefore, UsesBefore string
}

// AgentActivitySnapshot describes one bounded view of the Host tracker.
type AgentActivitySnapshot struct {
	ObservedAt  time.Time           `json:"observed_at"`
	Running     []AgentCallActivity `json:"running"`
	Recent      []AgentCallActivity `json:"recent"`
	Uses        []AgentChannelUse   `json:"uses"`
	RunningNext string              `json:"running_next,omitempty"`
	RecentNext  string              `json:"recent_next,omitempty"`
	UsesNext    string              `json:"uses_next,omitempty"`
}

// AddTransferProgress refreshes linked calls from the existing transfer
// coordinator. A retained call keeps its last known snapshot after eviction.
func (s *AgentActivitySnapshot) AddTransferProgress(transfers []TransferSummary) {
	byID := make(map[string]TransferSummary, len(transfers))
	for _, transfer := range transfers {
		byID[transfer.ID] = transfer
	}
	for _, calls := range [][]AgentCallActivity{s.Running, s.Recent} {
		for i := range calls {
			call := &calls[i]
			if transfer, ok := byID[call.TransferID]; ok && transfer.Client.ID == call.AgentID {
				call.Progress = agentTransferProgress(transfer.Bytes, transfer.TotalBytes, transfer.State)
				if transfer.TotalBytes > 0 {
					size := transfer.TotalBytes
					call.OperationDetails.SizeBytes = &size
				}
			} else if call.TransferID != "" && call.Progress.JobState == "running" {
				// The transfer coordinator evicts only ended jobs. Without its
				// snapshot, the call cannot assert the final transfer outcome.
				call.Progress.JobState = ""
			}
		}
	}
}

func agentTransferProgress(bytes, total int64, state string) AgentCallProgress {
	switch state {
	case "running", "completed", "cancelled", "failed":
	default:
		state = ""
	}
	return AgentCallProgress{Bytes: max(0, bytes), Total: max(0, total), JobState: state}
}

// ObserveAgentTransfer links the exact accepted transfer and its public
// progress. It does not follow the worker or retain its private request.
func ObserveAgentTransfer(ctx context.Context, status TransferStatus) {
	observeAgentTarget(ctx, status.SessionID, status.activityChannelID)
	UpdateAgentActivity(ctx, func(call *AgentCallActivity) {
		call.TransferID = status.ID
		call.Progress = agentTransferProgress(status.Bytes, status.TotalBytes, status.State)
		if status.TotalBytes > 0 {
			size := status.TotalBytes
			call.OperationDetails.SizeBytes = &size
		}
	})
}

type agentChannelKey struct{ agent, channel, session string }

// AgentActivityTracker owns volatile call and relationship observations for one
// Host. Its mutex never spans a tool call, network request or terminal I/O.
type AgentActivityTracker struct {
	mu          sync.Mutex
	clock       func() time.Time
	running     map[string]AgentCallActivity
	history     []AgentCallActivity
	historyNext int
	uses        map[agentChannelKey]time.Time
}

// NewAgentActivityTracker creates an empty Host-local tracker.
func NewAgentActivityTracker() *AgentActivityTracker {
	return &AgentActivityTracker{clock: time.Now, running: make(map[string]AgentCallActivity), uses: make(map[agentChannelKey]time.Time)}
}

type agentActivityTrackerKey struct{}
type agentActivityCallKey struct{}
type agentActivityCall struct {
	tracker *AgentActivityTracker
	id      string
}

// WithAgentActivityTracker connects trusted Host composition to MCP dispatch.
func WithAgentActivityTracker(ctx context.Context, tracker *AgentActivityTracker) context.Context {
	return context.WithValue(ctx, agentActivityTrackerKey{}, tracker)
}

// BeginAgentActivity observes an authenticated Agent call and returns an
// idempotent finish function. Other callers retain their existing provenance.
func BeginAgentActivity(ctx context.Context, name string) (context.Context, func(AgentCallStatus)) {
	t, _ := ctx.Value(agentActivityTrackerKey{}).(*AgentActivityTracker)
	client := ClientIdentityFromContext(ctx)
	if t == nil || client.Kind != "agent" || client.ID == "" {
		return ctx, func(AgentCallStatus) {}
	}
	id := "CALL-" + rand.Text()
	call := agentActivityCall{tracker: t, id: id}
	t.mu.Lock()
	t.running[id] = AgentCallActivity{CallID: id, AgentID: client.ID, DisplayName: client.Name, ToolName: name, StartedAt: t.clock().UTC(), Status: AgentCallRunning}
	t.mu.Unlock()
	return context.WithValue(ctx, agentActivityCallKey{}, call), call.finish
}

func (c agentActivityCall) finish(status AgentCallStatus) {
	t := c.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	record, ok := t.running[c.id]
	if !ok {
		return
	}
	delete(t.running, c.id)
	record.FinishedAt = t.clock().UTC()
	record.Status = status
	t.touch(record, record.FinishedAt)
	if len(t.history) < agentActivityHistoryLimit {
		t.history = append(t.history, record)
		return
	}
	t.history[t.historyNext] = record
	t.historyNext = (t.historyNext + 1) % agentActivityHistoryLimit
}

// ObservingAgentCall reports whether ctx carries a tracked call.
func ObservingAgentCall(ctx context.Context) bool {
	_, ok := ctx.Value(agentActivityCallKey{}).(agentActivityCall)
	return ok
}

// UpdateAgentActivity applies a bounded, typed observation while the call is
// live. The callback must only update the passed record and must not retain it.
func UpdateAgentActivity(ctx context.Context, update func(*AgentCallActivity)) {
	c, ok := ctx.Value(agentActivityCallKey{}).(agentActivityCall)
	if !ok {
		return
	}
	t := c.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	if record, ok := t.running[c.id]; ok {
		update(&record)
		t.running[c.id] = record
	}
}

// ObserveAgentSession binds a Session ID obtained from a successful lookup or
// a retained operation. The first actual target survives closing/reconnecting.
func ObserveAgentSession(ctx context.Context, id string) {
	observeAgentTarget(ctx, id, "")
}

// Bind activity to the exact registration used by the operation. A later call
// on a reused Session ID cannot change the saved Channel in a retained record.
func (a *Application) observeAgentRegistration(ctx context.Context, id, ref string) {
	if ObservingAgentCall(ctx) {
		observeAgentTarget(ctx, id, a.manager.BoundResourceID(id, ref))
	}
}

func observeAgentTarget(ctx context.Context, id, channelID string) {
	c, ok := ctx.Value(agentActivityCallKey{}).(agentActivityCall)
	if !ok || id == "" || len(id) > 512 || !utf8.ValidString(id) || strings.ContainsFunc(id, unicode.IsControl) {
		return
	}
	t := c.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	if record, ok := t.running[c.id]; ok && record.SessionID == "" {
		record.SessionID, record.ChannelID = id, channelID
		t.running[c.id] = record
		t.touch(record, t.clock().UTC())
	}
}

// activitySession observes the very lookup that supplies the use case with
// its Session. An earlier probe could refer to a different registration.
func (a *Application) activitySession(ctx context.Context, identifier string) (session.Session, error) {
	terminal, _, err := a.activityRegistration(ctx, identifier)
	return terminal, err
}

// Resolve the stream and its immutable registration together before queuing
// work. A second lookup by opaque ID could select a reconnected device.
func (a *Application) activityRegistration(ctx context.Context, identifier string) (session.Session, string, error) {
	if a == nil || a.manager == nil {
		return nil, "", ErrNilApplicationManager
	}
	t, ref, ok := a.manager.GetWithReference(strings.TrimSpace(identifier))
	if !ok || !a.matchesRequestRegistration(ctx, ref) {
		return nil, "", ErrSessionNotFound
	}
	a.observeAgentRegistration(ctx, t.ID(), ref)
	return t, ref, nil
}

func (t *AgentActivityTracker) touch(record AgentCallActivity, now time.Time) {
	if record.SessionID == "" {
		return
	}
	key := agentChannelKey{record.AgentID, record.ChannelID, record.SessionID}
	if _, exists := t.uses[key]; !exists && len(t.uses) >= agentActivityRelationLimit {
		var oldest agentChannelKey
		var at time.Time
		for candidate, last := range t.uses {
			if at.IsZero() || last.Before(at) {
				oldest, at = candidate, last
			}
		}
		delete(t.uses, oldest)
	}
	t.uses[key] = now
}

// Snapshot returns a bounded page for each section. Status filters affect calls,
// while the identity and resource filters also affect Channel relationships.
func (t *AgentActivityTracker) Snapshot(q AgentActivityQuery) AgentActivitySnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clock().UTC()
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	running := newAgentPage[AgentCallActivity](limit, q.RunningBefore)
	recent := newAgentPage[AgentCallActivity](limit, q.RecentBefore)
	uses := newAgentPage[AgentChannelUse](limit, q.UsesBefore)
	add := func(record AgentCallActivity, page *agentPage[AgentCallActivity], start bool) {
		if !q.matches(record.AgentID, record.ChannelID, record.SessionID) || q.Status != "" && q.Status != record.Status {
			return
		}
		ended, order := record.FinishedAt, record.FinishedAt
		if start {
			ended, order = now, record.StartedAt
		}
		record.DurationMS = max(0, ended.Sub(record.StartedAt).Milliseconds())
		page.add(agentOrderKey(order, record.CallID), record)
	}
	for _, record := range t.running {
		add(record, &running, true)
	}
	for _, record := range t.history {
		add(record, &recent, false)
	}
	for key, at := range t.uses {
		if now.Sub(at) >= agentActivityRelationTTL {
			delete(t.uses, key)
			continue
		}
		if q.matches(key.agent, key.channel, key.session) {
			uses.add(agentOrderKey(at, key.agent+"/"+key.channel+"/"+key.session), AgentChannelUse{key.agent, key.channel, key.session, at})
		}
	}
	out := AgentActivitySnapshot{ObservedAt: now}
	out.Running, out.RunningNext = running.values()
	out.Recent, out.RecentNext = recent.values()
	out.Uses, out.UsesNext = uses.values()
	return out
}

func (q AgentActivityQuery) matches(agent, channelID, sessionID string) bool {
	return (q.AgentID == "" || q.AgentID == agent) &&
		(q.ChannelID == "" || q.ChannelID == channelID) &&
		(q.SessionID == "" || q.SessionID == sessionID)
}

func agentOrderKey(at time.Time, id string) string {
	return at.UTC().Format("2006-01-02T15:04:05.000000000Z") + "/" + id
}

type agentPageEntry[T any] struct {
	key   string
	value T
}
type agentPage[T any] struct {
	limit   int
	before  string
	entries []agentPageEntry[T]
	more    bool
}

func newAgentPage[T any](limit int, before string) agentPage[T] {
	return agentPage[T]{limit: limit, before: before, entries: make([]agentPageEntry[T], 0, limit)}
}

func (p *agentPage[T]) add(key string, value T) {
	if p.before != "" && key >= p.before {
		return
	}
	i, _ := slices.BinarySearchFunc(p.entries, key, func(a agentPageEntry[T], b string) int { return strings.Compare(b, a.key) })
	if len(p.entries) == p.limit {
		p.more = true
		if i == p.limit {
			return
		}
		p.entries = p.entries[:p.limit-1]
	}
	p.entries = slices.Insert(p.entries, i, agentPageEntry[T]{key, value})
}

func (p *agentPage[T]) values() ([]T, string) {
	values := make([]T, len(p.entries))
	for i, entry := range p.entries {
		values[i] = entry.value
	}
	if p.more {
		return values, p.entries[len(p.entries)-1].key
	}
	return values, ""
}
