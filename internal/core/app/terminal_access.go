package app

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func terminalAdministrator(ctx context.Context) bool {
	client := ClientIdentityFromContext(ctx)
	return localOperator(ctx) || client.Kind == "user" && client.ParentInstanceID == "" && CheckClientAccess(ctx, ClientManage) == nil
}

// ErrTerminalWriteGrantRequired means the original registration lacks a current
// raw-write permission for this credential issuance.
var ErrTerminalWriteGrantRequired = fmt.Errorf("%w: terminal write permission required on this registration", ErrClientPermissionDenied)

// Each continuously authorized issuance has one lifetime on this registration.
type terminalWriter struct {
	issuance string
	lifetime context.Context
	revoke   context.CancelFunc
}

type terminalWriterKey struct{}

func requestTerminalWriter(ctx context.Context) *terminalWriter {
	writer, _ := ctx.Value(terminalWriterKey{}).(*terminalWriter)
	return writer
}

func (w *terminalWriter) revoked() bool { return w != nil && w.lifetime.Err() != nil }

// writeTarget already authenticated the principal. A human delegate still has
// to prove its parent's live use and exact target at the Session write gate.
func (a *Application) admitRawWriter(ctx context.Context, ref string) (context.Context, error) {
	if localOperator(ctx) || CheckClientAccess(ctx, ClientManage) == nil {
		return ctx, nil
	}
	client := ClientIdentityFromContext(ctx)
	a.access.mu.Lock()
	writer := a.access.terminalPolicies[ref].writers[client.ID]
	a.access.mu.Unlock()
	original := requestTerminalWriter(ctx)
	if writer == nil || writer.issuance != credentialGeneration(ctx) || writer.revoked() || original != nil && original != writer {
		return nil, ErrTerminalWriteGrantRequired
	}
	return context.WithValue(ctx, terminalWriterKey{}, writer), nil
}

// ResolveChannelWriter captures the verified registration and the continuous
// raw-write grant for a saved Channel request. Use its returned context and
// reference together for admission, control and any subsequent device work.
func (a *Application) ResolveChannelWriter(ctx context.Context, id, nickname string) (context.Context, string, error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return nil, "", err
	}
	ref := a.BoundChannelReference(ctx, id, nickname)
	if ref == "" || !a.matchesRequestRegistration(ctx, ref) {
		return nil, "", ErrClientPermissionDenied
	}
	if !localOperator(ctx) {
		if err := a.validateControlIdentity(ctx, ref); err != nil {
			return nil, "", err
		}
	}
	writer, err := a.admitRawWriter(ctx, ref)
	if err != nil {
		return nil, "", err
	}
	return writer, ref, nil
}

type terminalPolicy struct {
	rule      config.TerminalAccessRule
	writers   map[string]*terminalWriter
	temporary context.Context // non-nil for the lifetime of an unbound registration
}

// Registration references are unique within a Host. Recording even an empty
// permission set makes binding a fence for waits admitted on the temporary Session.
func (p *connectionAccess) publishTerminalPolicyLocked(ref string, rule config.TerminalAccessRule, temporary context.Context) {
	if p.terminalPolicies == nil {
		p.terminalPolicies = make(map[string]terminalPolicy)
	}
	old := p.terminalPolicies[ref]
	policy := terminalPolicy{rule: rule, temporary: temporary, writers: make(map[string]*terminalWriter, len(rule.Write))}
	for id, writer := range old.writers {
		if temporary == old.temporary && rule.Write[id] == writer.issuance {
			policy.writers[id] = writer
		} else {
			// Cancellation marks the grant immediately. Cleanup callbacks run
			// outside this lock and can affect only their original registration.
			writer.revoke()
		}
	}
	for id, issuance := range rule.Write {
		if policy.writers[id] != nil {
			continue
		}
		parent := temporary
		if parent == nil {
			parent = context.Background()
		}
		lifetime, revoke := context.WithCancel(parent)
		policy.writers[id] = &terminalWriter{issuance: issuance, lifetime: lifetime, revoke: revoke}
	}
	p.terminalPolicies[ref] = policy
	for call := range p.calls {
		if call.readRef != ref || policy.temporary != nil && call.readerID == "" {
			// Local stdio observation of an unbound Session has its own admission.
			continue
		}
		if call.issuance == "" || policy.rule.Read[call.readerID] != call.issuance {
			call.revoked = ErrClientPermissionDenied
			call.cancel(call.revoked)
		}
	}
}

func (a *Application) checkTerminalObservationLocked(ctx context.Context, id, ref string, key config.ManualConnection) error {
	if current, ok := a.manager.Reference(id); !ok || current != ref {
		return ErrSessionNotFound
	}
	return a.checkTerminalReadPolicyLocked(ctx, ref, key)
}

// An archive from a bound registration still requires its original grant after
// closure. A successor with a different reference cannot authorize those bytes.
func (a *Application) checkTerminalReadPolicyLocked(ctx context.Context, ref string, key config.ManualConnection) error {
	if !manualClient(ctx) && a.access.blocked[key] {
		return ErrManualOnly
	}
	if terminalAdministrator(ctx) {
		return nil
	}
	policy, published := a.access.terminalPolicies[ref]
	client := ClientIdentityFromContext(ctx)
	if client.ID == "" && (!published || policy.temporary != nil) && CheckClientAccess(ctx, ClientRead) == nil {
		return nil // explicitly declared local stdio observer
	}
	tag := credentialGeneration(ctx)
	if tag == "" || policy.rule.Read[client.ID] != tag || policy.temporary != nil && policy.temporary.Err() != nil {
		return ErrClientPermissionDenied
	}
	return nil
}

