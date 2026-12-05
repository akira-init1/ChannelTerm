package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

// ErrManualOnly denies external automation access to a protected connection.
var ErrManualOnly = errors.New("this connection is restricted to manual use")

type connectionAccess struct {
	collabs        map[string]*collaborationRecord
	collabRevision uint64
	mu             sync.Mutex
	update         sync.Mutex
	blocked        map[config.ManualConnection]bool
	channelValves  map[string]channelVeto
	valveRevision  uint64
	calls          map[*protectedCall]config.ManualConnection
	// bindings retains each verified target until its final independent use
	// releases the OS claim. Both terminal and file policy use this identity.
	bindings         map[string]channelBinding
	terminalReload   sync.Mutex                                // serializes terminal rule reads and publication
	terminalPolicies map[string]terminalPolicy                 // a bound reference starts with an empty policy
	business         map[string]map[string]activeBusinessGrant // verified reference -> Agent ID
}

type channelBinding struct {
	channel    config.SavedChannel
	reference  string
	sessionID  string
	generation string
}
type protectedCall struct {
	filteredInventory  bool   // each returned row separately passed resource authorization
	channelID          string // original verified ownership, independent of a later rebind
	cancel             context.CancelCauseFunc
	revoked            error  // guarded by connectionAccess.mu, including after a later allow
	readRef            string // set only for observations of terminal data
	readerID, issuance string
	temporary          context.Context // synchronous delivery fence if removal races the cleanup callback
	manual             bool
}
type guardedRegistrationKey struct{}
type guardedRegistration struct {
	manager   *session.Manager
	reference string
}

// matchesRequestRegistration keeps all lookups in a targeted request on the
// original Host registration, including after an opaque Session ID is reused.
// A direct call without a captured target still resolves its first registration.
func (a *Application) matchesRequestRegistration(ctx context.Context, ref string) bool {
	target, captured := ctx.Value(guardedRegistrationKey{}).(guardedRegistration)
	return !captured || target.manager == a.manager && target.reference == ref
}

// retainedRegistrationScope validates any supplied instance and the enclosing
// request's target. Compare its result with the reference captured at admission,
// even after the Session closes. An empty scope permits credential-level reads.
func (a *Application) retainedRegistrationScope(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var scope string
	client := ClientIdentityFromContext(ctx)
	if client.InstanceID != "" || client.ParentInstanceID != "" || client.OperationID != "" || ctx.Value(instanceProofKey{}) != nil {
		var err error
		scope, err = a.instanceTargetReference(ctx)
		if err != nil {
			return "", err
		}
	}
	target, captured := ctx.Value(guardedRegistrationKey{}).(guardedRegistration)
	if !captured {
		return scope, nil
	}
	if target.manager != a.manager || target.reference == "" || scope != "" && target.reference != scope {
		return "", ErrClientInstance
	}
	return target.reference, nil
}

func connectionKey(transport, endpoint string) config.ManualConnection {
	if transport == "serial" {
		endpoint = serialtransport.EndpointKey(endpoint)
	}
	if transport == "ssh" {
		if user, address, ok := strings.Cut(endpoint, "@"); ok {
			endpoint = user + "@" + strings.ToLower(address)
		}
	}
	return config.ManualConnection{Transport: transport, Endpoint: endpoint}
}
func (a *Application) connectionFor(id string) config.ManualConnection {
	transport, key := a.manager.ConnectionEndpoint(id)
	return registeredConnectionKey(transport, key)
}

func registeredConnectionKey(transport, key string) config.ManualConnection {
	if transport == "serial" {
		return config.ManualConnection{Transport: transport, Endpoint: serialtransport.PortNameKey(key)}
	}
	return connectionKey(transport, key)
}
func manualClient(ctx context.Context) bool {
	return localOperator(ctx) || ClientIdentityFromContext(ctx).Kind == "user" && CheckClientAccess(ctx, ClientRead) == nil
}
func (a *Application) checkConnectionAccess(ctx context.Context, key config.ManualConnection) error {
	if manualClient(ctx) {
		return nil
	}
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if a.access.blocked[key] {
		return ErrManualOnly
	}
	return a.access.channelAdmissionLocked(ctx, a.access.callChannelLocked(ctx, ""), key)
}

