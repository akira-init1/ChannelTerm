package app

import (
	"context"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// SSHReadDecision selects an immutable request. Mutations require the exact
// issuance and version displayed by the operator's trusted review client.
type SSHReadDecision struct {
	Action     string `json:"action"`
	AgentID    string `json:"agent_id"`
	RequestID  string `json:"request_id"`
	Generation string `json:"credential_generation,omitempty"`
	Version    int    `json:"version,omitempty"`
}

// SSHReadReview includes Host-selected scope and audit information for the
// operator. The Agent receives only SSHReadReceipt.
type SSHReadReview struct {
	Request   config.SSHReadRequest `json:"request"`
	Operation string                `json:"operation"`
	Lifetime  string                `json:"lifetime"`
}

// The caller holds the issuance transaction and has matched the reviewed
// version. Only an approval or its own revocation edits the existing read bit.
func (a *Application) decideRead(ctx context.Context, action, actor string, target config.SavedChannel, r *config.SSHReadRequest, f *config.SSHLoginAuthority) (*config.SSHBusinessGrant, bool, error) {
	p := f.Business[r.Target.ID]
	grantAction := ""
	switch action {
	case "deny":
		if r.State == "pending" {
			r.Record("denied", "denied", actor)
		}
		return p.Grant, false, nil
	case "approve":
		if r.State != "pending" {
			return p.Grant, false, nil
		}
		if !a.sameReadScope(ctx, target, r, f) {
			r.Record("stale", "scope_changed", "host")
			return p.Grant, false, nil
		}
		grantAction = "grant"
	case "revoke":
		if r.State != "approved" {
			return p.Grant, false, nil
		}
		if p.Grant == nil || !p.Grant.Matches(r.Target) || p.ExecutorID != r.ExecutorID || !p.Grant.Read {
			return nil, false, ErrGrantReviewChanged
		}
		grantAction = "revoke"
	default:
		return nil, false, ErrGrantReviewChanged
	}
	edit := BusinessGrantRequest{Action: grantAction, Operation: "terminal.read"}
	next, err := edit.editPersistent(BusinessGrantView{Channel: r.Target}, p.Grant)
	if err != nil {
		return nil, false, err
	}
	p = config.SSHBusinessPolicy{ChannelID: r.Target.ID, AgentID: r.AgentID, Generation: r.Generation, ExecutorID: r.ExecutorID, Grant: next}
	if err := p.Validate(); err != nil {
		return nil, false, err
	}
	if next == nil {
		delete(f.Business, r.Target.ID)
	} else {
		if f.Business == nil {
			f.Business = make(map[string]config.SSHBusinessPolicy)
		}
		f.Business[r.Target.ID] = p
	}
	if grantAction == "grant" {
		r.Record("approved", "approved_and_saved", actor)
	} else {
		r.Record("revoked", "revoked", actor)
	}
	return next, grantAction == "revoke", nil
}

// ManageSSHReadRequest reviews or decides one immutable scope. The management
// adapter must run in the trusted operator domain. Decision and grant share
// the original issuance's storage transaction. Approval never activates I/O.
func (a *Application) ManageSSHReadRequest(ctx context.Context, q SSHReadDecision) (SSHReadReview, error) {
	if err := CheckHostManagement(ctx); err != nil {
		return SSHReadReview{}, err
	}
	if a.logins.executor == "" || q.RequestID == "" || len(q.RequestID) > 128 || !config.ValidClientID(q.AgentID) {
		return SSHReadReview{}, ErrClientPermissionDenied
	}
	switch q.Action {
	case "inspect":
		if q.Version != 0 {
			return SSHReadReview{}, ErrGrantReviewChanged
		}
	case "approve", "deny", "revoke":
		if !config.ValidCredentialGeneration(q.Generation) || q.Version < 1 {
			return SSHReadReview{}, ErrGrantReviewChanged
		}
	default:
		return SSHReadReview{}, errors.New("unknown SSH read request decision")
	}
	ctx, finish, err := a.beginHostWork(ctx, "")
	if err != nil {
		return SSHReadReview{}, err
	}
	defer finish()
	l := &a.logins
	l.mu.Lock()
	defer l.mu.Unlock()
	snapshot, err := l.clients.AgentGrantAuthority(ctx, q.AgentID, q.Generation)
	if err != nil {
		return SSHReadReview{}, err
	}
	original := snapshot.Delegations.ReadRequests[q.RequestID]
	if original == nil || original.AgentID != q.AgentID || original.ExecutorID != l.executor {
		return SSHReadReview{}, ErrClientPermissionDenied
	}
	actor := ClientIdentityFromContext(ctx).ID
	var view SSHReadReview
	var next *config.SSHBusinessGrant
	var revoking bool
	apply := func(target config.SavedChannel) error {
		return l.clients.UpdateSSHAuthority(ctx, q.AgentID, snapshot.Generation, func(f *config.SSHLoginAuthority) (bool, error) {
			r := f.ReadRequests[q.RequestID]
			if r == nil || r.ExecutorID != l.executor || r.AgentID != q.AgentID {
				return false, ErrGrantReviewChanged
			}
			version := r.Version
			a.expireReadRequest(r)
			if q.Action == "inspect" && r.State == "pending" && !a.sameReadScope(ctx, target, r, f) {
				r.Record("stale", "scope_changed", "host")
			}
			p := f.Business[r.Target.ID]
			next = p.Grant
			if q.Action != "inspect" && r.Version == version && r.Version == q.Version {
				var err error
				next, revoking, err = a.decideRead(ctx, q.Action, actor, target, r, f)
				if err != nil {
					return false, err
				}
			}
			view = SSHReadReview{Request: *r, Operation: r.Operation, Lifetime: r.Lifetime}
			return r.Version != version, nil
		})
	}
	if (q.Action == "approve" || q.Action == "inspect") && original.State == "pending" {
		err = a.catalog.WithVisibleChannel(ctx, q.AgentID, snapshot.Generation, original.Target.ID, apply)
		if errors.Is(err, config.ErrRevisionConflict) {
			err = apply(config.SavedChannel{})
		}
	} else {
		err = apply(config.SavedChannel{})
	}
	if revoking {
		// Even an uncertain replacement can have committed. Narrow the live
		// projection on failure and leave the durable outcome for inspection.
		if err != nil {
			next = nil
		}
		a.transfers.mu.Lock()
		a.access.mu.Lock()
		b := a.access.bindings[original.Target.ID]
		if prior, ok := a.access.business[b.reference][q.AgentID]; ok && prior.generation == snapshot.Generation {
			a.publishBusinessLocked(b, q.AgentID, snapshot.Generation, retainedBusiness(prior.grant, next))
		}
		a.access.mu.Unlock()
		a.transfers.mu.Unlock()
	}
	if err != nil {
		return SSHReadReview{}, err
	}
	if q.Action != "inspect" {
		wantEvent := map[string]string{"approve": "approved_and_saved", "deny": "denied", "revoke": "revoked"}[q.Action]
		// Event zero is creation. A decision on version N occupies index N.
		// Return an idempotent receipt only for that same authenticated decision.
		if q.Version >= len(view.Request.Events) || view.Request.Events[q.Version].Action != wantEvent || view.Request.Events[q.Version].Actor != actor {
			return view, ErrGrantReviewChanged
		}
	}
	return view, nil
}
