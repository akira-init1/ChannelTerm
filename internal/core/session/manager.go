package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// ErrDuplicateSession is returned when registering an ID that Manager owns.
var ErrDuplicateSession = errors.New("session ID is already registered")

// ErrManagerClosed is returned when a caller tries to add a Session after
// Manager shutdown has started.
var ErrManagerClosed = errors.New("session manager is closed")

// Manager owns the set of active sessions.
//
// Manager protects registration and lookup with a read-write lock. It does not
// hold that lock while closing sessions, because Close can block on Transport
// resource cleanup.
type Manager struct {
	observe  func(event, reference, reason string)
	mu       sync.RWMutex
	sessions map[string]registeredSession
	// A removed registration can still own I/O until CloseRemoved finishes.
	resourceCleanup      map[string]func() error
	finalizeRegistration func(id, reference string) error
	closing              map[string]*RegistrationClose
	nextReferences       map[string]uint64
	openings             map[string]*endpointOpening
	closeDone            chan struct{} // non-nil once shutdown has taken ownership
	closeErr             error         // published by closing closeDone
	openingDone          sync.WaitGroup
	openingContext       context.Context
	cancelOpenings       context.CancelFunc
}

// SessionMetadata describes fixed, display-oriented information for a Session.
//
// Manager records Metadata when the Session is registered. Reference is a
// short, transport-prefixed identifier assigned by Manager and accepted as an
// alternative to the opaque Session ID. It remains valid only while Manager
// owns the Session and is never reused during the Manager lifetime.
type SessionMetadata struct {
	// ProfileOrigin is optional display metadata from the opener, not a reuse key.
	ProfileOrigin string
	Transport     string
	Endpoint      string
	Label         string
	Reference     string
}

// SessionInfo is a point-in-time view of one Manager-owned Session.
//
// Metadata is fixed at registration. State is read when ListInfo creates the
// snapshot, so it can change immediately afterwards as the Session lifecycle
// proceeds.
type SessionInfo struct {
	// Non-secret transport compatibility key, private to Manager.
	openSettings string
	ID           string
	// Generation is the non-secret identity of this registration across Host restarts.
	Generation string
	Metadata   SessionMetadata
	State      SessionState
}

// ConnectionSettingsKey returns the non-secret transport compatibility key
// captured when this registration opened. Empty means the opener supplied none.
func (s SessionInfo) ConnectionSettingsKey() string { return s.openSettings }

// registeredSession keeps Manager ownership and fixed display metadata in the
// same map entry. Keeping metadata beside, rather than inside, a Transport
// preserves the protocol-neutral Session boundary.
type registeredSession struct {
	openSettings string
	closeResult  *RegistrationClose
	generation   string // random per registration, including after a Manager restart
	independent  bool
	reuseKey     string
	resourceID   string // Host-assigned runtime binding, scoped to this registration
	temporary    context.Context
	endTemporary context.CancelFunc
	session      Session
	metadata     SessionMetadata
}

func (entry registeredSession) info() SessionInfo {
	return SessionInfo{openSettings: entry.openSettings, ID: entry.session.ID(), Generation: entry.generation, Metadata: entry.metadata, State: entry.session.State()}
}

// TemporaryRegistration returns the lifetime of this operator-confirmed,
// unbound registration. Binding or unregistering it synchronously invalidates
// the lifetime. The context carries no authority and retains no Session.
func (m *Manager) TemporaryRegistration(id, generation string) (string, context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.sessions[id]
	if !ok || generation == "" || entry.generation != generation || entry.resourceID != "" || m.closeDone != nil || entry.session.State() != StateOpen {
		return "", nil
	}
	if entry.temporary == nil {
		entry.temporary, entry.endTemporary = context.WithCancel(m.openingContext)
		m.sessions[id] = entry
	}
	return entry.metadata.Reference, entry.temporary
}

