package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

const (
	// ClientInstanceTTL bounds presence; expiration removes idle-policy retention
	// by explicit uses but never directly closes a Session or revokes a lease.
	ClientInstanceTTL  = 60 * time.Second
	maxClientInstances = 128
	maxInstanceUses    = 64
	instanceRetention  = 5 * time.Minute
)

var (
	// ErrClientInstance rejects missing, expired, foreign or invalid capabilities.
	ErrClientInstance = errors.New("client instance unavailable; register a new instance explicitly")
	// ErrClientInstanceLimit reports bounded presence storage exhaustion.
	ErrClientInstanceLimit = errors.New("client instance or usage capacity reached")
	// ErrClientInstanceInput reports invalid public presence metadata.
	ErrClientInstanceInput = errors.New("invalid client instance request")
)

// InstanceProof is a private, credential-bound presence capability, not write permission.
type InstanceProof struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	UseID  string `json:"use_id,omitempty"`
}

type instanceProofKey struct{}
type parentOperationKey struct{}

// explicitUseID is the durable operation selected in a validated instance proof.
// Per-call use IDs provide provenance and expire when the request returns.
func explicitUseID(ctx context.Context) string {
	proof, _ := ctx.Value(instanceProofKey{}).(InstanceProof)
	return proof.UseID
}

// WithInstanceProof carries untrusted adapter input for Application validation.
func WithInstanceProof(ctx context.Context, proof InstanceProof) context.Context {
	return context.WithValue(ctx, instanceProofKey{}, proof)
}

// InstanceUse describes explicit observation/monitoring or an operation, never a lease.
type InstanceUse struct {
	reference   string // Registration captured at admission; never serialized as a capability.
	observation *instanceObservation
	ID          string `json:"id"`
	SessionID   string `json:"session_id"`
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Active      bool   `json:"active"`
}

// ClientInstance is a public snapshot. Offline does not mean its accepted work stopped.
type ClientInstance struct {
	ID                string                 `json:"id"`
	Client            session.ClientIdentity `json:"client"`
	Name              string                 `json:"name"`
	DeclaredEntry     string                 `json:"declared_entry"`
	ParentInstanceID  string                 `json:"parent_instance_id,omitempty"`
	ParentOperationID string                 `json:"parent_operation_id,omitempty"`
	State             string                 `json:"state"`
	ExpiresAt         time.Time              `json:"expires_at"`
	Uses              []InstanceUse          `json:"uses"`
	UsesTruncated     bool                   `json:"uses_truncated"`
}

// InstanceRegistration supplies display claims and an optional one-use parent delegation.
type InstanceRegistration struct {
	Name       string `json:"name"`
	Entry      string `json:"entry"`
	Delegation string `json:"delegation,omitempty"`
}

type instanceRecord struct {
	expiryReported bool   // diagnostic edge only; presence authority still uses ExpiresAt
	credential     string // issuance verified when this instance registered
	view           ClientInstance
	secret         [32]byte
	uses           map[string]InstanceUse
	keys           map[string]string
	targetRef      string // immutable registration of the delegated parent use
}
type instanceDelegation struct {
	parentID, operationID, targetRef string
	expires                          time.Time
}
type clientInstances struct {
	mu          sync.Mutex
	observers   sync.WaitGroup   // Published guarded uses; drain seals admission before waiting.
	now         func() time.Time // Tests control expiry without sleeps or background sweep goroutines.
	entries     map[string]*instanceRecord
	delegations map[[32]byte]instanceDelegation
}

func (r *clientInstances) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// sweep only removes expired presence metadata. Accepted operations retain value
// copies of provenance; active calls pin their record until their deferred cleanup.
func (r *clientInstances) sweep(now time.Time, leases map[string][]InstanceUse) {
	for id, entry := range r.entries {
		active := len(leases[id]) != 0
		for _, use := range entry.uses {
			active = active || use.Active
		}
		if !active && now.After(entry.view.ExpiresAt.Add(instanceRetention)) {
			entry.stopObservations()
			delete(r.entries, id)
		}
	}
	for key, delegation := range r.delegations {
		if !now.Before(delegation.expires) {
			delete(r.delegations, key)
		}
	}
}

