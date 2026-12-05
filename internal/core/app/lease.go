package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

var (
	// ErrInvalidLeaseOwner is returned when a lease request has no owner token.
	ErrInvalidLeaseOwner = errors.New("lease owner is required")
	// ErrInvalidLeaseType is returned when a lease request uses an unsupported type.
	ErrInvalidLeaseType = errors.New("lease type is invalid")
	// ErrSessionBusy is returned when a writer does not own a Session's active lease.
	ErrSessionBusy = errors.New("session is busy")
	// ErrLeaseNotOwned is returned when a caller attempts to release a lease held by another owner.
	ErrLeaseNotOwned = errors.New("session lease is not owned by caller")
	// ErrFileTransferCancelPending is returned when another attachment already
	// owns the confirmation prompt for the active file transfer.
	ErrFileTransferCancelPending = errors.New("file transfer cancellation confirmation is already pending")
	// ErrFileTransferCancelRequest is returned for a stale or unknown request ID.
	ErrFileTransferCancelRequest = errors.New("file transfer cancellation request is invalid")
	// ErrFileTransferIDMismatch is returned when file-transfer status does not
	// identify the transfer owned by the active file-transfer lease.
	ErrFileTransferIDMismatch = errors.New("file transfer ID does not match the active lease")
)

// defaultLeaseTTL bounds abandoned writer ownership while allowing bundled
// clients enough time for transient request latency between heartbeats.
const defaultLeaseTTL = 30 * time.Second

// FileTransferCancelConfirmationTimeout bounds one unanswered Host confirmation.
// Thirty seconds allows an interactive answer without indefinitely pausing a
// healthy, renewing transfer. This deadline is independent of the lease TTL.
const FileTransferCancelConfirmationTimeout = 30 * time.Second

// LeaseType identifies the exclusive operation currently using a Session.
type LeaseType string

const (
	// LeaseTypeTerminal reserves a Session for a terminal-oriented operation.
	LeaseTypeTerminal LeaseType = "terminal"
	// LeaseTypeFileTransfer reserves a Session for a multi-chunk file transfer.
	LeaseTypeFileTransfer LeaseType = "file-transfer"
	// LeaseTypeDebug reserves a Session for an exclusive debugging operation.
	LeaseTypeDebug LeaseType = "debug"
)

// Valid reports whether typ is a supported lease type.
func (typ LeaseType) Valid() bool {
	switch typ {
	case LeaseTypeTerminal, LeaseTypeFileTransfer, LeaseTypeDebug:
		return true
	default:
		return false
	}
}

// The calling use case supplies the owner domain. The token alone cannot turn
// a worker's private lease into a general-purpose client capability.
type leaseOwner struct {
	token string
	task  bool
}

func clientLeaseOwner(token string) leaseOwner { return leaseOwner{token: token} }
func taskLeaseOwner(token string) leaseOwner   { return leaseOwner{token: token, task: true} }

// SessionLease is a point-in-time description of an exclusive Session lease.
// Owner is an opaque caller-selected capability and must not be presented as a
// human identity.
type SessionLease struct {
	operationUse string // explicit operation that acquired the client lease
	taskOwned    bool
	// CheckpointTarget is returned to the acquiring file client for manual resume.
	CheckpointTarget CheckpointTarget
	// Client-executed file leases own their interruption marker. Managed workers
	// record their enclosing task independently of any subordinate Session lease.
	fileRecord *config.ActiveTaskRecord
	credential *credentialUse
	writer     *leaseWriter
	// Set under the lease lock before attempting device I/O under a revocable grant.
	// A retired terminal writer may have left a partial shell input line.
	writeAttempted bool
	// Control fences this lease's external calls without revealing its owner.
	Control        ControlProof
	controlVersion string
	controlKind    string
	// Client is the initiating registration, never the secret Owner capability.
	Client    session.ClientIdentity
	SessionID string
	Owner     string
	Type      LeaseType
	// TransferID identifies one file-transfer lease across its structured events.
	// It is empty for leases whose Type is not LeaseTypeFileTransfer.
	TransferID string
	CreatedAt  time.Time
	// ExpiresAt is the deadline by which the owner must renew the lease.
	ExpiresAt time.Time
	State     string
	// sessionReference binds delayed expiry and recovery to one Manager
	// registration. References are never reused, unlike caller-supplied IDs.
	sessionReference string
}

