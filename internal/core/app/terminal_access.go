package app

import (
	"context"
	"errors"
	"maps"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func terminalAdministrator(ctx context.Context) bool {
	client := ClientIdentityFromContext(ctx)
	return localOperator(ctx) || client.Kind == "user" && client.ParentInstanceID == "" && CheckClientAccess(ctx, ClientManage) == nil
}

type terminalReadPolicy struct {
	readers   map[string]string // immutable identity/issuance pairs for this publication
	temporary context.Context   // non-nil for the lifetime of an unbound registration
}

// Registration references are unique within a Host. Recording even an empty
// permission set makes binding a fence for waits admitted on the temporary Session.
func (p *connectionAccess) publishTerminalReadersLocked(ref string, policy terminalReadPolicy) {
	if p.terminalReaders == nil {
		p.terminalReaders = make(map[string]terminalReadPolicy)
	}
	p.terminalReaders[ref] = policy
	for call := range p.calls {
		if call.readRef != ref || policy.temporary != nil && call.readerID == "" {
			// Local stdio observation of an unbound Session has its own admission.
			continue
		}
		if call.issuance == "" || policy.readers[call.readerID] != call.issuance {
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
	policy, published := a.access.terminalReaders[ref]
	client := ClientIdentityFromContext(ctx)
	if client.ID == "" && (!published || policy.temporary != nil) && CheckClientAccess(ctx, ClientRead) == nil {
		return nil // explicitly declared local stdio observer
	}
	tag := credentialGeneration(ctx)
	if tag == "" || policy.readers[client.ID] != tag || policy.temporary != nil && policy.temporary.Err() != nil {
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
		call.temporary = a.access.terminalReaders[ref].temporary
	}
	return a.trackAccessLocked(ctx, key, call)
}

// SetTemporaryReader grants one credential issuance terminal observation on the
// operator-confirmed temporary registration. An empty issuance withdraws the
// named reader immediately, even when its credential has already been retired.
func (a *Application) SetTemporaryReader(ctx context.Context, id, generation, reader, issuance string) error {
	if err := CheckHostManagement(ctx); err != nil {
		return err
	}
	if !config.ValidTerminalReaderID(reader) {
		return errors.New("invalid reader identity")
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	ref, lifetime := a.manager.TemporaryRegistration(id, generation)
	if lifetime == nil {
		return session.ErrResourceBindingConflict
	}
	previous := p.terminalReaders[ref]
	readers := maps.Clone(previous.readers)
	if issuance == "" {
		if _, found := readers[reader]; !found {
			return nil
		}
		delete(readers, reader)
	} else {
		if readers == nil {
			readers = make(map[string]string)
		}
		readers[reader] = issuance
		if err := (config.TerminalAccessRule{Read: readers}).ValidateReaders(); err != nil {
			return err
		}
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
			if p.terminalReaders[ref].temporary == lifetime {
				p.publishTerminalReadersLocked(ref, terminalReadPolicy{})
				delete(p.terminalReaders, ref)
			}
		})
	}
	p.publishTerminalReadersLocked(ref, terminalReadPolicy{readers: readers, temporary: lifetime})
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

// ReloadChannelTerminalAccess publishes one saved Channel's terminal read
// permissions on its executing Host. Removal fences new reads and cancels
// affected waits before returning. File permissions and leases are independent.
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
			return errors.New("terminal read permissions differ from the saved or verified target")
		}
		if err := rule.ValidateReaders(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.bindings[id] != binding {
		return ErrChannelNotOwned
	}
	if len(rule.Read) != 0 {
		generation, resource := a.manager.RegistrationIdentity(binding.sessionID, binding.reference)
		if generation != binding.generation || resource != id {
			// During final cleanup the owner can still withdraw a subset of
			// existing archive readers. Only a live, verified registration
			// may receive a new or rotated credential.
			current := p.terminalReaders[binding.reference].readers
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
	p.publishTerminalReadersLocked(binding.reference, terminalReadPolicy{readers: rule.Read})
	return nil
}