// Removal also ends any authorization scoped to the unbound registration.
func (m *Manager) removeEntryLocked(id string, entry registeredSession) {
	delete(m.sessions, id)
	if entry.endTemporary != nil {
		entry.endTemporary()
	}
}

// ErrResourceBindingConflict reports a stale registration or an attempt to
// replace an existing binding. A binding ends when its registration is removed.
var ErrResourceBindingConflict = errors.New("Session resource binding no longer matches")

// BindResource associates an opaque persistent resource ID with one exact
// live registration. Only the Host validates the catalog, target and caller.
// Success transfers cleanup to Manager, which invokes it outside the lock after
// the original Session closes successfully. On failure the caller retains cleanup.
func (m *Manager) BindResource(id, generation, resourceID string, cleanup func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.sessions[id]
	if !ok || generation == "" || resourceID == "" || entry.generation != generation || entry.session.State() != StateOpen || m.closeDone != nil {
		return ErrResourceBindingConflict
	}
	if entry.resourceID != "" {
		return ErrResourceBindingConflict
	}
	if m.hasResourceLocked(resourceID) {
		return ErrResourceBindingConflict
	}
	entry.resourceID = resourceID
	if entry.endTemporary != nil {
		entry.endTemporary()
		entry.temporary, entry.endTemporary = nil, nil
	}
	m.setResourceCleanupLocked(entry.metadata.Reference, cleanup)
	m.sessions[id] = entry
	return nil
}

func (m *Manager) hasResourceLocked(id string) bool {
	for _, entry := range m.sessions {
		if entry.resourceID == id {
			return true
		}
	}
	return false
}

func (m *Manager) setResourceCleanupLocked(reference string, cleanup func() error) {
	if cleanup != nil {
		if m.resourceCleanup == nil {
			m.resourceCleanup = make(map[string]func() error)
		}
		m.resourceCleanup[reference] = cleanup
	}
}

// RegistrationIdentity returns the non-secret generation and optional saved
// resource of one exact open registration. Neither value grants stream access.
func (m *Manager) RegistrationIdentity(id, reference string) (string, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.sessions[id]
	if !ok || reference == "" || entry.metadata.Reference != reference || m.closeDone != nil || entry.session.State() != StateOpen {
		return "", ""
	}
	return entry.generation, entry.resourceID
}

// BoundResourceID returns the saved resource observed on this exact registration.
// A removed or unbound registration has no current association.
func (m *Manager) BoundResourceID(id, reference string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.sessions[id]
	if !ok || reference == "" || entry.metadata.Reference != reference {
		return ""
	}
	return entry.resourceID
}

// ActiveResourceBindings maps saved resource IDs to their exact open registration
// references. A captured reference can never resolve to a replacement Session.
func (m *Manager) ActiveResourceBindings() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	active := make(map[string]string)
	if m.closeDone == nil {
		for _, entry := range m.sessions {
			if entry.resourceID != "" && entry.session.State() == StateOpen {
				active[entry.resourceID] = entry.metadata.Reference
			}
		}
	}
	return active
}

// ResourceReference selects one open, explicitly bound registration. Looking
// up a single Channel need not inspect the state of unrelated Sessions.
func (m *Manager) ResourceReference(resourceID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closeDone == nil && resourceID != "" {
		for _, entry := range m.sessions {
			if entry.resourceID == resourceID && entry.session.State() == StateOpen {
				return entry.metadata.Reference
			}
		}
	}
	return ""
}

// managedLifecycleSession exposes internal lifecycle information implemented
// by Core. Manager uses it to reclaim asynchronous reader failures and to stop
// observing explicitly closed Sessions without expanding the public interface.
type managedLifecycleSession interface {
	managerLifecycleDone() <-chan struct{}
	managerShouldReap() bool
}

// endpointOpening coordinates one in-progress physical connection. Waiters do
// not create a second Transport for the same endpoint; they receive the
// resulting Session or the original opening error after the owner finishes.
type endpointOpening struct {
	done chan struct{}
	info SessionInfo
	err  error
}

