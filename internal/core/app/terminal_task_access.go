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

// guardTerminalTask captures all required grants in one publication snapshot.
// A replacement grant cannot revive a previously admitted task. Physical write
// admission also checks the captured lifetimes synchronously under the lease gate.
func (a *Application) guardTerminalTask(ctx context.Context, id, ref, owner string, effects ...terminalEffect) (context.Context, func(*error), error) {
	if len(effects) == 0 {
		return nil, nil, ErrClientPermissionDenied
	}
	if localOperator(ctx) || CheckClientAccess(ctx, ClientManage) == nil {
		return ctx, func(*error) {}, nil
	}
	clientID, issuance := ClientIdentityFromContext(ctx).ID, credentialGeneration(ctx)
	task := make(terminalTaskAccess, 0, len(effects))
	a.access.mu.Lock()
	policy := a.access.terminalPolicies[ref]
	for _, effect := range effects {
		grant := policy.grant(clientID, issuance, effect)
		if grant == nil {
			a.access.mu.Unlock()
			return nil, nil, effect.denied()
		}
		task = append(task, requiredTerminalGrant{effect, grant})
	}
	a.access.mu.Unlock()

	work, cancel := context.WithCancelCause(context.WithValue(ctx, terminalTaskAccessKey{}, task))
	done := make(chan struct{})
	stops := make([]func() bool, 0, len(task))
	for _, required := range task {
		stops = append(stops, context.AfterFunc(required.grant.lifetime, func() {
			cancel(required.effect.denied())
			select {
			case <-done:
			case <-time.After(terminalCommandRecoveryTimeout):
				a.isolateRevokedTerminalTask(id, ref, owner)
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
func (a *Application) isolateRevokedTerminalTask(id, ref, owner string) {
	a.leases.mu.Lock()
	lease := a.leases.leases[id]
	if lease.sessionReference != ref || !lease.heldBy(taskLeaseOwner(owner)) || !lease.writeAttempted {
		a.leases.mu.Unlock()
		return
	}
	terminal, claimed := a.manager.TakeRegistrationForClose(id, ref)
	a.leases.mu.Unlock()
	if claimed {
		_ = a.manager.CloseRemoved(terminal, ref, "permission_revoked")
	}
}