// One watch belongs to one issued lease, even if its successor uses the
// same credential and continuous grant.
type leaseWriter struct {
	approval     context.Context
	stopApproval func() bool
	grant        *terminalGrant
	stop         func() bool
}

func (lease SessionLease) authorityRevoked() bool {
	return lease.writer != nil && (lease.writer.grant.revoked() || collaborationDenied(lease.writer.approval) != nil) || lease.credential != nil && lease.credential.accessDenied()
}

func (lease SessionLease) heldBy(owner leaseOwner) bool {
	return lease.taskOwned == owner.task && lease.Owner == owner.token
}

// FileTransferCancelRequest describes a Host-owned cancellation confirmation.
// RequestID prevents a delayed answer from affecting a later transfer.
type FileTransferCancelRequest struct {
	Active    bool
	RequestID string
	State     string
}

// FileTransferCancelResolution describes the result of answering a pending
// confirmation. A confirmed cancellation returns only after lease release.
type FileTransferCancelResolution struct {
	State       string
	Transferred int64
	Total       int64
	Percent     float64
}

// FileTransferControlAction tells the lease owner whether its next safe
// protocol boundary may continue or must stop as a user cancellation.
type FileTransferControlAction string

const (
	// FileTransferContinue allows the next file-transfer block to start.
	FileTransferContinue FileTransferControlAction = "continue"
	// FileTransferCancel stops the transfer after its current safe boundary.
	FileTransferCancel FileTransferControlAction = "cancel"
)

type fileTransferControl struct {
	reference string
	requestID string
	// confirmationTimer and confirmationDeadline belong only to requestID.
	// All transitions and timer cleanup are serialized by leaseCoordinator.mu.
	confirmationTimer    *time.Timer
	confirmationDeadline time.Time
	state                string
	changed              chan struct{}
	released             chan struct{}
	transferred          int64
	total                int64
	percent              float64
	resolution           FileTransferCancelResolution
}

// SessionBusyError identifies the active lease preventing a write. It unwraps
// ErrSessionBusy so callers can handle all contention errors consistently.
type SessionBusyError struct {
	SessionID string
	Lease     SessionLease
}

// Error returns a concise, user-facing reason without exposing the owner token.
func (e *SessionBusyError) Error() string {
	return fmt.Sprintf("Session %s is locked by %s", e.SessionID, e.Lease.Type)
}

// Unwrap makes SessionBusyError comparable with ErrSessionBusy.
func (*SessionBusyError) Unwrap() error { return ErrSessionBusy }

// leaseCoordinator owns application-level writer coordination. It deliberately
// uses Session metadata only; raw buffering and write serialization remain
// Session responsibilities. It owns no stream or Session lifecycle.
type leaseCoordinator struct {
	controls      controlStore
	mu            sync.Mutex
	leases        map[string]SessionLease
	timers        map[string]*time.Timer
	gates         map[string]*sharedWriteGate
	fileTransfers map[string]*fileTransferControl
	activeWrites  map[string]int
	recovering    map[string]SessionLease
	ttl           time.Duration
	onLoss        func(SessionLease, bool)
}

func newLeaseCoordinator() *leaseCoordinator {
	return newLeaseCoordinatorWithTTL(defaultLeaseTTL)
}

func newLeaseCoordinatorWithTTL(ttl time.Duration) *leaseCoordinator {
	return &leaseCoordinator{
		leases:        make(map[string]SessionLease),
		timers:        make(map[string]*time.Timer),
		gates:         make(map[string]*sharedWriteGate),
		fileTransfers: make(map[string]*fileTransferControl),
		activeWrites:  make(map[string]int),
		recovering:    make(map[string]SessionLease),
		ttl:           ttl,
	}
}