// NewManager creates an empty Manager ready to register Sessions.
func NewManager() *Manager {
	return NewObservedManager(nil)
}

// NewObservedManager reports Session registration and closure outside Manager locks.
// The optional observer must be safe for concurrent calls and must not wait
// for Manager shutdown, which joins close notifications.
func NewObservedManager(observe func(event, reference, reason string)) *Manager {
	openingContext, cancelOpenings := context.WithCancel(context.Background())
	manager := &Manager{
		observe:        observe,
		sessions:       make(map[string]registeredSession),
		closing:        make(map[string]*RegistrationClose),
		nextReferences: make(map[string]uint64),
		openings:       make(map[string]*endpointOpening),
		openingContext: openingContext,
		cancelOpenings: cancelOpenings,
	}
	return manager
}

// Register adds s under its ID.
//
// s remains owned by Manager until Remove or Close returns. Register returns
// ErrDuplicateSession when another Session already has the same ID.
//
// Register rejects duplicate IDs so callers cannot silently replace a live
// Session and lose responsibility for its resources.
func (m *Manager) Register(s Session) error {
	return m.RegisterWithMetadata(s, SessionMetadata{})
}

// RegisterWithMetadata adds s and its fixed display metadata under its ID.
//
// Metadata remains owned by Manager until Remove or Close returns. Manager
// assigns its Reference from Metadata.Transport, so callers must not rely on a
// caller-supplied Reference value. Duplicate labels and endpoints are
// permitted, while duplicate Session IDs return ErrDuplicateSession.
func (m *Manager) RegisterWithMetadata(s Session, metadata SessionMetadata) error {
	m.mu.Lock()
	if m.closeDone != nil {
		m.mu.Unlock()
		return ErrManagerClosed
	}
	if err := m.checkSessionIDLocked(s.ID()); err != nil {
		m.mu.Unlock()
		return err
	}
	metadata.Reference = m.nextReferenceLocked(metadata.Transport)
	m.sessions[s.ID()] = registeredSession{closeResult: newRegistrationClose(), generation: rand.Text(), session: s, metadata: metadata, reuseKey: metadata.Endpoint}
	m.mu.Unlock()
	m.publishSessionCreated(s, metadata)
	m.watchLifecycle(s, metadata.Reference)
	return nil
}

// Open reserves an endpoint, creates a candidate outside the lock, and publishes
// its registration. The create context bounds setup and is cancelled on shutdown.
// Concurrent openers with the same reuse key share one result unless independent
// is set. On success publish, if provided,
// binds the Host's companion resources to the allocated reference before readers
// or concurrent openers can observe it. This callback must perform only local
// bookkeeping and must never call Manager methods, wait for I/O, or close resources.
func (m *Manager) Open(ctx context.Context, metadata SessionMetadata, reuseKey string, independent bool, create func(context.Context) (Session, error), publish func(SessionInfo)) (SessionInfo, bool, error) {
	return m.open(ctx, metadata, reuseKey, "", independent, create, publish, nil)
}

// OpenMatching reserves the same exclusive endpoint for every set of
// settings. Reuse requires the original opener to have recorded the same
// non-secret settings key. An incompatible request leaves the stream open.
func (m *Manager) OpenMatching(ctx context.Context, metadata SessionMetadata, reuseKey, settings string, create func(context.Context) (Session, error)) (SessionInfo, bool, error) {
	if settings == "" {
		return SessionInfo{}, false, errors.New("missing connection settings for reuse")
	}
	info, created, err := m.open(ctx, metadata, reuseKey, settings, false, create, nil, nil)
	if err == nil && info.openSettings != settings {
		return SessionInfo{}, false, fmt.Errorf("Session %s already owns the endpoint with different or unknown connection settings", info.Metadata.Reference)
	}
	return info, created, err
}

