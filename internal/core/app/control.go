package app

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// ControlTTL bounds an explicit multi-call operation without renewing its leases.
const ControlTTL = 30 * time.Second

var (
	// ErrControlRequired asks old writers to adopt instance and control metadata.
	ErrControlRequired = errors.New("controlled writes require a registered identity, live instance and current control version; migrate the client")
	// ErrControlStale rejects an old generation without retrying its input.
	ErrControlStale = errors.New("control version or operation is stale; input discarded, do not retry automatically")
	// ErrControlBusy reports another holder or unconfirmed recovery.
	ErrControlBusy = errors.New("Session control is occupied or recovery is unconfirmed; input discarded")
	// ErrAgentPaused persists until an authorized human explicitly permits new work.
	ErrAgentPaused = errors.New("AI writes paused by human takeover; wait for explicit permission, do not retry")
	// ErrControlInterrupted is the cancellation cause for a captured operation.
	ErrControlInterrupted = errors.New("operation interrupted by human takeover; do not retry")
)

// ControlProof is public fencing metadata, not an authorization capability.
type ControlProof struct {
	Version     string `json:"version"`
	OperationID string `json:"operation_id,omitempty"`
}

// ControlStatus is a bounded current observation; reading it never renews control.
type ControlStatus struct {
	ManualOnly  bool                   `json:"manual_only,omitempty"`
	Waiting     bool                   `json:"waiting,omitempty"`
	Writable    bool                   `json:"writable"`
	SessionID   string                 `json:"session_id"`
	Version     string                 `json:"version"`
	OperationID string                 `json:"operation_id,omitempty"`
	State       string                 `json:"state"`
	Client      session.ClientIdentity `json:"client,omitzero"`
	AIPaused    bool                   `json:"ai_paused"`
	ExpiresAt   time.Time              `json:"expires_at,omitzero"`
}

// ControlResult retains the outcome for the exact pre-takeover version/operation.
// Cleanup states describe the original registration, without underlying device errors.
// Restored means ChannelTerm's recovery completed, never that all remote jobs stopped.
type ControlResult struct {
	SessionID    string                 `json:"session_id"`
	Version      string                 `json:"version"`
	OperationID  string                 `json:"operation_id,omitempty"`
	Status       string                 `json:"status"`
	Reason       string                 `json:"reason"`
	Recovery     string                 `json:"recovery"`
	RequestedBy  session.ClientIdentity `json:"requested_by,omitzero"`
	RetryAllowed bool                   `json:"retry_allowed"`
}

type controlProofKey struct{}
type controlExternalKey struct{}
type controlRecoveryKey struct{}
type controlKindKey struct{}
type controlWorkerKey struct{}

// WithControlProof carries untrusted protocol metadata for Application validation.
func WithControlProof(ctx context.Context, p ControlProof) context.Context {
	return context.WithValue(ctx, controlProofKey{}, p)
}

// ExternalControl marks adapter entry, including unregistered stdio. Trusted Core
// cleanup cannot be impersonated by omitting identity or forging actor fields.
func ExternalControl(ctx context.Context) context.Context {
	return context.WithValue(ctx, controlExternalKey{}, true)
}

type scopeLifetime uint8

const (
	explicitScope        scopeLifetime = iota // caller ends a multi-call sequence
	singleOperationScope                      // one agent write or lease
	managedScope                              // acquired internally by a managed operation
)

type sessionControl struct {
	approval          context.Context
	stopApproval      func() bool
	fileSubmission    *serialFileSubmission
	operationUse      string // empty for instance-wide control
	closeResult       *session.RegistrationClose
	owner             resultOwner // credential which started the current operation
	connection        config.ManualConnection
	wait              *interruptedTask
	view              ControlStatus
	humanOwner        session.ClientIdentity
	reference         string
	lifetime          scopeLifetime
	touched           bool
	writer            *terminalGrant // grant retained for the entire raw control scope
	stopWriter        func() bool
	rawWriteAttempted bool           // caller-controlled bytes admitted under this scope
	credential        *credentialUse // independent of the HTTP request that began control
	recovered         bool
	timer             *time.Timer
	cancel            context.CancelCauseFunc
	cancelOwner       string
}

type retainedControlResult struct {
	owner      resultOwner
	result     ControlResult
	at         time.Time
	reference  string
	connection config.ManualConnection
}

// controlStore uses the lease coordinator's mutex and write gate. It is not a
// second writer lock: control admission and lease admission share those locks.
type controlStore struct {
	entries map[string]*sessionControl // keyed by immutable registration reference through close
	results map[string]retainedControlResult
}

func controlExternal(ctx context.Context) bool {
	v, _ := ctx.Value(controlExternalKey{}).(bool)
	return v
}

func controlIdentity(ctx context.Context) bool {
	c := ClientIdentityFromContext(ctx)
	return c.ID != "" && c.InstanceID != "" && (c.Kind == "user" || c.Kind == "agent")
}

// RequireControlIdentity rejects unknown external writers, including old stdio.
// It does not authorize a target or replace the per-write generation check.
func RequireControlIdentity(ctx context.Context) error {
	if !controlExternal(ctx) {
		return nil
	}
	if !controlIdentity(ctx) {
		return ErrControlRequired
	}
	return nil
}

func sameController(a, b session.ClientIdentity) bool {
	// Parent links only come from validated, single-use, target-bound delegation.
	return a.ID != "" && a.ID == b.ID && a.InstanceID != "" && (a.InstanceID == b.InstanceID || a.ParentInstanceID != "" && a.ParentInstanceID == b.InstanceID)
}