// prepareUnderGate checks the caller and reserves the Session through its
// caller-held write gate. The draft has no effect until publishUnderGate.
func (c *leaseCoordinator) prepareUnderGate(sessionID, owner string, typ LeaseType, reference string, client session.ClientIdentity, check func() error) (SessionLease, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return SessionLease{}, ErrInvalidLeaseOwner
	}
	if !typ.Valid() {
		return SessionLease{}, fmt.Errorf("%w: %q", ErrInvalidLeaseType, typ)
	}
	c.mu.Lock()
	if check != nil {
		if err := check(); err != nil {
			c.mu.Unlock()
			return SessionLease{}, err
		}
	}
	if _, recovering := c.recovering[sessionID]; recovering {
		c.mu.Unlock()
		return SessionLease{}, fmt.Errorf("%w: Session %s is closing after lease expiry", ErrSessionBusy, sessionID)
	}
	if active, exists := c.leases[sessionID]; exists {
		if time.Now().UTC().Before(active.ExpiresAt) {
			c.mu.Unlock()
			return SessionLease{}, &SessionBusyError{SessionID: sessionID, Lease: active}
		}
		expired, abortSession := c.expireLocked(sessionID)
		c.mu.Unlock()
		c.notifyLoss(expired, abortSession)
		if abortSession {
			return SessionLease{}, ErrSessionBusy
		}
	} else {
		c.mu.Unlock()
	}
	lease := SessionLease{Client: client, SessionID: sessionID, Owner: owner, Type: typ, sessionReference: reference}
	if typ == LeaseTypeFileTransfer {
		lease.TransferID = "FL-" + rand.Text()
	}
	return lease, nil
}

// publishUnderGate rechecks authority after any blocking preparation. Starting
// the TTL here prevents a stalled journal from expiring an unissued lease.
func (c *leaseCoordinator) publishUnderGate(lease SessionLease, check func() error, created func(*SessionLease) error) (SessionLease, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if check != nil {
		if err := check(); err != nil {
			return SessionLease{}, err
		}
	}
	lease.CreatedAt = time.Now().UTC()
	lease.ExpiresAt = lease.CreatedAt.Add(c.ttl)
	lease.State = "active"
	if created != nil {
		if err := created(&lease); err != nil {
			return SessionLease{}, err
		}
	}
	c.leases[lease.SessionID] = lease
	c.scheduleExpiryLocked(lease)
	if lease.Type == LeaseTypeFileTransfer {
		c.fileTransfers[lease.SessionID] = &fileTransferControl{reference: lease.sessionReference, state: "running", changed: make(chan struct{}), released: make(chan struct{})}
	}
	return lease, nil
}

// bindCredentialLocked installs the fence before publication. The callback
// acquires the lease lock in its own goroutine so publication, retirement
// and a subsequent lease with the same owner cannot race for the same slot.
func (c *leaseCoordinator) bindCredentialLocked(issued *SessionLease, issuer *credentialUse) error {
	retire := sync.OnceFunc(func() { go c.revokeClientLease(issued) })
	use, err := issuer.retain(func(error) { retire() })
	issued.credential = use
	return err
}

func (c *leaseCoordinator) revokeClientLease(issued *SessionLease) {
	c.mu.Lock()
	active, ok := c.leases[issued.SessionID]
	if !ok || active.credential != issued.credential || active.writer != issued.writer {
		c.mu.Unlock()
		return
	}
	c.stopExpiryLocked(issued.SessionID)
	lease, abort := c.endLocked(issued.SessionID, "revoked")
	c.mu.Unlock()
	c.notifyLoss(lease, abort)
}

func (lease SessionLease) finishCredential() {
	if lease.writer != nil {
		lease.writer.stop()
		if lease.writer.stopApproval != nil {
			lease.writer.stopApproval()
		}
	}
	if lease.credential != nil {
		lease.credential.finish()
	}
}

func (c *leaseCoordinator) renew(sessionID, reference string, owner leaseOwner, check func() error) (SessionLease, error) {
	owner.token = strings.TrimSpace(owner.token)
	gate, releaseGate := c.borrowGate(sessionID)
	defer releaseGate()
	gate.Lock()
	defer gate.Unlock()
	c.mu.Lock()
	if check != nil {
		if err := check(); err != nil {
			c.mu.Unlock()
			return SessionLease{}, err
		}
	}
	lease, exists := c.leases[sessionID]
	if !exists || lease.sessionReference != reference || !lease.heldBy(owner) {
		c.mu.Unlock()
		return SessionLease{}, ErrLeaseNotOwned
	}
	if !time.Now().UTC().Before(lease.ExpiresAt) {
		expired, abortSession := c.expireLocked(sessionID)
		c.mu.Unlock()
		c.notifyLoss(expired, abortSession)
		return SessionLease{}, ErrLeaseNotOwned
	}
	lease.ExpiresAt = time.Now().UTC().Add(c.ttl)
	c.leases[sessionID] = lease
	c.scheduleExpiryLocked(lease)
	c.mu.Unlock()
	return lease, nil
}

