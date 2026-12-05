package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// ErrChannelValveClosed is a resource permission denial. Lookups retain their
// ordinary public denial while a writer can report its own confirmed prefix.
var ErrChannelValveClosed = fmt.Errorf("%w", ErrClientPermissionDenied)

type channelVeto struct {
	closed   bool
	revision uint64
	endpoint config.ManualConnection
}

// ChannelValveStatus reports the current Host's independent vetoes for a saved
// Channel. Business grants and control of an individual operation are separate.
type ChannelValveStatus struct {
	Scope      string `json:"scope"`
	ChannelID  string `json:"channel_id"`
	Open       bool   `json:"open"`
	MasterOpen bool   `json:"master_open"`
	ManualOnly bool   `json:"endpoint_manual_only"`
}

// InspectChannelValve reads the saved endpoint and snapshots its three local
// restrictions without establishing a connection or taking control.
func (a *Application) InspectChannelValve(ctx context.Context, id string) (ChannelValveStatus, error) {
	return a.ManageChannelValve(ctx, id, "status")
}

// ManageChannelValve serializes human changes on this Host. Close fences
// work before waiting for storage. Open publishes only after the durable
// change succeeds. A retry after a storage failure repeats the durable step.
func (a *Application) ManageChannelValve(ctx context.Context, id, action string) (ChannelValveStatus, error) {
	if err := CheckHostManagement(ctx); err != nil {
		return ChannelValveStatus{}, err
	}
	if !config.ValidChannelID(id) || a.catalog.Path == "" {
		return ChannelValveStatus{}, errors.New("expected a saved Channel ID on this Host")
	}
	saved, err := a.catalog.ByID(id)
	if err != nil {
		return ChannelValveStatus{}, err
	}
	key := connectionKey(saved.Backend, savedEndpoint(saved))
	if action != "status" {
		if action != "close" && action != "open" {
			return ChannelValveStatus{}, errors.New("expected Channel Valve status, open or close")
		}
		a.access.update.Lock()
		defer a.access.update.Unlock()
		if action == "close" {
			if err := a.publishChannelValve(ctx, saved, true); err != nil {
				return ChannelValveStatus{}, err
			}
		}
		if err := a.logins.clients.SetChannelValveClosed(ctx, id, key, action == "close"); err != nil {
			return ChannelValveStatus{}, fmt.Errorf("%w: %v", ErrChannelValveStorage, err)
		}
		if action == "open" {
			if err := a.publishChannelValve(ctx, saved, false); err != nil {
				return ChannelValveStatus{}, err
			}
		}
	}
	a.masterValve.mu.Lock()
	defer a.masterValve.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	return ChannelValveStatus{
		Scope:      "channel",
		ChannelID:  id,
		Open:       !a.access.channelValves[id].closed,
		MasterOpen: a.masterValve.window != nil,
		ManualOnly: a.access.blocked[key],
	}, nil
}

// ErrChannelValveStorage means the requested durable state was not confirmed.
var ErrChannelValveStorage = errors.New("Channel Valve persistence unconfirmed")

// A saved login receives this ID only after its separately authorized target
// has matched the catalog. Session callers use the captured registration.
type verifiedChannelKey struct{}

// VisibleInstanceUses filters a public presence snapshot without renewing or
// modifying its instance. A missing original reference cannot prove that a
// successor with the same Session ID is authorized to expose retained usage.
func (a *Application) VisibleInstanceUses(ctx context.Context, view ClientInstance) ClientInstance {
	if manualClient(ctx) {
		return view
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.channelValves) == 0 {
		return view
	}
	visible := make([]InstanceUse, 0, len(view.Uses))
	for _, use := range view.Uses {
		id := p.callChannelLocked(ctx, use.reference)
		key := a.connectionFor(use.reference)
		if p.channelAdmissionLocked(ctx, id, key) == nil {
			visible = append(visible, use)
		}
	}
	view.Uses = visible
	return view
}

// GuardValveInventory fences observations spanning several resources. A
// filterable inventory may run with closed Channels because Core checks every
// row. Global observations without a reliable resource mapping are denied.
// A concurrent close invalidates the entire already-prepared response.
func (a *Application) GuardValveInventory(ctx context.Context, filtered bool) (context.Context, func() error, error) {
	if manualClient(ctx) {
		return ctx, func() error { return nil }, nil
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	if capture, ok := ctx.Value(masterValveKey{}).(valveCapture); ok && capture.channelRevision != p.valveRevision {
		return nil, nil, ErrChannelValveClosed
	}
	return a.trackAccessLocked(ctx, config.ManualConnection{}, &protectedCall{filteredInventory: filtered})
}

func (p *connectionAccess) callChannelLocked(ctx context.Context, ref string) string {
	if id, ok := ctx.Value(verifiedChannelKey{}).(string); ok {
		return id
	}
	if ref == "" {
		reg, _ := ctx.Value(guardedRegistrationKey{}).(guardedRegistration)
		ref = reg.reference
	}
	if ref != "" {
		for id, binding := range p.bindings {
			if binding.reference == ref {
				return id
			}
		}
	}
	return ""
}

// Private profiles and unbound registrations cannot claim a saved ID merely
// by matching an address. An overlap requires a verified binding. A request
// already received before a close/open pair cannot inherit the next opening.
func (p *connectionAccess) channelAdmissionLocked(ctx context.Context, id string, key config.ManualConnection) error {
	capture, submitted := ctx.Value(masterValveKey{}).(valveCapture)
	for saved, v := range p.channelValves {
		if valveCoversTarget(saved, v.endpoint, id, key) {
			if v.closed || submitted && capture.channelRevision < v.revision {
				return ErrChannelValveClosed
			}
		}
	}
	return nil
}

// An unmapped target with no verified endpoint can overlap any saved Channel.
// Use the same rule for admission, queued calls and the original approvals.
func valveCoversTarget(saved string, endpoint config.ManualConnection, id string, key config.ManualConnection) bool {
	return saved == id || id == "" && (key.Endpoint == "" || key == endpoint)
}

// publishChannelValve changes the executing Host's runtime veto. Keeping
// publication separate from durable authority allows a close to fence work
// before a store wait and an open to follow a successful durable change.
func (a *Application) publishChannelValve(ctx context.Context, saved config.SavedChannel, closed bool) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if !config.ValidChannelID(saved.ID) || saved.Endpoint == "" || saved.Backend != "serial" && saved.Backend != "ssh" {
		return errors.New("expected a reviewed saved Channel")
	}
	key := connectionKey(saved.Backend, savedEndpoint(saved))
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	prior := p.channelValves[saved.ID]
	if prior.closed == closed {
		return nil
	}
	if p.channelValves == nil {
		p.channelValves = make(map[string]channelVeto)
	}
	p.valveRevision++
	p.channelValves[saved.ID] = channelVeto{closed: closed, revision: p.valveRevision, endpoint: key}
	if b, ok := p.bindings[saved.ID]; ok {
		rule := p.terminalPolicies[b.reference]
		p.publishTerminalPolicyLocked(b.reference, rule.rule, rule.temporary)
	}
	if closed {
		for _, r := range p.collabs {
			if r.State != "ended" && valveCoversTarget(saved.ID, key, r.ChannelID, a.connectionFor(r.ref)) {
				p.changeCollaboration(r, "ended")
			}
		}
		for call, target := range p.calls {
			if !call.manual && valveCoversTarget(saved.ID, key, call.channelID, target) {
				call.revoked = ErrChannelValveClosed
				call.cancel(ErrChannelValveClosed)
			}
		}
	}
	return nil
}
