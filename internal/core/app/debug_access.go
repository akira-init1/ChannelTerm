package app

import (
	"context"
	"fmt"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// ErrManagedDebugTargetRequired denies a local debugger to a principal whose
// authority is scoped to a resource. The current backend cannot pin its target.
var ErrManagedDebugTargetRequired = fmt.Errorf("%w: managed GDB requires an unscoped human manager or local operator until target-scoped debugging is available", ErrClientPermissionDenied)

// BeginClientCall assigns an operation ID even for ordinary activity tracking.
// Delegation and an explicit use proof carry the actual caller restrictions.
func managedDebugScoped(ctx context.Context) bool {
	proof, _ := ctx.Value(instanceProofKey{}).(InstanceProof)
	return ClientIdentityFromContext(ctx).ParentInstanceID != "" || proof.UseID != ""
}

// The worker outlives the initiating request. Wake its monitor on credential
// retirement and keep the private relay available for bounded detach.
func (r *debugRun) retainCredential(issuer *credentialUse) error {
	lifetime, retire := context.WithCancelCause(context.Background())
	use, err := issuer.retain(retire)
	if err != nil {
		retire(err)
		return err
	}
	r.credential, r.retirement = use, lifetime.Done()
	return nil
}

// checkDebugWriter verifies the current writer, captured registration and
// exact active lease in a single admission decision.
func (a *Application) checkDebugWriter(ctx context.Context, terminal session.Session, reference, owner string) error {
	if !a.matchesRequestRegistration(ctx, reference) {
		return ErrSessionNotFound
	}
	check := a.leaseMutationCheck(ctx, terminal, reference)
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	if err := check(); err != nil {
		return err
	}
	lease, ok := a.leases.leases[terminal.ID()]
	if !ok || !lease.heldBy(taskLeaseOwner(owner)) || lease.sessionReference != reference || !time.Now().Before(lease.ExpiresAt) {
		return ErrLeaseNotOwned
	}
	return nil
}

// guardDebugCall binds every management call to the credential and instance
// that started the run, including retained results after device disconnection.
func (a *Application) guardDebugCall(ctx context.Context, id, owner string) (context.Context, *debugRun, func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return nil, nil, nil, err
	}
	if managedDebugScoped(ctx) {
		return nil, nil, nil, ErrManagedDebugTargetRequired
	}
	r, err := a.debug.get(id, owner)
	principal, ok := resultOwnerFromContext(ctx)
	if err != nil || !ok || principal != r.principal {
		return nil, nil, nil, ErrClientPermissionDenied
	}
	if !localOperator(ctx) {
		ctx = ExternalControl(ctx)
	}
	ctx, finish, err := a.guardConnection(ctx, r.connection)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := a.checkDebugInstance(ctx, r); err != nil {
		finish()
		return nil, nil, nil, err
	}
	return ctx, r, func() error {
		scopeErr := a.checkDebugInstance(ctx, r)
		if err := finish(); err != nil {
			return err
		}
		return scopeErr
	}, nil
}

func (a *Application) checkDebugInstance(ctx context.Context, r *debugRun) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if localOperator(ctx) {
		return nil
	}
	client := ClientIdentityFromContext(ctx)
	scope, err := a.instanceTargetReference(ctx)
	if err != nil || client.InstanceID != r.clientIdentity.InstanceID || scope != "" && scope != r.reference {
		return ErrClientInstance
	}
	return nil
}
