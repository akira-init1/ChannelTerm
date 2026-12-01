package session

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
	event := "session_closed"
	if err != nil {
		event = "session_close_error"
	} else {
		m.mu.Lock()
		release := m.resourceCleanup[ref]
		delete(m.resourceCleanup, ref)
		m.mu.Unlock()
		if release != nil {
			err = release()
			if err != nil {
				event = "session_close_error"
			}
		}
	}
	m.notifyLifecycle(event, ref, reason)
	return err
}