func presenceText(s string, max int) bool {
	return s != "" && len(s) <= max && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, unicode.IsControl)
}

// RegisterClientInstance creates a volatile instance under the authenticated caller.
// Claimed executable/entry names are display metadata, never verified identity.
func (a *Application) RegisterClientInstance(ctx context.Context, q InstanceRegistration) (ClientInstance, InstanceProof, error) {
	if err := ctx.Err(); err != nil {
		return ClientInstance{}, InstanceProof{}, err
	}
	if !presenceText(q.Name, 128) || !presenceText(q.Entry, 32) || len(q.Delegation) > 128 {
		return ClientInstance{}, InstanceProof{}, ErrClientInstanceInput
	}
	client := ClientIdentityFromContext(ctx)
	// Presence does not invent an authenticated human for stdio/local callers.
	if client.ID == "" {
		client = session.ClientIdentity{Name: "Local account", Kind: "unknown"}
	}
	client.InstanceID, client.ParentInstanceID, client.OperationID, client.Entry, client.DeclaredEntry = "", "", "", "", ""
	leases := a.instanceLeaseUses()
	r := &a.instances
	r.mu.Lock()
	defer a.unlockAndReport(a.expiredInstancesLocked(r.clock()))
	if a.idle.draining {
		return ClientInstance{}, InstanceProof{}, ErrHostDraining
	}
	now := r.clock()
	r.sweep(now, leases)
	var ticket [sha256.Size]byte
	var parent instanceDelegation
	if q.Delegation != "" {
		ticket = sha256.Sum256([]byte(q.Delegation))
		var ok bool
		parent, ok = r.delegations[ticket]
		if !ok || !now.Before(parent.expires) {
			return ClientInstance{}, InstanceProof{}, ErrClientInstance
		}
		p := r.entries[parent.parentID]
		if !p.matchesCredential(ctx) || p.view.State == "ended" || !now.Before(p.view.ExpiresAt) {
			return ClientInstance{}, InstanceProof{}, ErrClientInstance
		}
		use, ok := p.uses[parent.operationID]
		if !ok || use.reference != parent.targetRef || !a.liveOperationUse(use) {
			return ClientInstance{}, InstanceProof{}, ErrClientInstance
		}
	}
	if len(r.entries) >= maxClientInstances {
		// Short CLI invocations must not exhaust admission merely by leaving
		// retained history. Evict only the oldest offline record with no work.
		var oldest *instanceRecord
		for _, e := range r.entries {
			if e.view.State != "ended" && now.Before(e.view.ExpiresAt) || len(leases[e.view.ID]) != 0 {
				continue
			}
			active := false
			for _, use := range e.uses {
				active = active || use.Active
			}
			if !active && (oldest == nil || e.view.ExpiresAt.Before(oldest.view.ExpiresAt)) {
				oldest = e
			}
		}
		if oldest == nil {
			return ClientInstance{}, InstanceProof{}, ErrClientInstanceLimit
		}
		oldest.stopObservations()
		delete(r.entries, oldest.view.ID)
	}
	if q.Delegation != "" {
		delete(r.delegations, ticket)
	}
	a.idle.epoch++
	a.idle.exitSince = time.Time{}
	proof := InstanceProof{ID: "CI-" + rand.Text(), Secret: rand.Text()}
	view := ClientInstance{ID: proof.ID, Client: client, Name: q.Name, DeclaredEntry: q.Entry, ParentInstanceID: parent.parentID, ParentOperationID: parent.operationID, State: "online", ExpiresAt: now.Add(ClientInstanceTTL), Uses: []InstanceUse{}}
	if r.entries == nil {
		r.entries = make(map[string]*instanceRecord)
	}
	r.entries[proof.ID] = &instanceRecord{view: view, credential: credentialGeneration(ctx), secret: sha256.Sum256([]byte(proof.Secret)), uses: make(map[string]InstanceUse), keys: make(map[string]string), targetRef: parent.targetRef}
	return view, proof, nil
}

// A stable client ID survives rotation. Reusing it cannot revive the old
// presence proof, its live control or an unconsumed delegation.
func (e *instanceRecord) matchesCredential(ctx context.Context) bool {
	return e != nil && e.view.Client.ID == ClientIdentityFromContext(ctx).ID && e.credential == credentialGeneration(ctx)
}