// releaseUnderGate removes the exact lease while its caller excludes successor
// writes through publication of the release or rejection of a failed acquisition.
func (c *leaseCoordinator) releaseUnderGate(sessionID, reference string, owner leaseOwner, check func() error) (SessionLease, bool, *FileTransferCancelResolution, error) {
	c.mu.Lock()
	var expired SessionLease
	var abortSession bool
	defer func() {
		c.mu.Unlock()
		if expired.SessionID != "" {
			c.notifyLoss(expired, abortSession)
		}
	}()
	if check != nil {
		if err := check(); err != nil {
			return SessionLease{}, false, nil, err
		}
	}
	active, exists := c.leases[sessionID]
	if !exists {
		return SessionLease{}, false, nil, nil
	}
	if active.sessionReference != reference || !active.heldBy(owner) {
		return SessionLease{}, false, nil, ErrLeaseNotOwned
	}
	// A delayed timer must not let deferred cleanup turn an expired transfer
	// into a normal release. Keep terminal/debug release policy unchanged.
	if active.Type == LeaseTypeFileTransfer && !time.Now().UTC().Before(active.ExpiresAt) {
		expired, abortSession = c.expireLocked(sessionID)
		return SessionLease{}, false, nil, ErrLeaseNotOwned
	}
	c.stopExpiryLocked(sessionID)
	delete(c.leases, sessionID)
	if r := c.controls.entries[reference]; r != nil && r.lifetime != explicitScope && r.view.State == "active" && r.view.Version == active.controlVersion {
		finishControlLocked(r)
	}
	var cancelled *FileTransferCancelResolution
	// A completed file confirmation can outlive its lease while the operator
	// is answering the prompt. A later terminal lease has no claim on it.
	if control := c.fileTransfers[sessionID]; active.Type == LeaseTypeFileTransfer && control != nil {
		control.stopConfirmationTimer()
		switch control.state {
		case "cancelled":
			control.resolution = FileTransferCancelResolution{
				State:       "cancelled",
				Transferred: control.transferred,
				Total:       control.total,
				Percent:     control.percent,
			}
			result := control.resolution
			cancelled = &result
		case "confirming":
			// The transfer can finish its final verification before reaching
			// another checkpoint. Preserve this request until the attachment
			// consumes its prompt answer, but do not turn success into cancel.
			control.state = "completed"
			control.resolution = FileTransferCancelResolution{State: "completed", Transferred: control.transferred, Total: control.total, Percent: control.percent}
		}
		close(control.released)
		close(control.changed)
		if control.state != "completed" {
			delete(c.fileTransfers, sessionID)
		}
	}
	return active, true, cancelled, nil
}

// scheduleExpiryLocked replaces the Session timer while preserving the owner
// capability in the callback. A stale callback cannot remove a replacement
// lease acquired after the original owner expired or released it.
func (c *leaseCoordinator) scheduleExpiryLocked(lease SessionLease) {
	c.stopExpiryLocked(lease.SessionID)
	delay := time.Until(lease.ExpiresAt)
	if delay < 0 {
		delay = 0
	}
	c.timers[lease.SessionID] = time.AfterFunc(delay, func() {
		c.expire(lease)
	})
}

func (c *leaseCoordinator) expire(scheduled SessionLease) {
	c.mu.Lock()
	lease, exists := c.leases[scheduled.SessionID]
	if !exists || lease.sessionReference != scheduled.sessionReference || lease.Owner != scheduled.Owner || !lease.ExpiresAt.Equal(scheduled.ExpiresAt) || time.Now().UTC().Before(lease.ExpiresAt) {
		c.mu.Unlock()
		return
	}
	expired, abortSession := c.expireLocked(scheduled.SessionID)
	c.mu.Unlock()
	c.notifyLoss(expired, abortSession)
}

// expireLocked removes one known-expired lease and wakes every waiter exactly
// once. The caller must hold c.mu. Timer-driven expiry deliberately does not
// wait for the Session gate: an in-flight Channel write may be permanently
// blocked, in which case Application closes the Session to release it.
func (c *leaseCoordinator) expireLocked(sessionID string) (SessionLease, bool) {
	if c.leases[sessionID].authorityRevoked() {
		return c.endLocked(sessionID, "revoked")
	}
	return c.endLocked(sessionID, "expired")
}