// A target-bound child may act for the operation that issued its delegation.
func ownsControlUse(ctx context.Context, owner session.ClientIdentity, use string) bool {
	client := ClientIdentityFromContext(ctx)
	if !sameController(client, owner) {
		return false
	}
	if use == "" {
		return true
	}
	if client.InstanceID == owner.InstanceID {
		return explicitUseID(ctx) == use
	}
	parent, _ := ctx.Value(parentOperationKey{}).(string)
	return parent == use
}

// controlLocked runs under leases.mu. Registration references fence reused IDs.
func (a *Application) controlLocked(t session.Session, reference string) (*sessionControl, error) {
	// Idle and explicit removal fence callers that resolved the old registration
	// before obtaining admission. Never attach authority to a successor ID.
	current, metadata, endpoint := a.manager.LookupRegistration(t.ID())
	if current == nil || metadata.Reference != reference || current.ID() != t.ID() {
		return nil, ErrSessionNotFound
	}
	c := &a.leases.controls
	if c.entries == nil {
		c.entries = make(map[string]*sessionControl)
		c.results = make(map[string]retainedControlResult)
	}
	if existing := c.entries[reference]; existing != nil {
		return existing, nil
	}
	// Only the original registration's finalizer releases its control entry.
	if len(c.entries) >= 256 {
		return nil, errors.New("Session control capacity reached")
	}
	closeResult := a.manager.ObserveRegistrationClose(t.ID(), reference)
	if closeResult == nil {
		return nil, ErrSessionNotFound
	}
	r := &sessionControl{
		closeResult: closeResult,
		connection:  registeredConnectionKey(metadata.Transport, endpoint),
		reference:   reference,
		view:        ControlStatus{SessionID: t.ID(), Version: "CV-" + rand.Text(), State: "idle"},
	}
	c.entries[reference] = r
	return r, nil
}

func (a *Application) controlTarget(ctx context.Context, id string) (session.Session, string, error) {
	if a == nil || a.manager == nil {
		return nil, "", ErrNilApplicationManager
	}
	t, ref, ok := a.manager.GetWithReference(strings.TrimSpace(id))
	if !ok || !a.matchesRequestRegistration(ctx, ref) || t.State() != session.StateOpen {
		return nil, "", ErrSessionNotFound
	}
	return t, ref, nil
}