func (a *Application) guardTerminalObservation(ctx context.Context, id, ref string, key config.ManualConnection) (context.Context, func() error, error) {
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if err := a.checkTerminalObservationLocked(ctx, id, ref, key); err != nil {
		return nil, nil, err
	}
	if terminalAdministrator(ctx) {
		return ctx, func() error { return nil }, nil
	}
	call := &protectedCall{readRef: ref, readerID: ClientIdentityFromContext(ctx).ID, issuance: credentialGeneration(ctx), manual: manualClient(ctx)}
	if call.readerID != "" {
		call.temporary = a.access.terminalPolicies[ref].temporary
	}
	return a.trackAccessLocked(ctx, key, call)
}

// SetTemporaryTerminalAccess publishes one read or write grant on an operator-confirmed
// registration. An empty issuance withdraws the permission for that identity.
func (a *Application) SetTemporaryTerminalAccess(ctx context.Context, id, generation, operation, clientID, issuance string) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if !config.ValidClientID(clientID) || (operation != "read" && operation != "write") {
		return errors.New("invalid terminal permission or credential ID")
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	ref, lifetime := a.manager.TemporaryRegistration(id, generation)
	if lifetime == nil {
		return session.ErrResourceBindingConflict
	}
	previous := p.terminalPolicies[ref]
	rule := previous.rule
	selected := &rule.Read
	if operation == "write" {
		selected = &rule.Write
	}
	grants := maps.Clone(*selected)
	if issuance == "" {
		if _, found := grants[clientID]; !found {
			return nil
		}
		delete(grants, clientID)
	} else {
		if grants == nil {
			grants = make(map[string]string)
		}
		grants[clientID] = issuance
	}
	*selected = grants
	if err := rule.ValidateGrants(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if lifetime.Err() != nil {
		return session.ErrResourceBindingConflict
	}
	if previous.temporary == nil {
		// A delayed removal callback must leave a subsequent saved policy intact.
		context.AfterFunc(lifetime, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.terminalPolicies[ref].temporary == lifetime {
				p.publishTerminalPolicyLocked(ref, config.TerminalAccessRule{}, nil)
				delete(p.terminalPolicies, ref)
			}
		})
	}
	p.publishTerminalPolicyLocked(ref, rule, lifetime)
	return nil
}

// GuardTerminalReadCall admits an adapter's observation before it registers
// presence or prepares a response. Finish fences the whole call, including
// encoding and any repeated reads made while waiting for a specific event.
func (a *Application) GuardTerminalReadCall(ctx context.Context, identifier string) (context.Context, func() error, error) {
	terminal, ref, key, err := a.observerTarget(ctx, identifier)
	if err != nil {
		return nil, nil, err
	}
	ctx = context.WithValue(ctx, guardedRegistrationKey{}, guardedRegistration{a.manager, ref})
	return a.guardTerminalObservation(ctx, terminal.ID(), ref, key)
}

// ResolveChannelRead captures the exact open registration and its cursor
// generation after verifying both the saved target and terminal read access.
// An adapter must pass the returned reference to the guarded stream operation.
func (a *Application) ResolveChannelRead(ctx context.Context, id, nickname string) (reference, generation string, err error) {
	ref := a.BoundChannelReference(ctx, id, nickname)
	if ref == "" {
		return "", "", ErrClientPermissionDenied
	}
	terminal, _, key, err := a.observerTarget(ctx, ref)
	if err != nil {
		return "", "", err
	}
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if err := a.checkTerminalObservationLocked(ctx, terminal.ID(), ref, key); err != nil {
		return "", "", err
	}
	generation, resource := a.manager.RegistrationIdentity(terminal.ID(), ref)
	if generation == "" || resource == "" {
		return "", "", ErrSessionNotFound
	}
	return ref, generation, nil
}

// ReloadChannelTerminalAccess publishes one saved Channel's terminal
// permissions on its executing Host. Removal fences admission immediately and
// schedules cleanup of affected writers. File protocol grants remain independent.
func (a *Application) ReloadChannelTerminalAccess(ctx context.Context, id string) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if !config.ValidChannelID(id) {
		return errors.New("invalid persistent Channel ID")
	}
	p := &a.access
	p.mu.Lock()
	binding, owned := p.bindings[id]
	p.mu.Unlock()
	if !owned {
		return ErrChannelNotOwned
	}
	p.terminalReload.Lock()
	defer p.terminalReload.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	candidate, err := config.LoadTerminalAccess(a.configPath)
	if err != nil {
		return err
	}
	rule, configured := candidate[id]
	if configured {
		saved, err := a.catalog.ByID(id)
		if err != nil {
			return err
		}
		if !rule.MatchesTarget(saved) || !rule.MatchesTarget(binding.channel) {
			return errors.New("terminal permissions differ from the saved or verified target")
		}
		if err := rule.ValidateGrants(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.bindings[id] != binding {
		return ErrChannelNotOwned
	}
	if len(rule.Read) != 0 || len(rule.Write) != 0 {
		generation, resource := a.manager.RegistrationIdentity(binding.sessionID, binding.reference)
		if generation != binding.generation || resource != id {
			// During final cleanup the owner can still withdraw a subset of
			// existing archive readers. Only a live, verified registration
			// may receive a new or rotated credential.
			if len(rule.Write) != 0 {
				return ErrChannelNotOwned
			}
			current := p.terminalPolicies[binding.reference].rule.Read
			for reader, tag := range rule.Read {
				if current[reader] != tag {
					return ErrChannelNotOwned
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	p.publishTerminalPolicyLocked(binding.reference, rule, nil)
	return nil
}
