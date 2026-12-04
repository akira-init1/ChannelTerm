package app

import (
	"context"
	"errors"
	"time"
)

type terminalTaskAccessKey struct{}

type requiredTerminalGrant struct {
	effect terminalEffect
	grant  *terminalGrant
}

type terminalTaskAccess []requiredTerminalGrant

// ResolveChannelCommand captures an exact registration and its continuous
// command permission before MCP starts presence or control accounting.
func (a *Application) ResolveChannelCommand(ctx context.Context, id, nickname string) (context.Context, string, error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return nil, "", err
	}
	ref := a.BoundChannelReference(ctx, id, nickname)
	if ref == "" || !a.matchesRequestRegistration(ctx, ref) {
		return nil, "", ErrClientPermissionDenied
	}
	if terminalAdministrator(ctx) {
		return ctx, ref, nil
	}
	grant := a.businessCommandGrant(ctx, ref)
	if grant == nil {
		return nil, "", ErrTerminalExecGrantRequired
	}
	task := terminalTaskAccess{{managedTerminalCommand, grant}}
	return context.WithValue(ctx, terminalTaskAccessKey{}, task), ref, nil
}

// A saved-Channel command approval permits obtaining control metadata without
// terminal history. Registration-only imports retain their Session selector.
func (a *Application) businessCommandGrant(ctx context.Context, ref string) *terminalGrant {
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	return a.businessCommandGrantLocked(ctx, ref)
}

func (a *Application) businessCommandGrantLocked(ctx context.Context, ref string) *terminalGrant {
	id, tag := ClientIdentityFromContext(ctx).ID, credentialGeneration(ctx)
	active := a.access.business[ref][id]
	policy := a.access.terminalPolicies[ref]
	if !policy.channelCommands[terminalSubject{id, tag}] && (!active.grant.Exec || active.generation != tag) {
		return nil
	}
	return policy.grant(id, tag, managedTerminalCommand)
}

func terminalTaskFrom(ctx context.Context) terminalTaskAccess {
	task, _ := ctx.Value(terminalTaskAccessKey{}).(terminalTaskAccess)
	return task
}

func (task terminalTaskAccess) denied() error {
	for _, required := range task {
		if required.grant.revoked() {
			return required.effect.denied()
		}
	}
	return nil
}

// captureTerminalTask binds an operation to one snapshot of its required
// grants. A later publication can cancel this task but cannot revive it.
func (a *Application) captureTerminalTask(ctx context.Context, ref string, effects ...terminalEffect) (terminalTaskAccess, error) {
	if len(effects) == 0 {
		return nil, ErrClientPermissionDenied
	}
	if localOperator(ctx) || CheckClientAccess(ctx, ClientManage) == nil {
		return nil, nil
	}
	clientID, issuance := ClientIdentityFromContext(ctx).ID, credentialGeneration(ctx)
	task := make(terminalTaskAccess, 0, len(effects))
	a.access.mu.Lock()
	policy := a.access.terminalPolicies[ref]
	for _, effect := range effects {
		grant := policy.grant(clientID, issuance, effect)
		if grant == nil {
			a.access.mu.Unlock()
			return nil, effect.denied()
		}
		task = append(task, requiredTerminalGrant{effect, grant})
	}
	a.access.mu.Unlock()
	return task, nil
}

// watch binds cancellation to this use of the captured grants. A detached
// worker installs its own watch before returning to the starting request.
func (task terminalTaskAccess) watch(ctx context.Context) (context.Context, func()) {
	work, cancel := context.WithCancelCause(context.WithValue(ctx, terminalTaskAccessKey{}, task))
	stops := make([]func() bool, 0, len(task))
	for _, required := range task {
		stops = append(stops, context.AfterFunc(required.grant.lifetime, func() {
			cancel(required.effect.denied())
		}))
	}
	return work, func() {
		for _, stop := range stops {
			stop()
		}
		cancel(nil)
	}
}

// guardTerminalTask fences a synchronous operation through its last device write.
func (a *Application) guardTerminalTask(ctx context.Context, id, ref, owner string, effects ...terminalEffect) (context.Context, func(*error), error) {
	task, err := a.captureTerminalTask(ctx, ref, effects...)
	if err != nil {
		return nil, nil, err
	}
	if err := terminalTaskFrom(ctx).denied(); err != nil {
		return nil, nil, err
	}
	if len(task) == 0 {
		return ctx, func(*error) {}, nil
	}
	work, cancel := context.WithCancelCause(context.WithValue(ctx, terminalTaskAccessKey{}, task))
	done := make(chan struct{})
	stops := make([]func() bool, 0, len(task))
	for _, required := range task {
		stops = append(stops, context.AfterFunc(required.grant.lifetime, func() {
			cancel(required.effect.denied())
			select {
			case <-done:
			case <-time.After(terminalCommandRecoveryTimeout):
				a.isolateRevokedTerminalTask(id, ref, owner, false)
			}
		}))
	}
	return work, func(operationErr *error) {
		close(done)
		for _, stop := range stops {
			stop()
		}
		// Isolation can retire every grant on the registration. Preserve the
		// withdrawal that triggered cancellation together with the I/O error.
		denied := context.Cause(work)
		if !errors.Is(denied, ErrClientPermissionDenied) {
			denied = task.denied()
		}
		cancel(nil)
		if *operationErr != nil && denied != nil && !errors.Is(*operationErr, denied) {
			*operationErr = errors.Join(*operationErr, denied)
		}
	}, nil
}

// A blocked Channel write may outlive context cancellation. Claim only the
// original task's stream, under the same lock as lease replacement, then close
// outside that lock. A successor on the same registration owns a different lease.
func (a *Application) isolateRevokedTerminalTask(id, ref, owner string, onlyBlockedWrite bool) error {
	a.leases.mu.Lock()
	lease := a.leases.leases[id]
	if lease.sessionReference != ref || !lease.heldBy(taskLeaseOwner(owner)) || !lease.writeAttempted || onlyBlockedWrite && a.leases.activeWrites[id] == 0 {
		a.leases.mu.Unlock()
		return nil
	}
	terminal, claimed := a.manager.TakeRegistrationForClose(id, ref)
	a.leases.mu.Unlock()
	if claimed {
		return a.manager.CloseRemoved(terminal, ref, "permission_revoked")
	}
	return nil
}