// SessionControl returns the full snapshot only to an observer of the original
// registration. Hidden and absent registrations have the same lookup result.
func (a *Application) SessionControl(ctx context.Context, id string) (ControlStatus, error) {
	t, ref, key, err := a.observerTarget(ctx, id)
	if err != nil {
		if errors.Is(err, ErrClientInstance) || errors.Is(err, ErrControlRequired) && CheckClientAccess(ctx, ClientRead) == nil {
			return ControlStatus{}, ErrSessionNotFound
		}
		return ControlStatus{}, err
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if t.State() != session.StateOpen || a.checkTerminalObservationLocked(ctx, t.ID(), ref, key) != nil {
		return ControlStatus{}, ErrSessionNotFound
	}
	r, err := a.controlLocked(t, ref)
	if err != nil {
		return ControlStatus{}, err
	}
	view := r.view
	view.ManualOnly = a.access.blocked[r.connection]
	view.Waiting = r.wait != nil && r.wait.pending && time.Now().Before(r.wait.deadline)
	client := ClientIdentityFromContext(ctx)
	view.Writable = a.validateControlIdentity(ctx, t.ID()) == nil && CheckClientAccess(ctx, ClientWrite) == nil && client.Kind == "user" && (view.State == "idle" || view.State == "human" && sameController(client, view.Client))
	return view, nil
}

// CheckSessionControl checks a captured generation before non-byte Session effects.
// Actual stream writes additionally check under the shared lease write gate.
func (a *Application) CheckSessionControl(ctx context.Context, id string) error {
	return a.checkSessionControl(ctx, id, "")
}

// A retained operation must never use control granted to a replacement Session.
func (a *Application) checkSessionControl(ctx context.Context, id, expectedReference string) error {
	if !controlExternal(ctx) {
		return nil
	}
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return err
	}
	if expectedReference != "" && ref != expectedReference {
		return ErrSessionNotFound
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	return a.checkControlLocked(ctx, t, ref, leaseOwner{})
}

// CheckControlGeneration fences explicit management/cancellation without giving
// the requester the active writer's identity or raw-write capability.
func (a *Application) CheckControlGeneration(ctx context.Context, id string) error {
	if !controlExternal(ctx) {
		return nil
	}
	if err := RequireControlIdentity(ctx); err != nil {
		return err
	}
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return err
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	return a.checkControlGenerationLocked(ctx, t, ref)
}

// checkControlGenerationLocked fences a management decision at its mutation
// point, including after it has waited behind renewal, takeover or reconnect.
func (a *Application) checkControlGenerationLocked(ctx context.Context, t session.Session, ref string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, err := a.controlLocked(t, ref)
	if err != nil {
		return err
	}
	if localOperator(ctx) {
		return nil
	}
	if err := a.validateControlIdentity(ctx, ref); err != nil {
		return err
	}
	if r.view.AIPaused && ClientIdentityFromContext(ctx).Kind != "user" {
		return ErrAgentPaused
	}
	p, ok := ctx.Value(controlProofKey{}).(ControlProof)
	if !ok || p.Version == "" {
		return ErrControlRequired
	}
	if p.Version != r.view.Version || p.OperationID != r.view.OperationID {
		return ErrControlStale
	}
	return nil
}

// retireFailedLeaseProof consumes the automatic control generation used to
// attempt a file lease. A takeover or an explicit user scope survives a late
// preparation failure; only the originally admitted generation can change.
func (a *Application) retireFailedLeaseProof(ctx context.Context, id, reference string) {
	if !controlExternal(ctx) {
		return
	}
	p, ok := ctx.Value(controlProofKey{}).(ControlProof)
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	r := a.leases.controls.entries[reference]
	if !ok || r == nil || r.view.Version != p.Version || r.view.OperationID != p.OperationID {
		return
	}
	if r.view.State == "idle" || r.view.State == "human" || r.view.State == "active" && r.lifetime != explicitScope {
		finishControlLocked(r)
	}
}

// OperationSessionReference returns the registration captured by a debug or
// bridge operation. Resolving it cannot select a replacement Session with the same ID.
func (a *Application) OperationSessionReference(id string) string {
	var target string
	a.debug.mu.Lock()
	if r := a.debug.runs[id]; r != nil {
		target = r.reference
	}
	a.debug.mu.Unlock()
	a.bridges.mu.Lock()
	if r := a.bridges.runs[id]; r != nil {
		target = r.reference
	}
	a.bridges.mu.Unlock()
	return target
}

// checkControlLocked validates a normal write/lease admission while leases.mu is held.
// Internal recovery is allowed only for the captured lease, never a replacement.
func (a *Application) checkControlLocked(ctx context.Context, t session.Session, ref string, writer leaseOwner) error {
	if err := collaborationDenied(collaborationWindow(ctx)); err != nil {
		return err
	}
	owner := writer.token
	if err := ctx.Err(); err != nil {
		return err
	}
	// Queued client admissions must recheck after acquiring their gate.
	// An existing device worker retains its private lease for bounded cleanup.
	if owner == "" && a.hostDraining() {
		return ErrHostDraining
	}
	r, err := a.controlLocked(t, ref)
	if err != nil {
		return err
	}
	lease, leased := a.leases.leases[t.ID()]
	if owner != "" && (!leased || !lease.heldBy(writer) || lease.sessionReference != ref) {
		return ErrLeaseNotOwned
	}
	if owner != "" && !writer.task && controlExternal(ctx) && !ownsControlUse(ctx, lease.Client, lease.operationUse) {
		return ErrLeaseNotOwned
	}
	if denied := terminalTaskFrom(ctx).denied(); denied != nil {
		return denied
	}
	if requestTerminalGrant(ctx).revoked() || (owner != "" && lease.authorityRevoked()) {
		return ErrClientPermissionDenied
	}
	if recovery, _ := ctx.Value(controlRecoveryKey{}).(bool); recovery && owner != "" {
		return nil
	}
	if err := collaborationDenied(r.approval); err != nil {
		return err
	}
	if r.writer.revoked() {
		return ErrClientPermissionDenied
	}
	if scope := r.credential; scope != nil {
		if scope.accessDenied() {
			return ErrClientPermissionDenied
		}
		if controlExternal(ctx) && sameController(ClientIdentityFromContext(ctx), r.view.Client) {
			caller := requestCredentialUse(ctx)
			if caller == nil || caller.host != scope.host || caller.generation != scope.generation {
				return ErrClientPermissionDenied
			}
		}
	}
	// A detached relay uses its private lease and the issuing credential.
	// Check after the write gate, even if the cancellation signal is pending.
	if u := requestCredentialUse(ctx); u != nil && u.accessDenied() {
		return ErrClientPermissionDenied
	}
	if err := a.checkConnectionAccess(ctx, r.connection); err != nil {
		return err
	}
	if !controlExternal(ctx) {
		// Composition/test callers remain trusted, but a managed worker's captured
		// lease is still fenced after takeover. Recovery requires the private marker.
		if owner != "" && lease.controlVersion != "" {
			if lease.controlVersion != r.view.Version || r.view.State != "active" || !time.Now().Before(r.view.ExpiresAt) {
				return ErrControlStale
			}
		}
		return nil
	}
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return err
	}
	submission, _ := ctx.Value(serialFileSubmissionKey{}).(*serialFileSubmission)
	if submission != nil && (submission.reference != ref || submission.version != r.view.Version) {
		return ErrControlStale
	}
	if accepted, _ := ctx.Value(controlWorkerKey{}).(bool); !accepted && submission == nil {
		if err := a.validateControlIdentity(ctx, t.ID()); err != nil {
			return err
		}
	}
	p, ok := ctx.Value(controlProofKey{}).(ControlProof)
	if !ok || p.Version == "" {
		return ErrControlRequired
	}
	if p.Version != r.view.Version {
		return ErrControlStale
	}
	client := ClientIdentityFromContext(ctx)
	if r.view.AIPaused && client.Kind != "user" {
		return ErrAgentPaused
	}
	if r.view.State == "stopping" || r.view.State == "failed" {
		return ErrControlBusy
	}
	if r.view.State == "active" {
		fileWorker := submission != nil && submission == r.fileSubmission
		if !fileWorker && !ownsControlUse(ctx, r.view.Client, r.operationUse) {
			return ErrControlBusy
		}
		if !time.Now().Before(r.view.ExpiresAt) {
			return ErrControlStale
		}
		if p.OperationID != r.view.OperationID && !(owner != "" && r.lifetime == managedScope) {
			return ErrControlStale
		}
	} else if r.view.State == "human" {
		if !sameController(client, r.view.Client) {
			return ErrControlBusy
		}
		if p.OperationID != "" {
			return ErrControlStale
		}
	} else if p.OperationID != "" {
		return ErrControlStale
	}
	return nil
}