func (c *leaseCoordinator) endLocked(sessionID, state string) (SessionLease, bool) {
	lease := c.leases[sessionID]
	lease.State = state
	delete(c.leases, sessionID)
	delete(c.timers, sessionID)
	abortSession := c.activeWrites[sessionID] > 0 || lease.Type == LeaseTypeDebug || lease.Type == LeaseTypeFileTransfer
	if state == "revoked" {
		abortSession = abortSession || lease.writeAttempted
		if r := c.controls.entries[lease.sessionReference]; r != nil && r.view.Version == lease.controlVersion && r.view.OperationID == lease.Control.OperationID {
			abortSession = abortSession || r.rawWriteAttempted
			finishControlLocked(r)
		}
	}
	if abortSession {
		// A Channel write has no generic context or deadline capability. Mark the
		// Session as recovering until Application closes it, which is the only
		// portable way to release a blocked write without allowing a replacement
		// lease to race the stale operation. File-transfer and debug expiry also
		// require closure without an active write: the peer may still own the
		// terminal or await payload. Mark exclusion before dropping c.mu, so
		// asynchronous closure never creates an ordinary-write admission window.
		c.recovering[sessionID] = lease
	}
	if control := c.fileTransfers[sessionID]; lease.Type == LeaseTypeFileTransfer && control != nil {
		control.stopConfirmationTimer()
		control.state = state
		control.resolution = FileTransferCancelResolution{State: state, Transferred: control.transferred, Total: control.total, Percent: control.percent}
		close(control.released)
		close(control.changed)
		delete(c.fileTransfers, sessionID)
	}
	return lease, abortSession
}

// notifyLoss publishes adapter-visible state only after coordinator locks
// are released because event consumers may immediately call back into leases.
func (c *leaseCoordinator) notifyLoss(lease SessionLease, abortSession bool) {
	if c.onLoss != nil {
		c.onLoss(lease, abortSession)
	}
}

func (c *leaseCoordinator) stopExpiryLocked(sessionID string) {
	if timer := c.timers[sessionID]; timer != nil {
		timer.Stop()
		delete(c.timers, sessionID)
	}
}

// transferLeaseTarget keeps the admitted registration and rechecks its caller
// under the lease lock before changing a confirmation or passing a checkpoint.
type transferLeaseTarget struct {
	sessionID, reference string
	check                func() error
}

func (c *leaseCoordinator) beginFileTransferCancel(target transferLeaseTarget) (FileTransferCancelRequest, error) {
	sessionID := target.sessionID
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := target.check(); err != nil {
		return FileTransferCancelRequest{}, err
	}
	lease, exists := c.leases[sessionID]
	if !exists || lease.Type != LeaseTypeFileTransfer {
		return FileTransferCancelRequest{Active: false, State: "inactive"}, nil
	}
	if !time.Now().Before(lease.ExpiresAt) {
		return FileTransferCancelRequest{}, ErrLeaseNotOwned
	}
	control := c.fileTransfers[sessionID]
	if lease.sessionReference != target.reference || control != nil && control.reference != target.reference {
		return FileTransferCancelRequest{}, ErrLeaseNotOwned
	}
	if control == nil {
		return FileTransferCancelRequest{}, errors.New("active file-transfer lease has no control state")
	}
	control.expireConfirmation()
	if control.state != "running" {
		return FileTransferCancelRequest{}, ErrFileTransferCancelPending
	}
	control.requestID = "file-transfer-cancel-" + rand.Text()
	control.state = "confirming"
	control.confirmationDeadline = time.Now().Add(FileTransferCancelConfirmationTimeout)
	requestID := control.requestID
	control.confirmationTimer = time.AfterFunc(time.Until(control.confirmationDeadline), func() {
		c.expireFileTransferConfirmation(sessionID, control, requestID)
	})
	return FileTransferCancelRequest{Active: true, RequestID: control.requestID, State: control.state}, nil
}

// expireFileTransferConfirmation is fenced by both the transfer's control
// object and the request ID. Stopped callbacks may already be waiting on mu;
// neither an accepted cancellation nor a replacement request may be resumed.
func (c *leaseCoordinator) expireFileTransferConfirmation(sessionID string, control *fileTransferControl, requestID string) {
	c.mu.Lock()
	if c.fileTransfers[sessionID] != control || control.requestID != requestID || control.state != "confirming" || time.Now().Before(control.confirmationDeadline) {
		c.mu.Unlock()
		return
	}
	lease, exists := c.leases[sessionID]
	if exists && !time.Now().Before(lease.ExpiresAt) {
		expired, abortSession := c.expireLocked(sessionID)
		c.mu.Unlock()
		c.notifyLoss(expired, abortSession)
		return
	}
	if exists {
		control.expireConfirmation()
	}
	c.mu.Unlock()
}

