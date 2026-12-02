package session

import "errors"

// A registration can have left lookup while its original closer still owns
// the stream. Publishing the error before closing done lets shutdown join it.
type registrationClose struct {
	done chan struct{}
	err  error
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

// CloseRemoved releases a Session already owned by the caller. A cleanup failure
// is reported separately so the initiating cause is preserved.
func (m *Manager) CloseRemoved(s Session, ref, reason string) error {
	err := s.Close()
	m.mu.Lock()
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
	return err
}