func (r *clientInstances) authenticate(ctx context.Context, proof InstanceProof, allowEnded bool) (*instanceRecord, error) {
	e := r.entries[proof.ID]
	digest := sha256.Sum256([]byte(proof.Secret))
	if !e.matchesCredential(ctx) || len(proof.Secret) > 128 || subtle.ConstantTimeCompare(digest[:], e.secret[:]) != 1 {
		return nil, ErrClientInstance
	}
	if !allowEnded && (e.view.State == "ended" || !r.clock().Before(e.view.ExpiresAt)) {
		return nil, ErrClientInstance
	}
	return e, nil
}

func (r *clientInstances) snapshot(e *instanceRecord) ClientInstance {
	view := e.view
	if view.State != "ended" && !r.clock().Before(view.ExpiresAt) {
		view.State = "expired"
	}
	view.Uses = make([]InstanceUse, 0, len(e.uses))
	for _, use := range e.uses {
		if (view.State == "online" || use.Active) && use.observation.valid() {
			view.Uses = append(view.Uses, use)
		}
	}
	sort.Slice(view.Uses, func(i, j int) bool { return view.Uses[i].ID < view.Uses[j].ID })
	return view
}

// RenewClientInstance renews only presence; it never renews device leases or uses other instances.
func (a *Application) RenewClientInstance(ctx context.Context, proof InstanceProof) (ClientInstance, error) {
	r := &a.instances
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.authenticate(ctx, proof, false)
	if err != nil {
		return ClientInstance{}, err
	}
	e.view.ExpiresAt = r.clock().Add(ClientInstanceTTL)
	return r.snapshot(e), nil
}

// EndClientInstance drops the instance's monitors and checks their registrations
// for idle release. Repeated end calls are harmless; accepted work stays protected.
func (a *Application) EndClientInstance(ctx context.Context, proof InstanceProof) error {
	r := &a.instances
	r.mu.Lock()
	e, err := r.authenticate(ctx, proof, true)
	if err != nil || e.view.State == "ended" {
		r.mu.Unlock()
		return err
	}
	events := a.expiredInstancesLocked(r.clock())
	wasLive := r.clock().Before(e.view.ExpiresAt)
	targets := make(map[string]bool)
	for _, use := range e.uses {
		a.noteDepartureLocked(ctx, e, use)
		if _, pending := a.idle.detached[use.reference]; pending {
			targets[use.reference] = true
		}
	}
	e.view.State = "ended"
	e.view.ExpiresAt = r.clock()
	e.stopObservations()
	if wasLive && a.observe != nil {
		refs := make(map[string]bool)
		for _, use := range e.uses {
			if !use.Active {
				refs[use.reference] = true
			}
		}
		events = a.lastUsersLocked(events, refs, "instance_ended", r.clock())
	}
	r.mu.Unlock()
	a.reportLifecycle(events)
	for ref := range targets {
		err = errors.Join(err, a.reclaimDetached(ctx, ref))
	}
	return err
}

// ListClientInstances returns bounded public presence without refreshing it.
func (a *Application) ListClientInstances(ctx context.Context) ([]ClientInstance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	leases := a.instanceLeaseUses()
	r := &a.instances
	r.mu.Lock()
	defer a.unlockAndReport(a.expiredInstancesLocked(r.clock()))
	r.sweep(r.clock(), leases)
	views := make([]ClientInstance, 0, len(r.entries))
	for _, e := range r.entries {
		view := r.snapshot(e)
		for _, use := range leases[e.view.ID] {
			if len(view.Uses) >= maxInstanceUses {
				view.UsesTruncated = true
				break
			}
			view.Uses = append(view.Uses, use)
		}
		views = append(views, view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })
	return views, nil
}