// expireConfirmation revokes only an unanswered, overdue request. It does not
// grant a lease or authorize a write: awakened checkpoints revalidate the lease
// deadline before continuing. Callers must hold leaseCoordinator.mu.
func (c *fileTransferControl) expireConfirmation() {
	if c.state != "confirming" || time.Now().Before(c.confirmationDeadline) {
		return
	}
	c.stopConfirmationTimer()
	c.state = "running"
	c.requestID = ""
	close(c.changed)
	c.changed = make(chan struct{})
}

// stopConfirmationTimer releases the pending timer on every decision or terminal
// path. A callback already running still has to validate state and identity.
// Callers must hold leaseCoordinator.mu.
func (c *fileTransferControl) stopConfirmationTimer() {
	if c.confirmationTimer != nil {
		c.confirmationTimer.Stop()
		c.confirmationTimer = nil
	}
}

func (c *leaseCoordinator) resolveFileTransferCancel(ctx context.Context, target transferLeaseTarget, requestID string, cancel bool) (FileTransferCancelResolution, error) {
	sessionID := target.sessionID
	c.mu.Lock()
	if err := target.check(); err != nil {
		c.mu.Unlock()
		return FileTransferCancelResolution{}, err
	}
	control := c.fileTransfers[sessionID]
	if control == nil || control.reference != target.reference {
		c.mu.Unlock()
		return FileTransferCancelResolution{}, ErrFileTransferCancelRequest
	}
	if control.state == "completed" && control.requestID == requestID {
		result := control.resolution
		delete(c.fileTransfers, sessionID)
		c.mu.Unlock()
		return result, nil
	}
	lease, exists := c.leases[sessionID]
	if exists && lease.sessionReference == target.reference && time.Now().Before(lease.ExpiresAt) {
		control.expireConfirmation()
	}
	if control.state != "confirming" || control.requestID != requestID {
		c.mu.Unlock()
		return FileTransferCancelResolution{}, ErrFileTransferCancelRequest
	}
	if !exists || lease.sessionReference != target.reference || !time.Now().Before(lease.ExpiresAt) {
		c.mu.Unlock()
		return FileTransferCancelResolution{}, ErrLeaseNotOwned
	}
	control.stopConfirmationTimer()
	oldChanged := control.changed
	control.changed = make(chan struct{})
	if !cancel {
		control.state = "running"
		control.requestID = ""
		result := FileTransferCancelResolution{State: "resumed", Transferred: control.transferred, Total: control.total, Percent: control.percent}
		close(oldChanged)
		c.mu.Unlock()
		return result, nil
	}
	control.state = "cancelled"
	released := control.released
	close(oldChanged)
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return FileTransferCancelResolution{}, ctx.Err()
	case <-released:
		// Removing a registration also wakes waiters. Only the owner release
		// or lease expiry paths publish a confirmed resolution.
		if control.resolution.State == "" {
			return FileTransferCancelResolution{}, ErrSessionNotFound
		}
		return control.resolution, nil
	}
}

func (c *leaseCoordinator) fileTransferCheckpoint(ctx context.Context, target transferLeaseTarget, owner leaseOwner) (FileTransferControlAction, error) {
	sessionID := target.sessionID
	var transferID string
	for {
		c.mu.Lock()
		lease, exists := c.leases[sessionID]
		if !exists || lease.sessionReference != target.reference || !lease.heldBy(owner) || lease.Type != LeaseTypeFileTransfer || !time.Now().Before(lease.ExpiresAt) {
			c.mu.Unlock()
			return "", ErrLeaseNotOwned
		}
		if transferID != "" && lease.TransferID != transferID {
			c.mu.Unlock()
			return "", ErrLeaseNotOwned
		}
		transferID = lease.TransferID
		if err := target.check(); err != nil {
			c.mu.Unlock()
			return "", err
		}
		control := c.fileTransfers[sessionID]
		if control == nil || control.reference != target.reference {
			c.mu.Unlock()
			return "", ErrLeaseNotOwned
		}
		control.expireConfirmation()
		if control.state == "running" {
			c.mu.Unlock()
			return FileTransferContinue, nil
		}
		if control.state == "cancelled" {
			c.mu.Unlock()
			return FileTransferCancel, nil
		}
		changed := control.changed
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-changed:
		}
	}
}