// VisibleSessions returns the inventory an observer can inspect. Each row is
// checked against its original registration before exposing connection metadata.
func (a *Application) VisibleSessions(ctx context.Context) ([]session.SessionInfo, error) {
	if err := a.checkHostInventoryRead(ctx); err != nil {
		return nil, err
	}
	listed := a.ListSessions()
	visible := listed[:0]
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	for _, row := range listed {
		ref := row.Metadata.Reference
		if a.checkTerminalObservationLocked(ctx, row.ID, ref, a.connectionFor(ref)) == nil {
			visible = append(visible, row)
		}
	}
	return visible, ctx.Err()
}

// GuardSessionCall registers a cancellable external call. Its completion check
// discards buffered results even if the underlying reader raced cancellation.
func (a *Application) GuardSessionCall(ctx context.Context, id string) (context.Context, func() error, error) {
	if id == "" {
		return ctx, func() error { return nil }, nil
	}
	_, metadata, endpoint := a.manager.LookupRegistration(strings.TrimSpace(id))
	if !a.matchesRequestRegistration(ctx, metadata.Reference) {
		return nil, nil, ErrSessionNotFound
	}
	ctx = context.WithValue(ctx, guardedRegistrationKey{}, guardedRegistration{a.manager, metadata.Reference})
	return a.guardConnection(ctx, registeredConnectionKey(metadata.Transport, endpoint))
}

func (a *Application) guardConnection(ctx context.Context, key config.ManualConnection) (context.Context, func() error, error) {
	if manualClient(ctx) {
		return ctx, func() error { return nil }, nil
	}
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if a.access.blocked[key] {
		return nil, nil, ErrManualOnly
	}
	return a.trackAccessLocked(ctx, key, &protectedCall{})
}

func (a *Application) trackAccessLocked(ctx context.Context, key config.ManualConnection, call *protectedCall) (context.Context, func() error, error) {
	call.channelID = a.access.callChannelLocked(ctx, call.readRef)
	if !call.manual && !call.filteredInventory {
		if err := a.access.channelAdmissionLocked(ctx, call.channelID, key); err != nil {
			return nil, nil, err
		}
	}
	// Each caller owns its cancellation registration. An independent worker
	// may keep request values after the originating request has finished.
	child, cancel := context.WithCancelCause(ctx)
	var use *credentialUse
	if parent := requestCredentialUse(ctx); parent != nil {
		var err error
		use, err = parent.retain(cancel)
		if err != nil {
			cancel(err)
			return nil, nil, err
		}
		child = context.WithValue(child, credentialUseKey{}, use)
	}
	call.cancel = cancel
	if a.access.calls == nil {
		a.access.calls = make(map[*protectedCall]config.ManualConnection)
	}
	a.access.calls[call] = key
	return child, func() error {
		a.access.mu.Lock()
		defer a.access.mu.Unlock()
		delete(a.access.calls, call)
		// Ordinary request cancellation can precede revocation. Remember
		// the policy independently of the context's first cancellation cause.
		denied := call.revoked
		if use != nil && use.finish() {
			denied = ErrClientPermissionDenied
		}
		if denied == nil && call.temporary != nil && call.temporary.Err() != nil {
			denied = ErrClientPermissionDenied
		}
		if denied == nil {
			denied = checkCapturedValve(ctx)
		}
		if denied == nil && errors.Is(context.Cause(child), ErrManualOnly) {
			denied = ErrManualOnly
		}
		cancel(nil)
		return denied
	}, nil
}

// SetManualOnly persists endpoint policy and fences all matching calls and active
// agent operations, including independent SSH shells. Disabling starts no work.
func (a *Application) SetManualOnly(ctx context.Context, id string, p ControlProof, enabled bool) (ControlStatus, error) {
	if err := requireHumanControl(ctx); err != nil {
		return ControlStatus{}, err
	}
	if ClientIdentityFromContext(ctx).ParentInstanceID != "" {
		return ControlStatus{}, ErrClientPermissionDenied
	}
	a.access.update.Lock()
	defer a.access.update.Unlock()
	t, ref, err := a.controlTarget(ctx, id)
	if err != nil {
		return ControlStatus{}, err
	}
	if err = a.validateControlIdentity(ctx, t.ID()); err != nil {
		return ControlStatus{}, err
	}
	status, err := a.SessionControl(ctx, ref)
	if err != nil {
		return ControlStatus{}, err
	}
	if p.Version != status.Version || p.OperationID != status.OperationID {
		return ControlStatus{}, ErrControlStale
	}
	key := a.connectionFor(ref)
	if key.Endpoint == "" {
		return ControlStatus{}, ErrSessionNotFound
	}
	saveErr := a.setConnectionPolicy(ctx, key, enabled)

	if enabled {
		for _, info := range a.ListSessions() {
			other := info.Metadata.Reference
			if a.connectionFor(other) != key {
				continue
			}
			// The human authorized this endpoint-wide fence. Each sibling
			// cleanup must target only the registration in this snapshot.
			cleanup := context.WithValue(ctx, guardedRegistrationKey{}, guardedRegistration{a.manager, other})
			a.leases.mu.Lock()
			if r := a.leases.controls.entries[other]; r != nil && r.wait != nil {
				r.wait.finish("superseded")
				r.wait = nil
			}
			a.leases.mu.Unlock()
			view, e := a.SessionControl(cleanup, other)
			if e != nil || view.State != "active" || view.Client.Kind != "agent" {
				continue
			}
			if _, e = a.TakeControl(cleanup, other, ControlProof{Version: view.Version, OperationID: view.OperationID}); e != nil && !errors.Is(e, ErrControlStale) && !errors.Is(e, ErrSessionNotFound) {
				return ControlStatus{}, e
			}
		}
	}
	if saveErr != nil {
		return ControlStatus{}, saveErr
	}
	return a.SessionControl(ctx, ref)
}