// ResourceClaim binds a newly created Session before other callers can see it.
// Manager takes ownership of Release only when it creates the registration.
// A reused, rejected or failed candidate leaves the claim with the caller.
type ResourceClaim struct {
	ID string
	// Admit checks a synchronous revocation fence immediately before publication.
	// It must not perform I/O, wait for cleanup or call Manager.
	Admit   func() error
	Release func(SessionInfo) error
}

// OpenBound shares endpoint coordination with Open. A new registration is
// visible only after assignment of its persistent ID and cleanup. An already
// open Session must have the same binding; it cannot be adopted implicitly.
func (m *Manager) OpenBound(ctx context.Context, metadata SessionMetadata, reuseKey string, claim ResourceClaim, create func(context.Context) (Session, error), publish func(SessionInfo)) (SessionInfo, bool, error) {
	if claim.ID == "" || claim.Admit == nil || claim.Release == nil {
		return SessionInfo{}, false, ErrResourceBindingConflict
	}
	info, created, err := m.open(ctx, metadata, reuseKey, "", false, create, publish, &claim)
	if err == nil && !created && m.BoundResourceID(info.ID, info.Metadata.Reference) != claim.ID {
		return SessionInfo{}, false, ErrResourceBindingConflict
	}
	return info, created, err
}

func (m *Manager) open(ctx context.Context, metadata SessionMetadata, reuseKey, settings string, independent bool, create func(context.Context) (Session, error), publish func(SessionInfo), claim *ResourceClaim) (SessionInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return SessionInfo{}, false, err
	}
	if create == nil {
		return SessionInfo{}, false, errors.New("session create function must not be nil")
	}
	if independent {
		m.mu.Lock()
		if m.closeDone != nil {
			m.mu.Unlock()
			return SessionInfo{}, false, ErrManagerClosed
		}
		m.openingDone.Add(1)
		m.mu.Unlock()
		defer m.openingDone.Done()
		info, err := m.createReserved(ctx, metadata, reuseKey, settings, create, true, publish, claim)
		return info, err == nil, err
	}
	key := sessionEndpointKey(metadata.Transport, reuseKey)
	for {
		m.mu.Lock()
		if m.closeDone != nil {
			m.mu.Unlock()
			return SessionInfo{}, false, ErrManagerClosed
		}
		if info, ok := m.activeSessionForEndpointLocked(metadata.Transport, reuseKey); ok {
			m.mu.Unlock()
			return info, false, nil
		}
		if opening, ok := m.openings[key]; ok {
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				return SessionInfo{}, false, ctx.Err()
			case <-opening.done:
				if opening.err != nil {
					return SessionInfo{}, false, opening.err
				}
				return opening.info, false, nil
			}
		}
		opening := &endpointOpening{done: make(chan struct{})}
		m.openings[key] = opening
		m.openingDone.Add(1)
		m.mu.Unlock()

		info, err := m.createReserved(ctx, metadata, reuseKey, settings, create, false, publish, claim)

		m.mu.Lock()
		opening.info = info
		opening.err = err
		delete(m.openings, key)
		close(opening.done)
		m.openingDone.Done()
		m.mu.Unlock()
		if err != nil {
			return SessionInfo{}, false, err
		}
		return info, true, nil
	}
}