// validateControlIdentity rechecks presence and delegation at effect admission.
// Callers may hold leases.mu; presence code never takes it while holding instances.mu.
func (a *Application) validateControlIdentity(ctx context.Context, target string) error {
	ref, err := a.instanceTargetReference(ctx)
	if err != nil || ref == "" {
		return err
	}
	if current, ok := a.manager.Reference(target); !ok || current != ref {
		return ErrClientInstance
	}
	return nil
}

// Retained results can verify the same delegation after disconnection. Device
// operations additionally resolve the live registration in validateControlIdentity.
func (a *Application) instanceTargetReference(ctx context.Context) (string, error) {
	if !controlIdentity(ctx) {
		return "", ErrControlRequired
	}
	return a.verifiedInstanceTarget(ctx)
}

// verifiedInstanceTarget also serves read-only stdio observers with a declared
// instance. Possession of their presence proof adds no device control authority.
func (a *Application) verifiedInstanceTarget(ctx context.Context) (string, error) {
	proof, ok := ctx.Value(instanceProofKey{}).(InstanceProof)
	if !ok {
		return "", ErrControlRequired
	}
	a.instances.mu.Lock()
	defer a.instances.mu.Unlock()
	e, err := a.instances.authenticate(ctx, proof, false)
	if err != nil {
		return "", err
	}
	if e.view.ID != ClientIdentityFromContext(ctx).InstanceID {
		return "", ErrClientInstance
	}
	return e.proofTarget(proof)
}

// BeginControl reserves a multi-call workflow. Reads never acquire this scope.
func (a *Application) BeginControl(ctx context.Context, id string, expected ControlProof) (ControlStatus, error) {
	return a.beginControl(ctx, id, expected, explicitScope)
}

// BeginOperationControl reserves one agent operation and returns its fencing proof.
// Human callers retain their explicit scope until they end it.
func (a *Application) BeginOperationControl(ctx context.Context, id string, expected ControlProof) (ControlStatus, error) {
	if ClientIdentityFromContext(ctx).Kind == "agent" {
		return a.beginControl(ctx, id, expected, singleOperationScope)
	}
	return a.BeginControl(ctx, id, expected)
}

func (a *Application) beginControl(ctx context.Context, id string, expected ControlProof, lifetime scopeLifetime) (ControlStatus, error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return ControlStatus{}, err
	}
	ctx = WithControlProof(ExternalControl(ctx), expected)
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return ControlStatus{}, err
	}
	if lifetime != managedScope {
		ctx, err = a.admitRawWriter(ctx, ref)
		if err != nil {
			return ControlStatus{}, err
		}
		var finish func()
		ctx, finish, err = a.guardCollaboration(ctx, ref, "terminal.write")
		if err != nil {
			return ControlStatus{}, err
		}
		defer finish()
	}
	gate, releaseGate := a.leases.borrowGate(t.ID())
	defer releaseGate()
	if !gate.TryLock() {
		return ControlStatus{}, ErrControlBusy
	}
	defer gate.Unlock()
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	if err = a.checkControlLocked(ctx, t, ref, leaseOwner{}); err != nil {
		return ControlStatus{}, err
	}
	r := a.leases.controls.entries[ref]
	if r.view.State == "active" {
		// Only the task that owns a managed scope may drive its lifecycle.
		if r.lifetime == managedScope {
			return ControlStatus{}, ErrControlBusy
		}
		return r.view, nil
	}
	if _, ok := a.leases.leases[t.ID()]; ok {
		return ControlStatus{}, ErrControlBusy
	}
	if issuer := requestCredentialUse(ctx); issuer != nil && lifetime != managedScope {
		version := r.view.Version
		use, err := issuer.retain(func(error) { a.retireClientControl(r, version) })
		if err != nil {
			return ControlStatus{}, err
		}
		r.credential = use
	}
	if grant := requestTerminalGrant(ctx); grant != nil {
		version := r.view.Version
		r.writer = grant
		r.stopWriter = context.AfterFunc(grant.lifetime, func() { a.retireClientControl(r, version) })
	}
	a.startControlLocked(r, ctx, lifetime)
	if window := collaborationWindow(ctx); window != nil {
		version := r.view.Version
		r.approval = window
		r.stopApproval = context.AfterFunc(window, func() { a.retireClientControl(r, version) })
	}
	return r.view, nil
}

// Retirement fences an untouched scope without pausing other controllers.
// A raw write can leave a partial command, including when Write is still
// blocked. Claim the original stream under admission, then close outside it.
// Managed tasks and client leases retain their own recovery obligations.
func (a *Application) retireClientControl(r *sessionControl, version string) {
	a.leases.mu.Lock()
	if a.leases.controls.entries[r.reference] != r || r.view.Version != version || r.view.State != "active" {
		a.leases.mu.Unlock()
		return
	}
	if !r.rawWriteAttempted {
		finishControlLocked(r)
		a.leases.mu.Unlock()
		return
	}
	if r.timer != nil {
		r.timer.Stop()
	}
	terminal, claimed := a.manager.TakeRegistrationForClose(r.view.SessionID, r.reference)
	a.leases.mu.Unlock()
	if claimed {
		go a.manager.CloseRemoved(terminal, r.reference, "permission_revoked")
	}
}

