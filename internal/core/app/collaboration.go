package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// ErrCollaborationRequired denies a submission outside its original human approval.
var ErrCollaborationRequired = fmt.Errorf("%w: an active Agent collaboration for this operation and registration is required", ErrClientPermissionDenied)

// CollaborationRequest identifies an operator action. Start selects exactly one
// live registration and the independently granted terminal effects to approve.
type CollaborationRequest struct {
	Action       string   `json:"action"`
	ID           string   `json:"id,omitempty"`
	AgentID      string   `json:"agent_id,omitempty"`
	ChannelID    string   `json:"channel_id,omitempty"`
	SessionID    string   `json:"session_id,omitempty"`
	Registration string   `json:"registration_generation,omitempty"`
	Effects      []string `json:"effects,omitempty"`
	Duration     string   `json:"duration,omitempty"`
	Issuance     string   `json:"expected_issuance,omitempty"`
}

// Collaboration is the operator's Host-local approval receipt. Its ID selects
// a record for management and conveys no private operation ownership.
type Collaboration struct {
	ID           string     `json:"id"`
	AgentID      string     `json:"agent_id"`
	Issuance     string     `json:"credential_generation"`
	ApprovedBy   string     `json:"approved_by"`
	ChannelID    string     `json:"channel_id,omitempty"`
	SessionID    string     `json:"session_id"`
	Registration string     `json:"registration_generation"`
	Effects      []string   `json:"effects"`
	State        string     `json:"state"`
	Started      time.Time  `json:"started"`
	Deadline     *time.Time `json:"deadline,omitempty"`
}

type collaborationRecord struct {
	Collaboration
	ref       string
	grants    map[string]*terminalGrant
	window    context.Context
	cancel    context.CancelFunc
	interrupt context.CancelCauseFunc
	revision  uint64
}

// The access lock serializes approvals with registration, grants and Channel
// vetoes. An admission captures the revision at authenticated ingress.
func (p *connectionAccess) changeCollaboration(r *collaborationRecord, state string) {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	p.collabRevision++
	r.revision = p.collabRevision
	r.State = state
	if state == "active" {
		var lifetime context.Context
		if r.Deadline == nil {
			lifetime, r.cancel = context.WithCancel(context.Background())
		} else {
			lifetime, r.cancel = context.WithDeadlineCause(context.Background(), *r.Deadline, ErrCollaborationRequired)
		}
		r.window, r.interrupt = context.WithCancelCause(lifetime)
	}
}

func (a *Application) refreshCollaboration(r *collaborationRecord) {
	if r.State == "ended" {
		return
	}
	generation, id := a.manager.RegistrationIdentity(r.SessionID, r.ref)
	if generation != r.Registration || id != r.ChannelID || r.Deadline != nil && !time.Now().Before(*r.Deadline) {
		a.access.changeCollaboration(r, "ended")
		return
	}
	r.Effects = slices.DeleteFunc(r.Effects, func(effect string) bool { return r.grants[effect].revoked() })
	if len(r.Effects) == 0 {
		a.access.changeCollaboration(r, "ended")
	}
}

func (r *collaborationRecord) receipt() Collaboration {
	view := r.Collaboration
	view.Effects = slices.Clone(r.Effects)
	if r.Deadline != nil {
		deadline := *r.Deadline
		view.Deadline = &deadline
	}
	return view
}