// SetClientUse records explicit observation, monitoring or an operation scope.
// key is local to this instance, allowing multiple views of the same Session.
// Observations require continuous read access. Operation scopes support delegation
// and do not retain the Session until work is admitted.
func (a *Application) SetClientUse(ctx context.Context, proof InstanceProof, key, target, kind string) (InstanceUse, error) {
	if !presenceText(key, 128) || (kind != "observe" && kind != "monitor" && kind != "operation") {
		return InstanceUse{}, ErrClientInstanceInput
	}
	if outer, ok := ctx.Value(instanceProofKey{}).(InstanceProof); ok && (outer.ID != proof.ID || outer.UseID != "" && outer.UseID != proof.UseID) {
		return InstanceUse{}, ErrClientInstance
	}
	var observation *instanceObservation
	if kind != "operation" {
		var err error
		target, observation, err = a.prepareObservation(ctx, proof, target)
		if err != nil {
			return InstanceUse{}, err
		}
	}
	use, err := a.setClientUse(ctx, proof, key, target, kind, observation)
	if observation != nil && use.observation != observation {
		observation.release()
	}
	return use, err
}

func (a *Application) setClientUse(ctx context.Context, proof InstanceProof, key, target, kind string, observation *instanceObservation) (InstanceUse, error) {
	r := &a.instances
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.idle.draining {
		return InstanceUse{}, ErrHostDraining
	}
	terminal, ref, ok := a.manager.GetWithReference(strings.TrimSpace(target))
	if !ok || terminal.State() != session.StateOpen {
		return InstanceUse{}, ErrSessionNotFound
	}
	e, err := r.authenticate(ctx, proof, false)
	if err != nil {
		return InstanceUse{}, err
	}
	scope, err := e.proofTarget(proof)
	if err != nil || scope != "" && scope != ref || !a.matchesRequestRegistration(ctx, ref) {
		return InstanceUse{}, ErrClientInstance
	}
	if err := ctx.Err(); err != nil {
		return InstanceUse{}, err
	}
	if !observation.valid() {
		return InstanceUse{}, ErrClientPermissionDenied
	}
	if id := e.keys[key]; id != "" {
		use := e.uses[id]
		if use.observation.valid() {
			if use.reference != ref || use.Kind != kind {
				return InstanceUse{}, ErrClientInstanceInput
			}
			return use, nil
		}
		// A withdrawal followed by a new grant creates a distinct use even
		// when the old cancellation callback has not acquired the lock yet.
		delete(e.uses, id)
		delete(e.keys, key)
	}
	if len(e.uses) >= maxInstanceUses {
		return InstanceUse{}, ErrClientInstanceLimit
	}
	if kind == "monitor" {
		delete(a.idle.detached, ref)
	}
	if kind != "operation" {
		a.touchIdleLocked(terminal.ID())
	}
	use := InstanceUse{ID: "CU-" + rand.Text(), SessionID: terminal.ID(), Kind: kind, Label: key, reference: ref, observation: observation}
	e.uses[use.ID], e.keys[key] = use, use.ID
	if observation != nil {
		observation.watch(a, e, use)
	}
	return use, nil
}

// EndClientUse ends one explicit use. The default HTTP policy immediately
// releases the original Session when the last human monitor leaves it idle.
func (a *Application) EndClientUse(ctx context.Context, proof InstanceProof, id string) error {
	r := &a.instances
	r.mu.Lock()
	e, err := r.authenticate(ctx, proof, true)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	use, ok := e.uses[id]
	if !ok || use.Active {
		r.mu.Unlock()
		if ok {
			return ErrClientInstanceInput
		}
		return nil
	}
	a.observeAgentRegistration(ctx, use.SessionID, use.reference)
	events := a.expiredInstancesLocked(r.clock())
	delete(e.keys, use.Label)
	delete(e.uses, id)
	if use.observation != nil {
		use.observation.cancel()
	}
	if use.Kind != "operation" {
		a.touchIdleLocked(use.SessionID)
	}
	a.noteDepartureLocked(ctx, e, use)
	_, pending := a.idle.detached[use.reference]
	if a.observe != nil && e.view.State != "ended" && r.clock().Before(e.view.ExpiresAt) {
		events = a.lastUsersLocked(events, map[string]bool{use.reference: true}, "use_ended", r.clock())
	}
	r.mu.Unlock()
	a.reportLifecycle(events)
	if use.observation != nil {
		<-use.observation.done
	}
	if pending {
		return a.reclaimDetached(ctx, use.reference)
	}
	return nil
}