// createReserved transfers ownership only after registration. The caller has
// reserved an opening, so shutdown waits until any rejected candidate is closed.
func (m *Manager) createReserved(ctx context.Context, metadata SessionMetadata, reuseKey, settings string, create func(context.Context) (Session, error), independent bool, publish func(SessionInfo), claim *ResourceClaim) (SessionInfo, error) {
	setup, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.openingContext, cancel)
	defer stop()
	defer cancel()
	candidate, err := create(setup)
	if err == nil && candidate == nil {
		err = errors.New("session create function returned nil session")
	}
	var info SessionInfo
	if err == nil {
		m.mu.Lock()
		if m.closeDone != nil {
			err = ErrManagerClosed
		} else if ctx.Err() != nil {
			err = ctx.Err()
		} else if err = m.checkOpenCandidateLocked(candidate.ID(), claim); err == nil {
			metadata.Reference = m.nextReferenceLocked(metadata.Transport)
			entry := registeredSession{openSettings: settings, closeResult: newRegistrationClose(), generation: rand.Text(), session: candidate, metadata: metadata, independent: independent, reuseKey: reuseKey}
			info = entry.info()
			if claim != nil {
				entry.resourceID = claim.ID
				m.setResourceCleanupLocked(metadata.Reference, func() error { return claim.Release(info) })
			}
			m.sessions[candidate.ID()] = entry
			if publish != nil {
				publish(info)
			}
		}
		m.mu.Unlock()
		if err == nil {
			m.publishSessionCreated(candidate, metadata)
			m.watchLifecycle(candidate, metadata.Reference)
		}
	}
	if err != nil && candidate != nil {
		if closeErr := candidate.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}

	return info, err
}

func (m *Manager) checkOpenCandidateLocked(id string, claim *ResourceClaim) error {
	if claim != nil {
		if err := claim.Admit(); err != nil {
			return err
		}
		if m.hasResourceLocked(claim.ID) {
			return ErrResourceBindingConflict
		}
	}
	return m.checkSessionIDLocked(id)
}

// publishSessionCreated records Manager registration after the Session becomes
// visible to lookups. The lifecycle observer runs outside the Manager lock
// and never receives the Session's endpoint or display label.
func (m *Manager) publishSessionCreated(terminal Session, metadata SessionMetadata) {
	m.notifyLifecycle("session_created", metadata.Reference, "")
	terminal.PublishEvent(Event{
		Type:  EventSessionCreated,
		Actor: string(ActorSystem),
		Metadata: map[string]any{
			"transport": metadata.Transport,
			"endpoint":  metadata.Endpoint,
			"reference": metadata.Reference,
			"label":     metadata.Label,
		},
	})
}

// watchLifecycle removes and closes a registered Core after an asynchronous
// terminal transition. The reference check prevents a delayed notification from
// removing a newer Session that happens to reuse the same caller-provided ID.
func (m *Manager) watchLifecycle(terminal Session, ref string) {
	observed, ok := terminal.(managedLifecycleSession)
	if !ok {
		return
	}
	go func() {
		<-observed.managerLifecycleDone()
		if observed.managerShouldReap() {
			if removed, ok := m.TakeRegistrationForClose(terminal.ID(), ref); ok {
				_ = m.CloseRemoved(removed, ref, "channel_read_failed")
			}
		}
	}()
}

// Get returns the Session registered under identifier and whether it exists.
//
// identifier can be the opaque ID supplied when the Session was created or the
// Manager-assigned short Reference. The returned Session remains owned by
// Manager and must not be closed by a lookup caller.
func (m *Manager) Get(identifier string) (Session, bool) {
	terminal, _, ok := m.GetWithReference(identifier)
	return terminal, ok
}

// GetWithReference resolves a target and its registration reference in one lookup.
// Deferred usage cleanup can then identify the original registration after a reconnect.
func (m *Manager) GetWithReference(identifier string) (Session, string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	registered, ok := m.sessionLocked(identifier)
	return registered.session, registered.metadata.Reference, ok
}

// Reference returns the short reference assigned to identifier.
//
// identifier can be either a Session ID or a short Reference. The returned
// reference is process-local and is not a persistent device identity.
func (m *Manager) Reference(identifier string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	registered, ok := m.sessionLocked(identifier)
	if !ok {
		return "", false
	}
	return registered.metadata.Reference, true
}

// ConnectionEndpoint returns the registration-time transport and comparison key.
// The key remains stable if an OS device symlink is removed or retargeted.
func (m *Manager) ConnectionEndpoint(identifier string) (string, string) {
	_, metadata, endpoint := m.LookupRegistration(identifier)
	return metadata.Transport, endpoint
}