func (a *Application) startControlLocked(r *sessionControl, ctx context.Context, lifetime scopeLifetime) {
	r.view.State = "active"
	r.view.Client = ClientIdentityFromContext(ctx)
	r.fileSubmission, _ = ctx.Value(serialFileSubmissionKey{}).(*serialFileSubmission)
	r.operationUse = explicitUseID(ctx)
	r.owner, _ = resultOwnerFromContext(ctx)
	r.view.OperationID = "OC-" + rand.Text()
	r.lifetime = lifetime
	r.touched = false
	r.rawWriteAttempted = false
	r.recovered = false
	a.renewControlLocked(r)
}

func (a *Application) renewControlLocked(r *sessionControl) {
	r.view.ExpiresAt = time.Now().Add(ControlTTL)
	if r.timer != nil {
		r.timer.Stop()
	}
	version, operation := r.view.Version, r.view.OperationID
	r.timer = time.AfterFunc(ControlTTL, func() { a.expireControl(r, version, operation) })
}

// RenewControl extends only a live scope owned by the same authenticated instance.
func (a *Application) RenewControl(ctx context.Context, id string, p ControlProof) (ControlStatus, error) {
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return ControlStatus{}, err
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	if err = a.checkControlLocked(WithControlProof(ExternalControl(ctx), p), t, ref, leaseOwner{}); err != nil {
		return ControlStatus{}, err
	}
	r := a.leases.controls.entries[ref]
	if r.view.State != "active" || p.OperationID != r.view.OperationID {
		return ControlStatus{}, ErrControlStale
	}
	if r.lifetime == managedScope {
		return ControlStatus{}, ErrControlBusy
	}
	a.renewControlLocked(r)
	return r.view, nil
}

// EndControl ends only an idle protocol scope, never an active lease or pending write.
func (a *Application) EndControl(ctx context.Context, id string, p ControlProof) (ControlStatus, error) {
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return ControlStatus{}, err
	}
	gate, releaseGate := a.leases.borrowGate(t.ID())
	defer releaseGate()
	if !gate.TryLock() {
		return ControlStatus{}, ErrControlBusy
	}
	defer gate.Unlock()
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	if err = a.checkControlLocked(WithControlProof(ExternalControl(ctx), p), t, ref, leaseOwner{}); err != nil {
		return ControlStatus{}, err
	}
	r := a.leases.controls.entries[ref]
	if r.view.State != "active" || p.OperationID != r.view.OperationID {
		return ControlStatus{}, ErrControlStale
	}
	if r.lifetime == managedScope {
		return ControlStatus{}, ErrControlBusy
	}
	if _, ok := a.leases.leases[t.ID()]; ok {
		return ControlStatus{}, ErrControlBusy
	}
	finishControlLocked(r)
	return r.view, nil
}

func finishControlLocked(r *sessionControl) {
	r.fileSubmission = nil
	r.operationUse = ""
	r.finishCredential()
	r.owner = resultOwner{}
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.view.Version = "CV-" + rand.Text()
	r.view.OperationID = ""
	r.view.ExpiresAt = time.Time{}
	r.cancel = nil
	if r.view.AIPaused {
		r.view.State = "human"
		if r.humanOwner.ID != "" {
			r.view.Client = r.humanOwner
		}
	} else {
		r.view.State = "idle"
		r.view.Client = session.ClientIdentity{}
	}
}

func (r *sessionControl) finishCredential() {
	if r.stopApproval != nil {
		r.stopApproval()
		r.stopApproval, r.approval = nil, nil
	}
	if r.stopWriter != nil {
		r.stopWriter()
		r.stopWriter = nil
		r.writer = nil
	}
	if r.credential != nil {
		r.credential.finish()
		r.credential = nil
	}
}

func requireHumanControl(ctx context.Context) error {
	if !controlIdentity(ctx) || ClientIdentityFromContext(ctx).Kind != "user" {
		return ErrClientPermissionDenied
	}
	return CheckClientAccess(ctx, ClientManage)
}

// AllowAI invalidates the old generation and permits new explicit work. A human
// takeover can only be released by its controller or a validated target-bound delegate.
func (a *Application) AllowAI(ctx context.Context, id string, p ControlProof) (ControlStatus, error) {
	if err := requireHumanControl(ctx); err != nil {
		return ControlStatus{}, err
	}
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return ControlStatus{}, err
	}
	gate, releaseGate := a.leases.borrowGate(t.ID())
	defer releaseGate()
	if !gate.TryLock() {
		return ControlStatus{}, ErrControlBusy
	}
	defer gate.Unlock()
	if err := a.validateControlIdentity(ctx, t.ID()); err != nil {
		return ControlStatus{}, err
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	r, err := a.controlLocked(t, ref)
	if err != nil {
		return ControlStatus{}, err
	}
	if r.view.Version != p.Version || r.view.OperationID != p.OperationID {
		return ControlStatus{}, ErrControlStale
	}
	if r.view.State != "human" && r.view.State != "idle" {
		return ControlStatus{}, ErrControlBusy
	}
	if r.view.State == "human" && !sameController(ClientIdentityFromContext(ctx), r.view.Client) {
		return ControlStatus{}, ErrControlBusy
	}
	if _, ok := a.leases.leases[t.ID()]; ok {
		return ControlStatus{}, ErrControlBusy
	}
	a.access.mu.Lock()
	blocked := a.access.blocked[r.connection]
	a.access.mu.Unlock()
	if blocked {
		return ControlStatus{}, ErrManualOnly
	}
	if r.wait != nil {
		r.wait.finish("allowed")
	}
	r.view.AIPaused = false
	finishControlLocked(r)
	return r.view, nil
}