// Only an operation on a presently open registration can delegate device use.
// A retained record or a Host-wide operation has no device to delegate.
func (a *Application) liveOperationUse(use InstanceUse) bool {
	if use.Kind != "operation" || use.reference == "" {
		return false
	}
	t, ref, ok := a.manager.GetWithReference(use.SessionID)
	return ok && ref == use.reference && t.State() == session.StateOpen
}

// DelegateClientInstance issues a one-use, 30-second child-registration capability
// bound to the caller, live parent operation use and exact Session. It grants no writes.
func (a *Application) DelegateClientInstance(ctx context.Context, proof InstanceProof, useID string) (string, error) {
	leases := a.instanceLeaseUses()
	r := &a.instances
	r.mu.Lock()
	defer a.unlockAndReport(a.expiredInstancesLocked(r.clock()))
	r.sweep(r.clock(), leases)
	e, err := r.authenticate(ctx, proof, false)
	if err != nil {
		return "", err
	}
	use, ok := e.uses[useID]
	if !ok || !a.liveOperationUse(use) {
		return "", ErrClientInstanceInput
	}
	a.observeAgentRegistration(ctx, use.SessionID, use.reference)
	if len(r.delegations) >= maxClientInstances {
		return "", ErrClientInstanceLimit
	}
	secret := rand.Text()
	if r.delegations == nil {
		r.delegations = make(map[[32]byte]instanceDelegation)
	}
	r.delegations[sha256.Sum256([]byte(secret))] = instanceDelegation{parentID: e.view.ID, operationID: useID, targetRef: use.reference, expires: r.clock().Add(30 * time.Second)}
	return secret, nil
}

// BindClientInstance validates optional metadata and freezes provenance for one
// accepted call. Without a proof old callers remain instance-unknown. Adapter entry
// is supplied by trusted composition, unlike the client's declared executable label.
func (a *Application) BindClientInstance(ctx context.Context, entry string) (context.Context, error) {
	proof, supplied := ctx.Value(instanceProofKey{}).(InstanceProof)
	if !supplied {
		return ctx, nil
	}
	r := &a.instances
	r.mu.Lock()
	defer r.mu.Unlock()
	e, err := r.authenticate(ctx, proof, false)
	if err != nil {
		return ctx, err
	}
	client := e.view.Client
	if e.view.ParentOperationID != "" {
		ctx = context.WithValue(ctx, parentOperationKey{}, e.view.ParentOperationID)
	}
	client.InstanceID, client.ParentInstanceID, client.OperationID = e.view.ID, e.view.ParentInstanceID, e.view.ParentOperationID
	client.Entry, client.DeclaredEntry = entry, e.view.DeclaredEntry
	ref, err := e.proofTarget(proof)
	if err != nil {
		return ctx, err
	}
	if proof.UseID != "" {
		client.OperationID = proof.UseID
	}
	if ref != "" {
		if !a.matchesRequestRegistration(ctx, ref) {
			return ctx, ErrClientInstance
		}
		ctx = context.WithValue(ctx, guardedRegistrationKey{}, guardedRegistration{a.manager, ref})
	}
	return WithClientIdentity(ctx, client), nil
}

// proofTarget resolves only an operation use or the instance's original
// delegation. The caller holds the instance lock after verifying the proof.
func (e *instanceRecord) proofTarget(proof InstanceProof) (string, error) {
	if proof.UseID == "" {
		return e.targetRef, nil
	}
	use, ok := e.uses[proof.UseID]
	if !ok || use.Kind != "operation" {
		return "", ErrClientInstance
	}
	return use.reference, nil
}

// BeginBoundedRead holds the resolved registration only for this observation.
// Supplied instance or delegation restrictions still apply. An absent instance
// has no persistent use and cannot keep the registration between requests.
func (a *Application) BeginBoundedRead(ctx context.Context, target, label string) (context.Context, func(), error) {
	if err := CheckClientAccess(ctx, ClientRead); err != nil {
		return ctx, nil, err
	}
	if ctx.Value(instanceProofKey{}) != nil && ClientIdentityFromContext(ctx).InstanceID == "" {
		return ctx, nil, ErrClientInstance
	}
	if ClientIdentityFromContext(ctx).InstanceID != "" {
		return a.BeginClientCall(ctx, target, label, false)
	}
	ref, ok := a.manager.Reference(target)
	if !ok || !a.matchesRequestRegistration(ctx, ref) {
		return ctx, nil, ErrSessionNotFound
	}
	work, finish, err := a.beginHostWork(ctx, ref)
	if err != nil {
		return ctx, nil, err
	}
	return work, sync.OnceFunc(func() {
		finish()
		a.instances.mu.Lock()
		_, pending := a.idle.detached[ref]
		a.instances.mu.Unlock()
		if pending {
			_ = a.reclaimDetached(context.WithoutCancel(ctx), ref)
		}
	}), nil
}

