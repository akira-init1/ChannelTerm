package app

import "context"

// An explicit observer outlives the HTTP request which registered it. Keep its
// read guard until the use ends so endpoint policy and credential retirement
// can withdraw this observer independently of other clients and device tasks.
type instanceObservation struct {
	ctx        context.Context
	permission context.Context
	cancel     context.CancelFunc
	finish     func() error
	done       chan struct{}
}

func (a *Application) prepareObservation(ctx context.Context, proof InstanceProof, target string) (string, *instanceObservation, error) {
	bound, err := a.BindClientInstance(WithInstanceProof(ctx, proof), ClientIdentityFromContext(ctx).Entry)
	if err != nil {
		return "", nil, err
	}
	terminal, ref, key, err := a.observerTarget(bound, target)
	if err != nil {
		return "", nil, err
	}
	lifetime, cancel := context.WithCancel(context.WithoutCancel(bound))
	a.access.mu.Lock()
	work, finish, err := a.guardTerminalObservationLocked(lifetime, terminal.ID(), ref, key)
	// Administrators bypass endpoint and terminal grants. Their ordinary
	// presence expiry needs no retained authorization or cancellation hook.
	admin := terminalAdministrator(bound)
	var permission context.Context
	if err == nil && !admin {
		client := ClientIdentityFromContext(bound)
		if client.ID == "" {
			generation, _ := a.manager.RegistrationIdentity(terminal.ID(), ref)
			_, permission = a.manager.TemporaryRegistration(terminal.ID(), generation)
		} else if grant := a.access.terminalPolicies[ref].grant(client.ID, credentialGeneration(bound), terminalObservation); grant != nil {
			permission = grant.lifetime
		}
	}
	a.access.mu.Unlock()
	if err != nil || permission == nil {
		cancel()
		if finish != nil {
			finish()
		}
		// Removal ends temporary read permission under the Manager lock. If
		// reclamation won admission, report the loss of that exact registration.
		if current, ok := a.manager.Reference(terminal.ID()); !ok || current != ref {
			return "", nil, ErrSessionNotFound
		}
		if err != nil {
			return "", nil, err
		}
		if admin {
			return ref, nil, nil
		}
		return "", nil, ErrClientPermissionDenied
	}
	return ref, &instanceObservation{ctx: work, permission: permission, cancel: cancel, finish: finish, done: make(chan struct{})}, nil
}

// Policy publication can race the cleanup callback. Readers must exclude a
// retired use immediately, including when the same principal is granted again.
func (o *instanceObservation) valid() bool {
	if o == nil {
		return true
	}
	issuer := requestCredentialUse(o.ctx)
	return o.ctx.Err() == nil && o.permission.Err() == nil && (issuer == nil || !issuer.accessDenied())
}

func (o *instanceObservation) release() {
	o.cancel()
	o.finish()
}

// Called under the instance lock after publishing this specific use. Shutdown,
// expiry and unuse cancel the same lifetime. Finish the retained credential
// only after the record is removed and the instance lock is released.
func (o *instanceObservation) watch(a *Application, entry *instanceRecord, use InstanceUse) {
	a.instances.observers.Add(1)
	stopGrant := context.AfterFunc(o.permission, o.cancel)
	context.AfterFunc(o.ctx, func() {
		a.instances.mu.Lock()
		if entry.uses[use.ID].observation == o {
			delete(entry.uses, use.ID)
			if entry.keys[use.Label] == use.ID {
				delete(entry.keys, use.Label)
			}
			a.idle.epoch++
		}
		a.instances.mu.Unlock()
		stopGrant()
		o.release()
		close(o.done)
		a.instances.observers.Done()
	})
}

func (e *instanceRecord) stopObservations() {
	for _, use := range e.uses {
		if use.observation != nil {
			use.observation.cancel()
		}
	}
}