// ManualConnections lists protected endpoint keys for the authenticated operator.
func (a *Application) ManualConnections(ctx context.Context) ([]config.ManualConnection, error) {
	if err := requireHumanControl(ctx); err != nil {
		return nil, err
	}
	if err := a.validateControlIdentity(ctx, ""); err != nil {
		return nil, err
	}
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	keys := make([]config.ManualConnection, 0, len(a.access.blocked))
	for key := range a.access.blocked {
		keys = append(keys, key)
	}
	return keys, nil
}

// SetSavedConnectionPolicy applies a saved endpoint setting while disconnected.
// A live target requires a captured Session generation through SetManualOnly.
func (a *Application) SetSavedConnectionPolicy(ctx context.Context, transport, endpoint string, enabled bool) error {
	if err := requireHumanControl(ctx); err != nil {
		return err
	}
	if err := a.validateControlIdentity(ctx, ""); err != nil {
		return err
	}
	if (transport != "serial" && transport != "ssh") || len(endpoint) < 1 || len(endpoint) > 1024 || strings.ContainsFunc(endpoint, unicode.IsControl) {
		return errors.New("invalid saved connection")
	}
	a.access.update.Lock()
	defer a.access.update.Unlock()
	key := connectionKey(transport, endpoint)
	for _, info := range a.ListSessions() {
		if a.connectionFor(info.Metadata.Reference) == key {
			return ErrControlStale
		}
	}
	return a.setConnectionPolicy(ctx, key, enabled)
}

// A delegated login may open a shell. Preserve its existing endpoint pause
// during connection setup, independently of file subsystem admission.
func (a *Application) checkLoginPause(ctx context.Context, key config.ManualConnection) error {
	if manualClient(ctx) {
		return nil
	}
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	for _, r := range a.leases.controls.entries {
		if r.view.AIPaused && a.connectionFor(r.reference) == key {
			return ErrAgentPaused
		}
	}
	return nil
}

func (a *Application) sessionPaused(ref string) bool {
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	return a.sessionPausedLocked(ref)
}

func (a *Application) sessionPausedLocked(ref string) bool {
	r := a.leases.controls.entries[ref]
	return r != nil && r.view.AIPaused
}

func (a *Application) setConnectionPolicy(ctx context.Context, key config.ManualConnection, enabled bool) error {
	// Revoke reads and admission before filesystem waits. A failed durable save
	// leaves the live protection enabled and reports the persistence failure.
	if enabled {
		a.applyConnectionPolicy(key, true)
	}
	if a.configPath != "" {
		err := config.UpdateContext(ctx, a.configPath, func(file *config.File) error {
			file.ManualOnly = slices.DeleteFunc(file.ManualOnly, func(entry config.ManualConnection) bool { return connectionKey(entry.Transport, entry.Endpoint) == key })
			if enabled {
				if len(file.ManualOnly) >= 256 {
					return errors.New("manual connection limit reached")
				}
				file.ManualOnly = append(file.ManualOnly, key)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if !enabled {
		a.applyConnectionPolicy(key, false)
	}
	return nil
}
func (a *Application) applyConnectionPolicy(key config.ManualConnection, enabled bool) {
	a.access.mu.Lock()
	if enabled {
		a.access.blocked[key] = true
		for call, target := range a.access.calls {
			if target == key && !call.manual {
				call.revoked = ErrManualOnly
				call.cancel(ErrManualOnly)
			}
		}
	} else {
		delete(a.access.blocked, key)
	}
	a.access.mu.Unlock()
}