// BeginClientCall tracks a request against its resolved Session until completion.
// Its cleanup is idempotent, and does not clear captured provenance used by async work.
func (a *Application) BeginClientCall(ctx context.Context, target, label string, operation bool) (context.Context, func(), error) {
	client := ClientIdentityFromContext(ctx)
	if client.InstanceID == "" || target == "" && !operation {
		if a.idle.policy.SessionTimeout != 0 && (target != "" || operation) {
			if controlExternal(ctx) {
				return ctx, nil, ErrIdleRegistration
			}
			ctx, finish, err := a.beginHostWork(ctx, "")
			return ctx, finish, err
		}
		return ctx, func() {}, nil
	}
	r := &a.instances
	r.mu.Lock()
	if a.idle.draining {
		r.mu.Unlock()
		return ctx, nil, ErrHostDraining
	}
	proof, _ := ctx.Value(instanceProofKey{}).(InstanceProof)
	e, err := r.authenticate(ctx, proof, false)
	if err != nil || e.view.ID != client.InstanceID {
		r.mu.Unlock()
		return ctx, nil, ErrClientInstance
	}
	resolved, ref := "", ""
	if target != "" {
		terminal, reference, ok := a.manager.GetWithReference(strings.TrimSpace(target))
		if !ok {
			r.mu.Unlock()
			return ctx, func() {}, nil
		}
		resolved, ref = terminal.ID(), reference
	}
	if e.targetRef != "" && e.targetRef != ref || !a.matchesRequestRegistration(ctx, ref) {
		r.mu.Unlock()
		return ctx, nil, ErrClientInstance
	}
	if proof.UseID != "" {
		use, exists := e.uses[proof.UseID]
		if !exists || use.reference != ref {
			r.mu.Unlock()
			return ctx, nil, ErrClientInstance
		}
	}
	if len(e.uses) >= maxInstanceUses {
		r.mu.Unlock()
		return ctx, nil, ErrClientInstanceLimit
	}
	kind := "observe"
	if operation {
		kind = "operation"
	}
	use := InstanceUse{ID: "CU-" + rand.Text(), SessionID: resolved, Kind: kind, Label: label, Active: true, reference: ref}
	e.uses[use.ID] = use
	a.touchIdleLocked(resolved)
	if operation && client.OperationID == "" {
		client.OperationID = use.ID
	}
	r.mu.Unlock()
	var once sync.Once
	return WithClientIdentity(ctx, client), func() {
		once.Do(func() {
			r.mu.Lock()
			delete(e.uses, use.ID)
			a.touchIdleLocked(resolved)
			_, pending := a.idle.detached[ref]
			r.mu.Unlock()
			if pending {
				// A cancelled GUI poll still owns its cleanup after its request ends.
				_ = a.reclaimDetached(context.WithoutCancel(ctx), ref)
			}
		})
	}, nil
}

// instanceLeaseUses snapshots existing authority without renewing or cancelling it.
// Lock ordering is lease snapshot first, then presence. Per-instance display is
// bounded; truncated snapshots must never be used to decide resource idleness.
func (a *Application) instanceLeaseUses() map[string][]InstanceUse {
	result := make(map[string][]InstanceUse)
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	add := func(lease SessionLease) {
		id := lease.Client.InstanceID
		if id == "" || len(result[id]) > maxInstanceUses {
			return
		}
		result[id] = append(result[id], InstanceUse{ID: "lease:" + lease.SessionID, SessionID: lease.SessionID, reference: lease.sessionReference, Kind: "operation", Label: string(lease.Type) + " lease", Active: true})
	}
	for _, lease := range a.leases.leases {
		add(lease)
	}
	for _, lease := range a.leases.recovering {
		add(lease)
	}
	return result
}