// Validate ownership and apply progress in one critical section. A reporter
// queued during release or replacement cannot modify the next transfer.
func (c *leaseCoordinator) recordFileTransferProgress(sessionID, ref string, owner leaseOwner, transferID string, metadata map[string]any, check func() error) (session.ClientIdentity, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if check != nil {
		if err := check(); err != nil {
			return session.ClientIdentity{}, false, err
		}
	}
	owner.token = strings.TrimSpace(owner.token)
	lease, exists := c.leases[sessionID]
	control := c.fileTransfers[sessionID]
	if !exists || lease.Type != LeaseTypeFileTransfer || lease.sessionReference != ref || !lease.heldBy(owner) || !time.Now().Before(lease.ExpiresAt) || control == nil {
		return session.ClientIdentity{}, false, ErrLeaseNotOwned
	}
	if transferID == "" || lease.TransferID != transferID {
		return session.ClientIdentity{}, false, ErrFileTransferIDMismatch
	}
	control.transferred = fileTransferMetadataInt64(metadata, "sent", "received", "transferred")
	control.total = fileTransferMetadataInt64(metadata, "total")
	control.percent = fileTransferMetadataFloat64(metadata, "percent")
	return lease.Client, control.state == "cancelled", nil
}

func fileTransferMetadataInt64(metadata map[string]any, keys ...string) int64 {
	for _, key := range keys {
		switch value := metadata[key].(type) {
		case int:
			return int64(value)
		case int64:
			return value
		case float64:
			return int64(value)
		}
	}
	return 0
}

func fileTransferMetadataFloat64(metadata map[string]any, key string) float64 {
	switch value := metadata[key].(type) {
	case float64:
		return value
	case int:
		return float64(value)
	case int64:
		return float64(value)
	}
	return 0
}

func (c *leaseCoordinator) status(sessionID string) (SessionLease, bool) {
	gate, releaseGate := c.borrowGate(sessionID)
	defer releaseGate()
	gate.Lock()
	defer gate.Unlock()
	c.mu.Lock()
	lease, ok := c.leases[sessionID]
	if ok && !time.Now().UTC().Before(lease.ExpiresAt) {
		expired, abortSession := c.expireLocked(sessionID)
		c.mu.Unlock()
		c.notifyLoss(expired, abortSession)
		return SessionLease{}, false
	}
	c.mu.Unlock()
	return lease, ok
}

func (c *leaseCoordinator) write(ctx context.Context, sessionID string, owner leaseOwner, displayID string, operation func() (int, error)) (int, error) {
	requireLease := owner.task || strings.TrimSpace(owner.token) != ""
	gate, releaseGate := c.borrowGate(sessionID)
	defer releaseGate()
	if err := gate.lockForWrite(ctx); err != nil {
		return 0, err
	}
	defer gate.Unlock()
	c.mu.Lock()
	if _, recovering := c.recovering[sessionID]; recovering {
		c.mu.Unlock()
		if requireLease {
			return 0, ErrLeaseNotOwned
		}
		return 0, fmt.Errorf("%w: Session %s is closing after lease expiry", ErrSessionBusy, displayID)
	}
	lease, exists := c.leases[sessionID]
	if exists && !time.Now().UTC().Before(lease.ExpiresAt) {
		expired, abortSession := c.expireLocked(sessionID)
		c.mu.Unlock()
		c.notifyLoss(expired, abortSession)
		if requireLease {
			return 0, ErrLeaseNotOwned
		}
		if abortSession {
			return 0, ErrSessionBusy
		}
		return operation()
	}
	if requireLease {
		if !exists || !lease.heldBy(owner) {
			c.mu.Unlock()
			return 0, ErrLeaseNotOwned
		}
		c.activeWrites[sessionID]++
		c.mu.Unlock()
		written, err := operation()
		c.mu.Lock()
		if c.activeWrites[sessionID] <= 1 {
			delete(c.activeWrites, sessionID)
		} else {
			c.activeWrites[sessionID]--
		}
		c.mu.Unlock()
		return written, err
	}
	c.mu.Unlock()
	if !exists {
		return operation()
	}
	return 0, &SessionBusyError{SessionID: displayID, Lease: lease}
}

