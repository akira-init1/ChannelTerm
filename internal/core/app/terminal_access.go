package app

import (
	"context"
	"errors"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func terminalAdministrator(ctx context.Context) bool {
	client := ClientIdentityFromContext(ctx)
	return localOperator(ctx) || client.Kind == "user" && client.ParentInstanceID == "" && CheckClientAccess(ctx, ClientManage) == nil
}

// Registration references are unique within a Host. Recording even an empty
// permission set makes binding a fence for waits admitted on the temporary Session.
func (p *connectionAccess) publishTerminalReadersLocked(ref string, readers map[string]string) {
	if p.terminalReaders == nil {
		p.terminalReaders = make(map[string]map[string]string)
	}
	p.terminalReaders[ref] = readers
	for call := range p.calls {
		if call.readRef == ref && (call.issuance == "" || readers[call.readerID] != call.issuance) {
			call.revoked = ErrClientPermissionDenied
			call.cancel(call.revoked)
		}
	}
}

func (a *Application) checkTerminalObservationLocked(ctx context.Context, id, ref string, key config.ManualConnection) error {
	if current, ok := a.manager.Reference(id); !ok || current != ref {
		return ErrSessionNotFound
	}
	return a.checkTerminalReadPolicyLocked(ctx, ref, key, false)
}

// An archive from a bound registration still requires its original grant after
// closure. A successor with a different reference cannot authorize those bytes.
func (a *Application) checkTerminalReadPolicyLocked(ctx context.Context, ref string, key config.ManualConnection, wasBound bool) error {
	if !manualClient(ctx) && a.access.blocked[key] {
		return ErrManualOnly
	}
	readers, bound := a.access.terminalReaders[ref]
	if (bound || wasBound) && !terminalAdministrator(ctx) {
		tag := credentialGeneration(ctx)
		if tag == "" || readers[ClientIdentityFromContext(ctx).ID] != tag {
			return ErrClientPermissionDenied
		}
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
	return a.trackAccessLocked(ctx, key, call)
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
			current := p.terminalReaders[binding.reference]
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
	p.publishTerminalReadersLocked(binding.reference, rule.Read)
	return nil
}