// LookupRegistration returns the stream, fixed metadata and endpoint comparison
// key under one lock. A missing registration returns a nil Session. The caller
// may observe the stream without taking ownership or retargeting a later one.
func (m *Manager) LookupRegistration(identifier string) (Session, SessionMetadata, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, _ := m.sessionLocked(identifier)
	return entry.session, entry.metadata, entry.reuseKey
}

// List returns a snapshot of every currently registered Session.
//
// The returned slice is independent from Manager's internal map, but each
// Session remains owned by Manager. Callers must not close a listed Session;
// use Remove when ownership needs to transfer for explicit cleanup.
func (m *Manager) List() []Session {
	m.mu.RLock()
	defer m.mu.RUnlock()

	sessions := make([]Session, 0, len(m.sessions))
	for _, registered := range m.sessions {
		sessions = append(sessions, registered.session)
	}
	return sessions
}

// ListInfo returns a snapshot of every currently registered Session and its
// fixed metadata.
//
// The returned slice and metadata values are independent from Manager's map.
// Session State is read after the registration snapshot is copied so Manager
// never holds its lock while calling into a Session implementation.
func (m *Manager) ListInfo() []SessionInfo {
	m.mu.RLock()
	registered := make([]registeredSession, 0, len(m.sessions))
	for _, entry := range m.sessions {
		registered = append(registered, entry)
	}
	m.mu.RUnlock()

	infos := make([]SessionInfo, 0, len(registered))
	for _, entry := range registered {
		infos = append(infos, entry.info())
	}
	return infos
}

// HasLiveOrClosingSessions reports whether a registration is still in lookup
// or its closer is finishing cleanup and reporting the outcome. Taking a
// registration for close moves it between these states under the same lock.
func (m *Manager) HasLiveOrClosingSessions() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.sessions) != 0 || len(m.closing) != 0
}

// Remove unregisters and returns the Session under identifier without closing it.
//
// identifier can be either the opaque Session ID or its short Reference. The
// caller becomes responsible for closing a successfully removed Session.
func (m *Manager) Remove(identifier string) (Session, bool) {
	s, _, ok := m.RemoveWithReference(identifier)
	return s, ok
}

// RemoveWithReference transfers the Session and its immutable registration reference together.
func (m *Manager) RemoveWithReference(identifier string) (Session, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, registered, ok := m.sessionIDLocked(identifier)
	if ok {
		m.removeEntryLocked(id, registered)
		// The new owner may close the stream outside Manager.
		registered.closeResult.err = ErrCloseUnconfirmed
		close(registered.closeResult.done)
	}
	return registered.session, registered.metadata.Reference, ok
}

// TakeRegistrationForClose fences the exact registration and transfers its
// stream to the closer. The caller must finish through CloseRemoved so a
// concurrent Manager shutdown can join this cleanup and report its result.
func (m *Manager) TakeRegistrationForClose(id, reference string) (Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.sessions[id]
	if m.closeDone != nil || !ok || entry.metadata.Reference != reference {
		return nil, false
	}
	m.closing[reference] = entry.closeResult
	m.removeEntryLocked(id, entry)
	return entry.session, true
}