func controlResultKey(id string, p ControlProof) string {
	return id + "\x00" + p.Version + "\x00" + p.OperationID
}

func (a *Application) retainControlResultLocked(r *sessionControl, result ControlResult) {
	s := &a.leases.controls
	for key, item := range s.results {
		if time.Since(item.at) > 5*time.Minute {
			delete(s.results, key)
		}
	}
	if len(s.results) >= 128 {
		var oldest string
		var stamp time.Time
		for key, item := range s.results {
			if oldest == "" || item.at.Before(stamp) {
				oldest, stamp = key, item.at
			}
		}
		delete(s.results, oldest)
	}
	key := controlResultKey(result.SessionID, ControlProof{Version: result.Version, OperationID: result.OperationID})
	s.results[key] = retainedControlResult{
		result: result, at: time.Now(), reference: r.reference, connection: r.connection, owner: r.owner,
	}
}

var errControlResultUnavailable = errors.New("control result unavailable or expired")

// ControlOutcome reads retained results even after Session closure. Results expire
// after five minutes or capacity pressure. The original registration and endpoint
// govern observation even when the opaque Session ID has been reused.
func (a *Application) ControlOutcome(ctx context.Context, id string, p ControlProof) (ControlResult, error) {
	if err := CheckClientAccess(ctx, ClientRead); err != nil {
		return ControlResult{}, err
	}
	client := ClientIdentityFromContext(ctx)
	stdio := client.ID == "" && !localOperator(ctx)
	var scope string
	var err error
	if stdio {
		// Stdio can observe a live unbound Session, including through a
		// registered observer instance. Its implicit grant ends at closure.
		_, scope, _, err = a.observerTarget(ctx, id)
	} else {
		scope, err = a.retainedRegistrationScope(ctx)
	}
	if err != nil {
		return ControlResult{}, errControlResultUnavailable
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	r, ok := a.leases.controls.results[controlResultKey(id, p)]
	if !ok || time.Since(r.at) > 5*time.Minute || scope != "" && scope != r.reference {
		return ControlResult{}, errControlResultUnavailable
	}
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if stdio {
		err = a.checkTerminalObservationLocked(ctx, id, r.reference, r.connection)
	} else {
		err = a.checkTerminalReadPolicyLocked(ctx, r.reference, r.connection)
	}
	if err != nil {
		// A target-bound human delegate may poll the takeover it requested.
		requester := r.result.RequestedBy
		if requester.InstanceID != "" && client.InstanceID == requester.InstanceID && client.ID == requester.ID && requireHumanControl(ctx) == nil {
			return r.result, nil
		}
		// Like a task receipt, the original operator can still learn how
		// its operation ended. This grants no visibility of other clients.
		owner, identified := resultOwnerFromContext(ctx)
		if !identified || owner != r.owner || errors.Is(err, ErrManualOnly) {
			return ControlResult{}, errControlResultUnavailable
		}
		result := r.result
		result.RequestedBy = session.ClientIdentity{}
		return result, nil
	}
	return r.result, nil
}

// TakeControl fences the captured operation before scheduling bounded recovery.
// A delayed or duplicate request can never interrupt a replacement operation.
func (a *Application) TakeControl(ctx context.Context, id string, p ControlProof) (ControlResult, error) {
	if err := requireHumanControl(ctx); err != nil {
		return ControlResult{}, err
	}
	if old, err := a.ControlOutcome(ctx, id, p); err == nil {
		return old, nil
	}
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return ControlResult{}, err
	}
	if err := a.validateControlIdentity(ctx, t.ID()); err != nil {
		return ControlResult{}, err
	}
	result, cleanup, err := a.fenceTakeover(ctx, t, ref, p)
	if cleanup != nil {
		cleanup()
	}
	return result, err
}

// Fence the original stream under the same lock as its control and lease.
func (a *Application) fenceTakeover(ctx context.Context, t session.Session, ref string, p ControlProof) (ControlResult, func(), error) {
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	r, err := a.controlLocked(t, ref)
	if err != nil {
		return ControlResult{}, nil, err
	}
	if old, ok := a.leases.controls.results[controlResultKey(t.ID(), p)]; ok && old.reference == ref && time.Since(old.at) <= 5*time.Minute && terminalAdministrator(ctx) {
		return old.result, nil, nil
	}
	if r.view.Version != p.Version || r.view.OperationID != p.OperationID {
		return ControlResult{}, nil, ErrControlStale
	}
	if r.view.State == "stopping" || r.view.State == "failed" {
		return ControlResult{}, nil, ErrControlBusy
	}
	if r.wait != nil {
		r.wait.finish("superseded")
	}
	r.wait = nil
	a.access.mu.Lock()
	manualOnly := a.access.blocked[r.connection]
	for _, collab := range a.access.collabs {
		if collab.ref == ref && collab.State == "active" {
			collab.interrupt(errors.Join(ErrControlInterrupted, ErrControlStale))
			a.access.changeCollaboration(collab, "paused")
		}
	}
	a.access.mu.Unlock()
	if !manualOnly && r.view.State == "active" && r.view.Client.Kind == "agent" {
		opts, _ := ctx.Value(waitOptionsKey{}).(WaitOptions)
		if opts.Seconds == 0 {
			opts.Seconds = 180
		}
		r.wait = &interruptedTask{original: p, owner: r.view.Client, operationUse: r.operationUse, deadline: time.Now().Add(time.Duration(opts.Seconds) * time.Second), options: opts, done: make(chan struct{})}
	}
	result := a.stopControlLocked(r, ClientIdentityFromContext(ctx), "user_interrupted")
	lease := a.leases.leases[t.ID()]
	cancel := r.cancel
	return result, func() {
		if cancel != nil {
			cancel(ErrControlInterrupted)
		}
		go a.recoverControl(t, r, lease, result)
	}, nil
}