// removeRegistration releases only the original registration's exclusion.
// A completed confirmation can outlive its lease while an attachment reads it.
func (c *leaseCoordinator) removeRegistration(sessionID, reference string) error {
	// Publication rechecks the registration while holding mu. Once removal has
	// won, an unissued lease can only roll back its own preparation. Waiting
	// for its journal here would delay closure without retiring any resource.
	c.mu.Lock()
	if r := c.controls.entries[reference]; r != nil {
		if r.timer != nil {
			r.timer.Stop()
		}
		if r.wait != nil {
			r.wait.finish("recovery_failed")
		}
		r.finishCredential()
		delete(c.controls.entries, reference)
	}
	active, live := c.leases[sessionID]
	recovering, expired := c.recovering[sessionID]
	file := c.fileTransfers[sessionID]
	ownsState := live && active.sessionReference == reference ||
		expired && recovering.sessionReference == reference ||
		file != nil && file.reference == reference
	c.mu.Unlock()
	if !ownsState {
		return nil
	}
	gate, releaseGate := c.borrowGate(sessionID)
	defer releaseGate()
	gate.Lock()
	defer gate.Unlock()
	c.mu.Lock()
	lease := c.removeRegistrationLocked(sessionID, reference)
	c.mu.Unlock()
	defer lease.finishCredential()
	return finishTaskRecord(lease.fileRecord, true)
}

func (c *leaseCoordinator) removeRegistrationLocked(sessionID, reference string) SessionLease {
	active, live := c.leases[sessionID]
	recovering, expired := c.recovering[sessionID]
	if live && active.sessionReference != reference || expired && recovering.sessionReference != reference {
		return SessionLease{}
	}
	c.stopExpiryLocked(sessionID)
	delete(c.leases, sessionID)
	delete(c.activeWrites, sessionID)
	delete(c.recovering, sessionID)
	if control := c.fileTransfers[sessionID]; control != nil && control.reference == reference {
		control.stopConfirmationTimer()
		// Completed confirmations retain their result for the old prompt, but
		// release has already closed their wait channels.
		if control.state != "completed" {
			close(control.released)
			close(control.changed)
		}
		delete(c.fileTransfers, sessionID)
	}
	if expired {
		return recovering
	}
	return active
}

// sessionWriteGate serializes complete writes. A queued admission can withdraw
// without acquiring the gate or interrupting the unrelated writer holding it.
type sessionWriteGate chan struct{}

// Lock waits for exclusive access during lifecycle bookkeeping.
func (g sessionWriteGate) Lock() { g <- struct{}{} }

// TryLock attempts admission for operations that report contention immediately.
func (g sessionWriteGate) TryLock() bool {
	select {
	case g <- struct{}{}:
		return true
	default:
		return false
	}
}

// Unlock releases the current holder.
func (g sessionWriteGate) Unlock() { <-g }

func (g sessionWriteGate) lockForWrite(ctx context.Context) error {
	var revoked <-chan struct{}
	if writer := requestTerminalGrant(ctx); writer != nil {
		revoked = writer.lifetime.Done()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-revoked:
		return ErrClientPermissionDenied
	case g <- struct{}{}:
		return nil // callers revalidate under the lease lock
	}
}

// A borrower holds its reference from lookup through its last unlock, including
// time spent waiting. Thus a reused ID cannot acquire a second gate alongside
// an old waiter. Lease and registration authority are checked under the gate.
type sharedWriteGate struct {
	gate      sessionWriteGate
	borrowers int
	drained   chan struct{} // allocated only when shutdown joins this group
}

func (c *leaseCoordinator) borrowGate(sessionID string) (sessionWriteGate, func()) {
	c.mu.Lock()
	entry := c.gates[sessionID]
	if entry == nil {
		entry = &sharedWriteGate{gate: make(sessionWriteGate, 1)}
		c.gates[sessionID] = entry
	}
	entry.borrowers++
	c.mu.Unlock()
	return entry.gate, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		entry.borrowers--
		if entry.borrowers == 0 {
			delete(c.gates, sessionID)
			if entry.drained != nil {
				close(entry.drained)
			}
		}
	}
}

// writeClient is called with the Session write gate held after owner validation.
// It never reacquires that gate or changes lease lifetime.
func (c *leaseCoordinator) writeClient(id string, owner leaseOwner) session.ClientIdentity {
	c.mu.Lock()
	defer c.mu.Unlock()
	lease, ok := c.leases[id]
	if ok && lease.heldBy(owner) {
		return lease.Client
	}
	return session.ClientIdentity{}
}