// Close closes every registered Session and removes it from Manager.
//
// Close prevents new registrations, waits for in-progress connection attempts,
// then closes the final registrations and joins previously claimed closes.
// Resource release runs outside the Manager lock. Concurrent and
// repeated calls wait for the same cleanup and return its result.
func (m *Manager) Close() error {
	m.mu.Lock()
	if done := m.closeDone; done != nil {
		m.mu.Unlock()
		<-done
		return m.closeErr
	}
	m.closeDone = make(chan struct{})
	pending := make([]*RegistrationClose, 0, len(m.closing))
	for _, job := range m.closing {
		pending = append(pending, job)
	}
	m.cancelOpenings()
	m.mu.Unlock()
	m.openingDone.Wait()
	m.mu.Lock()
	sessions := m.sessions
	for _, entry := range sessions {
		m.closing[entry.metadata.Reference] = entry.closeResult
		pending = append(pending, entry.closeResult)
	}
	m.sessions = make(map[string]registeredSession)
	m.mu.Unlock()

	var errs []error
	for _, registered := range sessions {
		_ = m.CloseRemoved(registered.session, registered.metadata.Reference, "host_shutdown")
	}
	for _, job := range pending {
		if err := job.Wait(); err != nil {
			errs = append(errs, err)
		}
	}
	m.closeErr = errors.Join(errs...)
	close(m.closeDone)
	return m.closeErr
}

// A runtime ID must never shadow a registration reference, even one whose
// Session has closed. Workers can still hold that reference while cleaning up.
func (m *Manager) checkSessionIDLocked(id string) error {
	if _, exists := m.sessions[id]; exists {
		return ErrDuplicateSession
	}
	i := strings.LastIndexByte(id, '-')
	if i > 0 && i+1 < len(id) && id[:i] == strings.ToUpper(id[:i]) && id[i+1] >= '1' && id[i+1] <= '9' {
		if _, err := strconv.ParseUint(id[i+1:], 10, 64); err == nil {
			return errors.New("opaque Session ID uses the reserved short-reference format")
		}
	}
	return nil
}

// Allocate by the emitted prefix. Transport names can normalize to the same
// prefix and must share its counter even after an earlier Session closes.
func (m *Manager) nextReferenceLocked(transport string) string {
	prefix := referencePrefix(strings.ToLower(strings.TrimSpace(transport)))
	m.nextReferences[prefix]++
	return prefix + "-" + strconv.FormatUint(m.nextReferences[prefix], 10)
}

// sessionLocked resolves the disjoint ID and reference namespaces under the lock.
func (m *Manager) sessionLocked(identifier string) (registeredSession, bool) {
	_, registered, ok := m.sessionIDLocked(identifier)
	return registered, ok
}

// sessionIDLocked returns the canonical map key for a supported identifier.
func (m *Manager) sessionIDLocked(identifier string) (string, registeredSession, bool) {
	if registered, ok := m.sessions[identifier]; ok {
		return identifier, registered, true
	}
	for id, registered := range m.sessions {
		if registered.metadata.Reference == identifier {
			return id, registered, true
		}
	}
	return "", registeredSession{}, false
}

// activeSessionForEndpointLocked returns one Session that still owns an
// endpoint. It intentionally excludes failed lifecycle states so callers can retry
// after an unplugged device or failed protocol connection.
func (m *Manager) activeSessionForEndpointLocked(transport, endpoint string) (SessionInfo, bool) {
	var selected SessionInfo
	for id, registered := range m.sessions {
		if registered.independent || registered.metadata.Transport != transport || registered.reuseKey != endpoint || !registered.session.State().OwnsEndpoint() {
			continue
		}
		if selected.ID == "" || id < selected.ID {
			selected = registered.info()
		}
	}
	return selected, selected.ID != ""
}

// sessionEndpointKey keeps reservations transport-specific without imposing a
// platform-specific endpoint normalization rule on the protocol-neutral core.
func sessionEndpointKey(transport, endpoint string) string {
	return transport + "\x00" + endpoint
}

// referencePrefix keeps short references unambiguous across the transport
// families ChannelTerm supports. Unknown future transports remain readable
// without requiring a Session-core change.
func referencePrefix(transport string) string {
	switch transport {
	case "serial":
		return "SER"
	case "ssh":
		return "SSH"
	case "telnet":
		return "TELNET"
	case "":
		return "SESSION"
	default:
		return strings.ToUpper(strings.Join(strings.Fields(transport), "-"))
	}
}