func (a *Application) stopControlLocked(r *sessionControl, requester session.ClientIdentity, reason string) ControlResult {
	result := ControlResult{SessionID: r.view.SessionID, Version: r.view.Version, OperationID: r.view.OperationID, Status: "stopping", Reason: reason, Recovery: "pending", RequestedBy: requester}
	r.view.State = "stopping"
	r.view.AIPaused = true
	r.view.Version = "CV-" + rand.Text()
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	a.retainControlResultLocked(r, result)
	return result
}

func (a *Application) expireControl(r *sessionControl, version, operation string) {
	a.leases.mu.Lock()
	if a.leases.controls.entries[r.reference] != r || r.view.State != "active" || r.view.Version != version || r.view.OperationID != operation || time.Now().Before(r.view.ExpiresAt) {
		a.leases.mu.Unlock()
		return
	}
	// Retirement is already authoritative even if its callback is queued.
	// Applying the TTL recovery here would close an otherwise untouched stream.
	if r.writer.revoked() || (r.credential != nil && r.credential.accessDenied()) {
		a.leases.mu.Unlock()
		a.retireClientControl(r, version)
		return
	}
	result := a.stopControlLocked(r, session.ClientIdentity{}, "control_expired")
	lease, cancel := a.leases.leases[r.view.SessionID], r.cancel
	original, _ := a.manager.Get(r.reference)
	a.leases.mu.Unlock()
	if cancel != nil {
		cancel(ErrControlStale)
	}
	go a.recoverControl(original, r, lease, result)
}

// recoverControl never forwards caller-selected bytes or kills external processes.
// Known managed workers restore through their own private path. Unknown raw or
// external execution is fenced and closed rather than falsely marked safe.
func (a *Application) recoverControl(original session.Session, r *sessionControl, lease SessionLease, result ControlResult) {
	// The expiry timer can outlive its registration. A lease that arrived
	// under the same Session ID belongs to an independent operation.
	if lease.sessionReference != r.reference {
		lease = SessionLease{}
	}
	restored := false
	if lease.Owner == "" {
		gate, releaseGate := a.leases.borrowGate(result.SessionID)
		defer releaseGate()
		if gate.TryLock() {
			a.leases.mu.Lock()
			restored = !r.touched
			a.leases.mu.Unlock()
			gate.Unlock()
		}
	} else if lease.controlKind == "debug" {
		restored = a.stopControlDebug(lease)
	} else if lease.controlKind == "command" || lease.controlKind == "transfer" {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			a.leases.mu.Lock()
			current, exists := a.leases.leases[result.SessionID]
			a.leases.mu.Unlock()
			if !exists || current.Owner != lease.Owner {
				a.leases.mu.Lock()
				restored = r.recovered
				a.leases.mu.Unlock()
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	t, ref, _ := a.manager.GetWithReference(result.SessionID)
	if ref != r.reference {
		// Recovery evidence belongs only to the original stream.
		t = nil
	}
	if t == nil || t.State() != session.StateOpen {
		restored = false
	}
	if result.RequestedBy.ID == "" {
		restored = false
	}
	if !restored {
		terminal, claimed := a.manager.TakeRegistrationForClose(result.SessionID, r.reference)
		if claimed || a.manager.RegistrationClosing(r.reference) {
			result.Recovery = "session_closing"
			a.leases.mu.Lock()
			a.retainControlResultLocked(r, result)
			a.leases.mu.Unlock()
		}
		if claimed {
			_ = a.manager.CloseRemoved(terminal, r.reference, "control_recovery")
		}
		switch err := r.closeResult.Wait(); {
		case err == nil:
			result.Recovery = "session_closed"
		case errors.Is(err, session.ErrCloseUnconfirmed):
			result.Recovery = "close_unknown"
		default:
			result.Recovery = "close_failed"
		}
	}
	a.leases.mu.Lock()
	if restored {
		r.view.State = "human"
		r.view.Client = result.RequestedBy
		r.humanOwner = result.RequestedBy
		result.Status = "taken_over"
		result.Recovery = "restored"
	} else {
		r.view.State = "failed"
		result.Status = "failed"
		if r.wait != nil {
			r.wait.finish("recovery_failed")
		}
	}
	r.view.OperationID = ""
	r.view.ExpiresAt = time.Time{}
	r.cancel = nil
	r.finishCredential()
	a.retainControlResultLocked(r, result)
	r.owner = resultOwner{}
	a.leases.mu.Unlock()
	if original != nil {
		original.PublishEvent(session.Event{Type: session.EventOperationState, Actor: "system", Client: result.RequestedBy, Metadata: map[string]any{"operation": "control", "result": result}})
	}
}

func (a *Application) stopControlDebug(lease SessionLease) bool {
	a.debug.mu.Lock()
	var run *debugRun
	for _, candidate := range a.debug.runs {
		if candidate.owner == lease.Owner && candidate.reference == lease.sessionReference && candidate.terminal.ID() == lease.SessionID {
			run = candidate
			break
		}
	}
	a.debug.mu.Unlock()
	if run == nil {
		return false
	}
	// The Host has already fenced this registration. Only its captured
	// debugger may finish recovery, even if the caller has since left.
	run.op.Lock()
	defer run.op.Unlock()
	switch run.status().State {
	case "closed":
		return true
	case "failed":
		return false
	default:
		return run.stop(nil) == nil && run.status().State == "closed"
	}
}

// bindControlCancellation pins the worker's cancellation hook until its cleanup
// returns. The mutex never spans cancellation, I/O or worker joins.
func (a *Application) bindControlCancellation(id, reference, owner string, cancel context.CancelCauseFunc) func() {
	a.leases.mu.Lock()
	lease := a.leases.leases[id]
	r := a.leases.controls.entries[lease.sessionReference]
	if r == nil || lease.sessionReference != reference || !lease.heldBy(taskLeaseOwner(owner)) || lease.controlVersion == "" {
		a.leases.mu.Unlock()
		return func() {}
	}
	r.cancel = cancel
	r.cancelOwner = owner
	stale := r.view.State == "stopping" || lease.controlVersion != r.view.Version
	a.leases.mu.Unlock()
	if stale {
		cancel(ErrControlInterrupted)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			a.leases.mu.Lock()
			if r.cancelOwner == owner {
				r.cancel = nil
				r.cancelOwner = ""
			}
			a.leases.mu.Unlock()
		})
	}
}

