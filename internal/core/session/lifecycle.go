package session

import "errors"

// ErrCloseUnconfirmed means ownership left Manager without a tracked close.
var ErrCloseUnconfirmed = errors.New("registration close unconfirmed")

// RegistrationClose is the completion of one exact registration, including its
// resource release and finalizer. Observers may keep it across ID reuse.
type RegistrationClose struct {
	release func() error
	done    chan struct{}
	err     error
}

func newRegistrationClose() *RegistrationClose {
	return &RegistrationClose{done: make(chan struct{})}
}

// Wait returns the original close result. It must not be called by a worker
// whose own exit is needed for cleanup.
func (c *RegistrationClose) Wait() error {
	<-c.done
	return c.err
}

// ObserveRegistrationClose captures the completion while the registration is live.
func (m *Manager) ObserveRegistrationClose(id, ref string) *RegistrationClose {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry := m.sessions[id]
	if entry.metadata.Reference != ref {
		return nil
	}
	return entry.closeResult
}

// RegistrationClosing reports whether Manager owns unfinished cleanup for ref.
func (m *Manager) RegistrationClosing(ref string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.closing[ref] != nil
}

// DeferResourceRelease lets the registration's release callback defer completion
// until independent users exit. A worker may itself have initiated CloseRemoved.
func (m *Manager) DeferResourceRelease(ref string, release func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := m.closing[ref]
	if pending == nil || pending.release != nil || release == nil {
		return errors.New("expected one deferred release for a closing registration")
	}
	pending.release = release
	return nil
}

// BindRegistrationFinalizer installs the Host runtime's cleanup for exact
// registrations. One Manager serves one runtime. The finalizer runs outside
// Manager locks after stream closure and before the lifecycle notification.
func (m *Manager) BindRegistrationFinalizer(finalize func(id, reference string) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closeDone != nil {
		return ErrManagerClosed
	}
	if finalize == nil || m.finalizeRegistration != nil {
		return errors.New("Session Manager requires one registration finalizer")
	}
	m.finalizeRegistration = finalize
	return nil
}

// notifyLifecycle reports a Session transition using only a generated reference
// and fixed reason codes, after registration locks and Channel I/O are finished.
func (m *Manager) notifyLifecycle(event, ref, reason string) {
	if m.observe != nil {
		m.observe(event, ref, reason)
	}
}

// CloseRemoved closes the owned stream and runs its finalizer. It returns
// synchronous errors, including any prior disconnect failure. Independent
// workers may delay release. RegistrationClose.Wait includes that result.
func (m *Manager) CloseRemoved(s Session, ref, reason string, prior ...error) error {
	err := s.Close()
	m.mu.Lock()
	pending := m.closing[ref]
	if pending == nil {
		// A caller may have taken ownership through RemoveWithReference.
		pending = newRegistrationClose()
		m.closing[ref] = pending
	}
	finalize := m.finalizeRegistration
	var release func() error
	if err == nil {
		release = m.resourceCleanup[ref]
		delete(m.resourceCleanup, ref)
	}
	m.mu.Unlock()
	if release != nil {
		err = release()
	}
	if finalize != nil {
		err = errors.Join(err, finalize(s.ID(), ref))
	}
	err = errors.Join(append(prior, err)...)
	m.mu.Lock()
	deferred := pending.release
	pending.release = nil
	m.mu.Unlock()
	if deferred != nil {
		go func() { m.finishClose(ref, reason, errors.Join(err, deferred())) }()
	} else {
		m.finishClose(ref, reason, err)
	}
	return err
}

func (m *Manager) finishClose(ref, reason string, err error) {
	event := "session_closed"
	if err != nil {
		event = "session_close_error"
	}
	// A joining shutdown may publish the Host's final event as soon as done
	// closes. Finish the original registration's notification first.
	m.notifyLifecycle(event, ref, reason)
	m.mu.Lock()
	if pending := m.closing[ref]; pending != nil {
		pending.err = err
		close(pending.done)
		delete(m.closing, ref)
	}
	m.mu.Unlock()
}