// ManageCollaborations starts, inspects or invalidates human approvals. Paused
// scopes still reserve their match so resume cannot introduce ambiguity.
func (a *Application) ManageCollaborations(ctx context.Context, store config.ClientStore, q CollaborationRequest) ([]Collaboration, error) {
	if err := CheckHostManagement(ctx); err != nil {
		return nil, err
	}
	if q.Action == "start" {
		work, finish, err := a.beginHostWork(ctx, "")
		if err != nil {
			return nil, err
		}
		defer finish()
		ctx = work
		a.access.mu.Lock()
		revision := a.access.collabRevision
		a.access.mu.Unlock()
		authority, err := store.AgentGrantAuthority(ctx, q.AgentID, q.Issuance)
		if err != nil || !authority.WriteAllowed {
			return nil, ErrClientPermissionDenied
		}
		return a.startCollaboration(context.WithValue(ctx, approvalRevisionKey{}, revision), q, authority.Generation)
	}
	if q.AgentID != "" || q.ChannelID != "" || q.SessionID != "" || q.Registration != "" || len(q.Effects) != 0 || q.Duration != "" || q.Issuance != "" {
		return nil, errors.New("scope and duration apply only to start")
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	if q.Action == "list" && q.ID == "" {
		list := make([]Collaboration, 0, len(p.collabs))
		for _, r := range p.collabs {
			a.refreshCollaboration(r)
			list = append(list, r.receipt())
		}
		slices.SortFunc(list, func(x, y Collaboration) int { return strings.Compare(x.ID, y.ID) })
		return list, nil
	}
	r := p.collabs[q.ID]
	if r == nil {
		return nil, errors.New("unknown collaboration")
	}
	a.refreshCollaboration(r)
	switch q.Action {
	case "status":
	case "end":
		if r.State != "ended" {
			p.changeCollaboration(r, "ended")
		}
	case "pause":
		if r.State != "active" {
			return nil, errors.New("expected active collaboration")
		}
		p.changeCollaboration(r, "paused")
	case "resume":
		if r.State != "paused" {
			return nil, errors.New("expected paused collaboration")
		}
		key := a.connectionFor(r.ref)
		if p.blocked[key] {
			return nil, ErrManualOnly
		}
		if err := p.channelAdmissionLocked(ctx, r.ChannelID, key); err != nil {
			return nil, err
		}
		p.changeCollaboration(r, "active")
	default:
		return nil, errors.New("unknown collaboration action")
	}
	return []Collaboration{r.receipt()}, nil
}

func (a *Application) startCollaboration(ctx context.Context, q CollaborationRequest, issuance string) ([]Collaboration, error) {
	if q.ID != "" || !config.ValidClientID(q.AgentID) || (q.ChannelID == "") == (q.SessionID == "") || q.Registration == "" || len(q.Effects) == 0 || len(q.Effects) > 2 {
		return nil, errors.New("start requires an Agent, one target, its registration generation and terminal effects")
	}
	effects := slices.Clone(q.Effects)
	slices.Sort(effects)
	for i, effect := range effects {
		if effect != "terminal.exec" && effect != "terminal.write" || i > 0 && effect == effects[i-1] {
			return nil, errors.New("expected independent terminal.exec or terminal.write effects")
		}
	}
	var deadline *time.Time
	now := time.Now().UTC()
	if q.Duration != "manual" {
		duration := time.Hour
		if q.Duration != "" && q.Duration != "fixed" {
			var err error
			duration, err = time.ParseDuration(q.Duration)
			if err != nil || duration <= 0 {
				return nil, errors.New("expected fixed, a positive Go duration or manual")
			}
		}
		end := now.Add(duration)
		deadline = &end
	}
	a.masterValve.mu.Lock()
	defer a.masterValve.mu.Unlock()
	if a.masterValve.window == nil {
		return nil, ErrValveClosed
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	ref := ""
	if revision, ok := ctx.Value(approvalRevisionKey{}).(uint64); ok && revision != p.collabRevision {
		return nil, errors.New("Host approvals changed while resolving the Agent; inspect current access")
	}
	if q.ChannelID != "" {
		b := p.bindings[q.ChannelID]
		ref, q.SessionID = b.reference, b.sessionID
	} else {
		ref, _ = a.manager.Reference(q.SessionID)
	}
	generation, id := a.manager.RegistrationIdentity(q.SessionID, ref)
	if ref == "" || generation != q.Registration || q.ChannelID != "" && id != q.ChannelID {
		return nil, ErrChannelNotOwned
	}
	key := a.connectionFor(ref)
	if p.blocked[key] || p.channelAdmissionLocked(ctx, id, key) != nil {
		return nil, ErrClientPermissionDenied
	}
	r := &collaborationRecord{
		Collaboration: Collaboration{
			ID: "CA-" + rand.Text(), AgentID: q.AgentID, Issuance: issuance,
			ApprovedBy: ClientIdentityFromContext(ctx).ID, ChannelID: id, SessionID: q.SessionID,
			Registration: generation, Effects: effects, Started: now, Deadline: deadline,
		},
		ref: ref, grants: make(map[string]*terminalGrant),
	}
	for _, effect := range effects {
		grant := p.terminalPolicies[ref].grant(q.AgentID, issuance, terminalEffect(strings.TrimPrefix(effect, "terminal.")))
		if grant == nil || grant.revoked() {
			return nil, ErrClientPermissionDenied
		}
		r.grants[effect] = grant
	}
	var oldest *collaborationRecord
	for _, other := range p.collabs {
		a.refreshCollaboration(other)
		if other.State == "ended" {
			if oldest == nil || other.Started.Before(oldest.Started) {
				oldest = other
			}
			continue
		}
		if other.ref == ref && other.Issuance == r.Issuance && other.AgentID == q.AgentID {
			for _, effect := range effects {
				if slices.Contains(other.Effects, effect) {
					return nil, errors.New("overlapping Agent collaboration")
				}
			}
		}
	}
	if len(p.collabs) >= 256 {
		if oldest == nil {
			return nil, errors.New("active collaboration limit reached")
		}
		delete(p.collabs, oldest.ID)
	}
	if p.collabs == nil {
		p.collabs = make(map[string]*collaborationRecord)
	}
	p.changeCollaboration(r, "active")
	p.collabs[r.ID] = r
	return []Collaboration{r.receipt()}, nil
}

type collaborationWindowKey struct{}
type approvalRevisionKey struct{}

func (a *Application) endAgentCollaborations(id, generation string) {
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	// Also invalidate an approval which has read the old credential but
	// has not yet published its record.
	p.collabRevision++
	for _, r := range p.collabs {
		if r.State != "ended" && (id == "" || r.AgentID == id) && (generation == "" || r.Issuance == generation) {
			p.changeCollaboration(r, "ended")
		}
	}
}

// Guard a registered Agent submission at the same boundary for leased input,
// raw input and commands. Human access and private control have distinct checks.
func (a *Application) guardCollaboration(ctx context.Context, ref, effect string) (context.Context, func(), error) {
	client := ClientIdentityFromContext(ctx)
	if client.Kind != "agent" {
		return ctx, func() {}, nil
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	capture, submitted := ctx.Value(masterValveKey{}).(valveCapture)
	for _, r := range p.collabs {
		if r.AgentID != client.ID || r.Issuance != credentialGeneration(ctx) || r.ref != ref {
			continue
		}
		a.refreshCollaboration(r)
		if r.State != "active" || !slices.Contains(r.Effects, effect) || submitted && capture.collabRevision < r.revision {
			continue
		}
		window := r.window
		work, cancel := context.WithCancelCause(ctx)
		stop := context.AfterFunc(window, func() { cancel(context.Cause(window)) })
		UpdateAgentActivity(ctx, func(activity *AgentCallActivity) { activity.CollaborationID = r.ID })
		return context.WithValue(work, collaborationWindowKey{}, window), func() { stop(); cancel(nil) }, nil
	}
	return nil, nil, ErrCollaborationRequired
}

func collaborationWindow(ctx context.Context) context.Context {
	window, _ := ctx.Value(collaborationWindowKey{}).(context.Context)
	return window
}

func collaborationDenied(window context.Context) error {
	if window == nil {
		return nil
	}
	if cause := context.Cause(window); cause != nil {
		return errors.Join(ErrCollaborationRequired, cause)
	}
	if deadline, ok := window.Deadline(); ok && !time.Now().Before(deadline) {
		return ErrCollaborationRequired
	}
	return nil
}