func (a *Application) controlRecovered(id, reference, owner string) {
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	if lease, ok := a.leases.leases[id]; ok && lease.sessionReference == reference && lease.heldBy(taskLeaseOwner(owner)) {
		if r := a.leases.controls.entries[lease.sessionReference]; r != nil {
			r.recovered = true
			// The command's verified end marker accounts for its managed writes.
			// Keep raw and explicit scopes fenced, even after their lease ends.
			if lease.controlKind == "command" && r.lifetime == managedScope && r.view.State == "active" && r.view.Version == lease.controlVersion {
				r.touched = false
			}
		}
	}
}

// bindPreparingControl covers managed preparation before the first lease. A
// cancelled preparer must pass lease admission again before touching the device.
func (a *Application) bindPreparingControl(reference string, p ControlProof, cancel context.CancelFunc) func() {
	a.leases.mu.Lock()
	r := a.leases.controls.entries[reference]
	if r == nil || r.view.Version != p.Version || r.view.OperationID != p.OperationID {
		a.leases.mu.Unlock()
		cancel()
		return func() {}
	}
	token := "preparing-" + rand.Text()
	r.cancelOwner, r.cancel = token, func(error) { cancel() }
	a.leases.mu.Unlock()
	return func() {
		a.leases.mu.Lock()
		defer a.leases.mu.Unlock()
		if r.cancelOwner == token {
			r.cancel = nil
			r.cancelOwner = ""
		}
		if r.lifetime != explicitScope && r.view.Version == p.Version && r.view.OperationID == p.OperationID && r.view.State == "active" {
			if lease := a.leases.leases[r.view.SessionID]; lease.sessionReference != reference {
				finishControlLocked(r)
			}
		}
	}
}

// CloseSession admits a local operator or a credentialed management request.
// Removal is atomic with the version check; potentially blocking Close runs
// after releasing control locks and never targets a reused registration.
func (a *Application) CloseSession(ctx context.Context, id string) (session.SessionInfo, error) {
	if err := ctx.Err(); err != nil {
		return session.SessionInfo{}, err
	}
	if err := CheckClientAccess(ctx, ClientManage); err != nil {
		return session.SessionInfo{}, err
	}
	if localOperator(ctx) {
		return a.closeSession(ctx, id)
	}
	ctx = ExternalControl(ctx)
	if err := RequireControlIdentity(ctx); err != nil {
		return session.SessionInfo{}, err
	}
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return session.SessionInfo{}, err
	}
	a.observeAgentRegistration(ctx, t.ID(), ref)
	if err = a.validateControlIdentity(ctx, t.ID()); err != nil {
		return session.SessionInfo{}, err
	}
	var info session.SessionInfo
	for _, candidate := range a.ListSessions() {
		if candidate.ID == t.ID() && candidate.Metadata.Reference == ref {
			info = candidate
			break
		}
	}
	a.leases.mu.Lock()
	r, err := a.controlLocked(t, ref)
	if err != nil {
		a.leases.mu.Unlock()
		return session.SessionInfo{}, err
	}
	p, ok := ctx.Value(controlProofKey{}).(ControlProof)
	if !ok || p.Version == "" {
		a.leases.mu.Unlock()
		return session.SessionInfo{}, ErrControlRequired
	}
	if p.Version != r.view.Version || p.OperationID != r.view.OperationID {
		a.leases.mu.Unlock()
		return session.SessionInfo{}, ErrControlStale
	}
	removed, exists := a.manager.TakeRegistrationForClose(t.ID(), ref)
	a.leases.mu.Unlock()
	if !exists {
		return session.SessionInfo{}, ErrSessionNotFound
	}
	err = a.closeDisconnectedRegistration(removed, ref, "client_close")
	return info, err
}
