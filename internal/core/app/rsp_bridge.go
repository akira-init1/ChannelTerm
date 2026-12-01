package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/debugger"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

const bridgeReadinessWarning = "target RSP readiness is unverified: passive Session inspection cannot distinguish a silent gdbserver from a shell; prepare the target first and explicitly acknowledge this risk"

// bridgeMaxLifetime bounds even a live but abandoned external helper. Neither
// automatic nor explicit renewal can extend an operation past this deadline.
const bridgeMaxLifetime = 24 * time.Hour

var errBridgeSessionIO = errors.New("bridge Session I/O failed")

// BridgeStartRequest leases an already prepared serial Session without sending
// target commands. Owner authenticates management calls; RequestID deduplicates
// exact retries. AcknowledgeUnverifiedTarget confirms out-of-band preparation,
// not protocol detection. No GDB or gdbserver is started or controlled.
type BridgeStartRequest struct {
	SessionID                   string `json:"session_id"`
	Owner                       string `json:"owner"`
	RequestID                   string `json:"request_id"`
	ListenAddress               string `json:"listen_address,omitempty"`
	AllowedPeer                 string `json:"allowed_peer,omitempty"`
	StrictPortPool              bool   `json:"strict_port_pool,omitempty"`
	AcknowledgeUnverifiedTarget bool   `json:"acknowledge_unverified_target"`
}

// BridgeStatus separates transport lifecycle from target and shell state.
// Disconnected retains the lease; restored alone proves a fresh shell probe
// and exact caller-supplied TTY-state readback. Closed/failed close the Session.
// AutoKeepalive reflects recent control evidence. MaxExpiresAt is the absolute
// lifetime bound, independent of manual or automatic management renewal.
type BridgeStatus struct {
	Control       ControlProof `json:"control"` // Fences follow-up calls to the admitted Session operation.
	RecordWarning string       `json:"record_warning,omitempty"`
	BridgeID      string       `json:"bridge_id"`
	SessionID     string       `json:"session_id"`
	State         string       `json:"state"`
	Address       string       `json:"address"`
	ExpiresAt     time.Time    `json:"expires_at"`
	MaxExpiresAt  time.Time    `json:"max_expires_at"`
	AutoKeepalive bool         `json:"auto_keepalive"`
	TargetState   string       `json:"target_state"`
	Warning       string       `json:"warning,omitempty"`
	Error         string       `json:"error,omitempty"`
}

// BridgeStartResult includes secret connection material only in the authorized
// start response. Store Connection privately for the external rsp-client helper.
type BridgeStartResult struct {
	Status     BridgeStatus               `json:"status"`
	Connection *debugger.BridgeConnection `json:"connection,omitempty"`
}

type bridgeCoordinator struct {
	endpoints debugger.EndpointAllocator
	mu        sync.Mutex
	runs      map[string]*bridgeRun
	requests  map[debugStartKey]*bridgeStart
}

// One admission per principal and request ID. Closing ready publishes run
// or err after setup. The coordinator mutex is never held for journal I/O.
type bridgeStart struct {
	request   BridgeStartRequest
	reference string
	ready     chan struct{}
	run       *bridgeRun
	err       error
}

type bridgeRun struct {
	principal      resultOwner
	connection     config.ManualConnection
	interruption   *config.ActiveTaskRecord
	submitted      bool // Relay owns this until workerDone; restoration and cleanup then hold op.
	updated        time.Time
	clientIdentity session.ClientIdentity
	app            *Application
	terminal       session.Session
	reference      string
	request        BridgeStartRequest
	id, owner      string
	op             sync.Mutex // Management mutations; never held by the relay worker.
	mu             sync.Mutex // Status only; no blocking I/O while held.
	status         BridgeStatus
	endpoint       *debugger.Endpoint
	cancel         context.CancelCauseFunc
	credential     *credentialUse
	access         terminalTaskAccess // Immutable across requests, including retries.
	workerCtx      context.Context    // Bridge lifetime shared with bounded management recovery.
	stopAccess     func()
	workerDone     chan struct{}
	finished       chan struct{}
	relayErr       error
	// Report deduplication is bounded to the latest accepted sequence, under op.
	reportSequence uint64
	reportDigest   [32]byte
}

func (c *bridgeCoordinator) get(id, owner string) (*bridgeRun, error) {
	c.mu.Lock()
	r := c.runs[id]
	c.mu.Unlock()
	if r == nil || subtle.ConstantTimeCompare([]byte(r.request.Owner), []byte(owner)) != 1 {
		return nil, errors.New("unknown bridge or invalid owner")
	}
	return r, nil
}

// StartRSPBridge exposes one prepared serial Session through authenticated TLS
// over TCP. It checks open state and pending input under an exclusive lease,
// but does not send an RSP probe or infer readiness from silence/history. Output
// begins at the current cursor, never by replaying terminal history. Setup errors
// release the lease without mutating target bytes. Retention is bounded to 128.
func (a *Application) StartRSPBridge(ctx context.Context, q BridgeStartRequest) (result BridgeStartResult, err error) {
	if err := ctx.Err(); err != nil {
		return BridgeStartResult{}, err
	}
	if len(q.Owner) < 32 || len(q.Owner) > 128 || len(q.RequestID) == 0 || len(q.RequestID) > 128 {
		return BridgeStartResult{}, errors.New("owner must have 32..128 characters and request_id 1..128")
	}
	ctx, terminal, source, err := a.operationTarget(ctx, q.SessionID)
	if err != nil {
		return BridgeStartResult{}, err
	}
	if source.metadata.Transport != serialTransportName || terminal.State() != session.StateOpen {
		return BridgeStartResult{}, errors.New("RSP bridge requires an open serial Session")
	}
	access, err := a.captureTerminalTask(ctx, source.metadata.Reference, externalRSPBridge)
	if err != nil {
		return BridgeStartResult{}, err
	}
	ctx, stopAccess := access.watch(ctx)
	defer func() {
		if denied := access.denied(); denied != nil {
			result, err = BridgeStartResult{}, denied
		}
		stopAccess()
	}()
	ctx, finish, idleErr := a.beginHostWork(ctx, source.metadata.Reference)
	if idleErr != nil {
		return BridgeStartResult{}, idleErr
	}
	defer finish()
	reference := source.metadata.Reference
	q.SessionID = terminal.ID()
	if !q.AcknowledgeUnverifiedTarget {
		return BridgeStartResult{}, errors.New(bridgeReadinessWarning)
	}
	key := debugStartKey{source.owner, q.RequestID}
	c := &a.bridges
	c.mu.Lock()
	if previous := c.requests[key]; previous != nil {
		c.mu.Unlock()
		if previous.reference != reference {
			return BridgeStartResult{}, ErrControlStale
		}
		if previous.request != q {
			return BridgeStartResult{}, errors.New("bridge request_id reused with different parameters")
		}
		select {
		case <-ctx.Done():
			return BridgeStartResult{}, ctx.Err()
		case <-previous.ready:
		}
		if previous.err != nil {
			return BridgeStartResult{}, previous.err
		}
		r := previous.run
		r.op.Lock()
		defer r.op.Unlock()
		if _, _, _, err := a.operationTarget(ctx, reference); err != nil {
			return BridgeStartResult{}, err
		}
		return r.startResult(ctx)
	}
	if len(c.requests) >= 128 {
		c.mu.Unlock()
		return BridgeStartResult{}, errors.New("bridge retention limit reached; restart Host after closing Sessions")
	}
	start := &bridgeStart{request: q, reference: reference, ready: make(chan struct{})}
	if c.requests == nil {
		c.requests = make(map[debugStartKey]*bridgeStart)
	}
	c.requests[key] = start
	c.mu.Unlock()

	r, err := a.openBridge(ctx, q, terminal, source)
	c.mu.Lock()
	start.run, start.err = r, err
	if err != nil {
		delete(c.requests, key)
	}
	close(start.ready)
	c.mu.Unlock()
	if err != nil {
		return BridgeStartResult{}, err
	}
	return r.startResult(ctx)
}

func (a *Application) openBridge(ctx context.Context, q BridgeStartRequest, terminal session.Session, source operationSource) (_ *bridgeRun, err error) {
	reference := source.metadata.Reference
	id, err := newTerminalCommandToken()
	if err != nil {
		return nil, err
	}
	secret, err := newTerminalCommandToken()
	if err != nil {
		return nil, err
	}
	owner := "rsp-bridge-" + secret
	lease, err := a.acquireSessionLease(ctx, terminal, reference, owner, LeaseTypeDebug, nil)
	if err != nil {
		return nil, err
	}
	var record *config.ActiveTaskRecord
	release := true
	defer func() {
		if release {
			_ = a.releaseTaskLease(terminal, reference, owner)
			if recordErr := finishDebugRecord(record, false); recordErr != nil {
				err = errors.Join(err, recordErr)
			}
		}
	}()
	if err = checkDebugPendingInput(terminal); err != nil {
		return nil, err
	}
	ctx, cancelSetup := context.WithCancelCause(ctx)
	defer cancelSetup(nil)
	defer a.bindControlCancellation(terminal.ID(), reference, owner, cancelSetup)()
	record, err = openTaskRecord(ctx, a.interruptions, "RSP-"+id)
	if err != nil {
		return nil, err
	}
	// The filesystem wait may outlive the registration, lease or control.
	// Recheck the exact worker before publishing a listener or a descriptor.
	a.leases.mu.Lock()
	err = a.checkControlLocked(WithControlProof(ctx, lease.Control), terminal, reference, taskLeaseOwner(owner))
	a.leases.mu.Unlock()
	if err != nil {
		return nil, err
	}
	endpoint, err := a.bridges.endpoints.Listen(q.ListenAddress, q.AllowedPeer, q.StrictPortPool)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		endpoint.Close()
		return nil, err
	}
	workerCtx, cancel := context.WithCancelCause(context.Background())
	r := &bridgeRun{access: terminalTaskFrom(ctx), principal: source.owner, connection: source.connection, updated: time.Now(), clientIdentity: ClientIdentityFromContext(ctx), app: a, terminal: terminal, request: q, interruption: record, id: "RSP-" + id, owner: owner, endpoint: endpoint, cancel: cancel, workerDone: make(chan struct{}), finished: make(chan struct{})}
	now := time.Now()
	r.status = BridgeStatus{Control: lease.Control, BridgeID: r.id, SessionID: terminal.ID(), State: "listening", Address: endpoint.Connection().Address, ExpiresAt: now.Add(debugClientTTL), MaxExpiresAt: now.Add(bridgeMaxLifetime), TargetState: "unverified", Warning: bridgeReadinessWarning}
	r.reference = reference
	cursor := sessionOutputCursor(terminal)
	r.op.Lock()
	defer r.op.Unlock()
	a.bridges.mu.Lock()
	if a.hostDraining() {
		a.bridges.mu.Unlock()
		cancel(ErrHostDraining)
		endpoint.Close()
		return nil, ErrHostDraining
	}
	// The relay outlives the HTTP request. Bind it to the same issuance
	// before publishing its listener, retaining only the authority it needs.
	if parent := requestCredentialUse(ctx); parent != nil {
		r.credential, err = parent.retain(cancel)
		if err != nil {
			a.bridges.mu.Unlock()
			cancel(err)
			endpoint.Close()
			return nil, err
		}
		workerCtx = context.WithValue(workerCtx, credentialUseKey{}, r.credential)
	}
	// Register the independent worker before exposing its descriptor. The
	// request context may end as soon as the caller receives the reply.
	r.workerCtx, r.stopAccess = r.access.watch(workerCtx)
	if a.bridges.runs == nil {
		a.bridges.runs = make(map[string]*bridgeRun)
	}
	a.bridges.runs[r.id] = r
	a.bridges.mu.Unlock()
	release = false
	r.publish("listening")
	go r.relay(r.workerCtx, cursor)
	go r.monitor(r.workerCtx)
	return r, nil
}

// checkDebugPendingInput shares takeover checks with the managed MI backend.
// The persistent Core summary remains reliable after activity-buffer overwrite.
func checkDebugPendingInput(terminal session.Session) error {
	if tracker, ok := terminal.(interface{ HasPendingInput() bool }); ok {
		if tracker.HasPendingInput() {
			return ErrTerminalCommandInputPending
		}
		return nil
	}
	activity, err := terminal.ReadRecentActivity(session.DefaultActivityBufferCapacity)
	if err != nil {
		return err
	}
	if activity.Dropped || uint64(activity.Next) > uint64(len(activity.Events)) {
		return errors.New("terminal input history incomplete; debug takeover refused")
	}
	pending, err := terminalHasPendingInteractiveInput(terminal)
	if pending {
		return ErrTerminalCommandInputPending
	}
	return err
}

func (r *bridgeRun) snapshot() BridgeStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *bridgeRun) startResult(ctx context.Context) (BridgeStartResult, error) {
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return BridgeStartResult{}, err
	}
	if err := r.access.denied(); err != nil {
		return BridgeStartResult{}, err
	}
	if r.credential != nil && r.credential.accessDenied() {
		return BridgeStartResult{}, ErrClientPermissionDenied
	}
	s := r.snapshot()
	if bridgeEnded(s.State) {
		return BridgeStartResult{}, errors.New("bridge has ended; query its status for the retained outcome")
	}
	info := r.endpoint.Connection()
	return BridgeStartResult{Status: s, Connection: &info}, nil
}

func (r *bridgeRun) publish(state string) {
	r.terminal.PublishEvent(session.Event{Type: session.EventDebugState, Actor: string(session.ActorSystem), Metadata: map[string]any{"bridge_id": r.id, "state": state}})
}

func (r *bridgeRun) setState(state string, err error) {
	r.mu.Lock()
	r.status.State = state
	r.updated = time.Now()
	if state != "connected" {
		r.status.AutoKeepalive = false
	}
	r.status.Error = ""
	if err != nil {
		r.status.Error = err.Error()
	}
	if state == "restored" {
		r.status.TargetState = "shell_verified"
		r.status.Warning = ""
	}
	r.mu.Unlock()
	r.publish(state)
}

func (r *bridgeRun) relay(ctx context.Context, cursor session.OutputCursor) {
	defer close(r.workerDone)
	// Renewal can hold op while waiting for a blocked relay write. Closing
	// that exact stream on withdrawal allows both relay and manager to exit.
	closed := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		var err error
		if errors.Is(context.Cause(ctx), ErrClientPermissionDenied) {
			err = r.app.isolateRevokedTerminalTask(r.terminal.ID(), r.reference, r.owner, true)
		}
		closed <- err
	})
	conn, err := r.endpoint.Accept(ctx)
	if err == nil {
		// Only the worker transitions listening -> connected -> disconnected.
		// Management joins it before publishing a final state.
		r.setState("connected", nil)
		err = debugger.Relay(ctx, conn, &bridgeSessionStream{run: r, cursor: cursor})
		conn.Close()
		err = errors.Join(err, r.endpoint.ClientError())
	}
	if !stop() {
		err = errors.Join(err, <-closed)
	}
	r.mu.Lock()
	r.relayErr = err
	r.mu.Unlock()
	r.setState("disconnected", err)
}

type bridgeSessionStream struct {
	run    *bridgeRun
	cursor session.OutputCursor
}

func (s *bridgeSessionStream) Read(ctx context.Context) ([]byte, bool, error) {
	chunk, err := s.run.terminal.ReadOutput(ctx, s.cursor, 32*1024)
	if denied := s.run.access.denied(); denied != nil {
		return nil, false, denied
	}
	if u := s.run.credential; u != nil && u.accessDenied() {
		return nil, false, ErrClientPermissionDenied
	}
	s.cursor = chunk.Next
	if err != nil && !errors.Is(err, context.Canceled) {
		err = fmt.Errorf("%w: %w", errBridgeSessionIO, err)
	}
	return chunk.Data, chunk.Dropped, err
}

func (s *bridgeSessionStream) Write(ctx context.Context, data []byte) error {
	r := s.run
	if denied := r.access.denied(); denied != nil {
		return denied
	}
	n, err := r.app.writeToRegistration(ctx, r.terminal, r.reference, r.reference, taskLeaseOwner(r.owner), session.WriteRequest{Actor: session.ActorSystem, Data: data})
	if n > 0 {
		r.submitted = true
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		err = fmt.Errorf("%w: %w", errBridgeSessionIO, err)
	}
	return err
}

func (r *bridgeRun) monitor(workerCtx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-workerCtx.Done():
			if cause := context.Cause(workerCtx); errors.Is(cause, ErrClientPermissionDenied) {
				r.op.Lock()
				r.end("failed", cause)
				r.op.Unlock()
			}
			return
		case <-r.finished:
			return
		case <-ticker.C:
			r.maintain()
		}
	}
}

// maintain serializes with explicit management. The internal lease is checked
// before extending management time; failed renewal can never report a healthy
// bridge or reopen ordinary writes. Listening/disconnected/legacy clients still
// need explicit management renewal. It is also called by deterministic tests.
func (r *bridgeRun) maintain() {
	r.op.Lock()
	defer r.op.Unlock()
	s := r.snapshot()
	if bridgeEnded(s.State) {
		return
	}
	r.mu.Lock()
	cause := r.relayErr
	r.mu.Unlock()
	now := time.Now()
	denied := r.access.denied()
	switch {
	case denied != nil:
		cause = denied
	case errors.Is(cause, debugger.ErrDataLost), errors.Is(cause, errBridgeSessionIO):
	case r.terminal.State() != session.StateOpen:
		cause = errors.New("serial Session disconnected during RSP bridge")
	case !now.Before(s.MaxExpiresAt):
		cause = errors.New("bridge maximum lifetime reached; Session closed without claiming shell restoration")
	case !now.Before(s.ExpiresAt):
		cause = errors.New("bridge management heartbeat expired; Session closed without claiming shell restoration")
	default:
		// LeaseStatus itself expires stale leases fail-closed. Renew before the
		// remaining time drops below twenty seconds, rather than trusting a
		// monitor-local timer that could outlive the underlying lease.
		lease, active, err := r.app.LeaseStatus(r.reference)
		cause = err
		if cause == nil && (!active || lease.Owner != r.owner || lease.sessionReference != r.reference) {
			cause = ErrLeaseNotOwned
		}
		if cause == nil && time.Until(lease.ExpiresAt) <= 20*time.Second {
			_, cause = r.app.renewTaskLease(r.terminal.ID(), r.reference, r.owner)
		}
		now = time.Now()
		if cause == nil && (!now.Before(s.ExpiresAt) || !now.Before(s.MaxExpiresAt)) {
			cause = errors.New("bridge expired while renewing the internal lease")
		}
		if cause == nil {
			r.mu.Lock()
			r.status.AutoKeepalive = r.status.State == "connected" && r.endpoint.ClientAlive()
			if r.status.AutoKeepalive {
				r.status.ExpiresAt = minBridgeExpiry(now.Add(debugClientTTL), s.MaxExpiresAt)
			}
			r.mu.Unlock()
		}
	}
	if cause != nil {
		r.end("failed", cause)
	}
}

func minBridgeExpiry(expiry, maximum time.Time) time.Time {
	if expiry.After(maximum) {
		return maximum
	}
	return expiry
}

func bridgeEnded(state string) bool {
	return state == "closed" || state == "failed" || state == "restored"
}

// end runs under op. Closing the Session precedes joining the relay because a
// Channel write may ignore context cancellation and require Close to unblock.
func (r *bridgeRun) end(state string, cause error) {
	if bridgeEnded(r.snapshot().State) {
		return
	}
	r.cancel(cause)
	if err := r.app.closeTaskRegistration(r.terminal.ID(), r.reference, "bridge_shutdown"); err != nil {
		state = "failed"
		cause = errors.Join(cause, fmt.Errorf("close serial Session: %w", err))
	}
	<-r.workerDone
	if errors.Is(cause, ErrClientPermissionDenied) {
		// The relay may have isolated its own blocked stream while management
		// was queued. Keep its I/O evidence alongside the revocation cause.
		r.mu.Lock()
		if errors.Is(r.relayErr, errBridgeSessionIO) {
			cause = errors.Join(cause, r.relayErr)
		}
		r.mu.Unlock()
	}
	r.endpoint.Close()
	r.finish(state, cause)
}

func (r *bridgeRun) finish(state string, cause error) {
	r.stopAccess()
	if err := finishDebugRecord(r.interruption, r.submitted && state != "restored"); err != nil {
		r.mu.Lock()
		r.status.RecordWarning = err.Error()
		r.mu.Unlock()
	}
	r.setState(state, cause)
	if r.credential != nil {
		r.credential.finish()
	}
	close(r.finished)
}

// ownedBridge requires both the management capability and the principal admitted
// at creation, even when the caller has an otherwise valid Host credential.
func (a *Application) ownedBridge(ctx context.Context, id, owner string, effect ClientEffect) (*bridgeRun, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := CheckClientAccess(ctx, effect); err != nil {
		return nil, err
	}
	r, err := a.bridges.get(id, owner)
	principal, ok := resultOwnerFromContext(ctx)
	if err != nil || !ok || r.principal != principal {
		return nil, ErrClientPermissionDenied
	}
	return r, nil
}

// guardBridgeWriter fences queued requests across endpoint revocation. Each
// mutation checks its writer proof again under the relevant admission lock.
func (a *Application) guardBridgeWriter(ctx context.Context, r *bridgeRun) (context.Context, func() error, error) {
	if !a.matchesRequestRegistration(ctx, r.reference) {
		return nil, nil, ErrSessionNotFound
	}
	if !localOperator(ctx) {
		ctx = ExternalControl(ctx)
	}
	if denied := r.access.denied(); denied != nil {
		return nil, nil, denied
	}
	return a.guardConnection(context.WithValue(ctx, terminalTaskAccessKey{}, r.access), r.connection)
}

// RSPBridgeStatus reads active or retained state for the original credential
// and delegation. Reading never renews a lease or acts on a successor Session.
func (a *Application) RSPBridgeStatus(ctx context.Context, id, owner string) (status BridgeStatus, err error) {
	r, err := a.ownedBridge(ctx, id, owner, ClientRead)
	if err != nil {
		return BridgeStatus{}, err
	}
	ctx, finish, err := a.guardConnection(ctx, r.connection)
	if err != nil {
		return BridgeStatus{}, err
	}
	defer func() {
		if denied := finish(); denied != nil {
			status, err = BridgeStatus{}, denied
		}
	}()
	status = r.snapshot()
	if ClientIdentityFromContext(ctx).InstanceID != "" || ctx.Value(instanceProofKey{}) != nil {
		ref, err := a.instanceTargetReference(ctx)
		if err != nil || (ref != "" && ref != r.reference) {
			return BridgeStatus{}, ErrClientInstance
		}
	}
	if err := ctx.Err(); err != nil {
		return BridgeStatus{}, err
	}
	a.observeAgentRegistration(ctx, r.terminal.ID(), r.reference)
	return status, nil
}

// RenewRSPBridge renews the internal lease before extending the 60-second
// management TTL, capped by the absolute lifetime. An expired or ended operation
// cannot be resurrected, even if the timer has not run yet.
func (a *Application) RenewRSPBridge(ctx context.Context, id, owner string) (BridgeStatus, error) {
	r, err := a.ownedBridge(ctx, id, owner, ClientWrite)
	if err != nil {
		return BridgeStatus{}, err
	}
	ctx, finish, err := a.guardBridgeWriter(ctx, r)
	if err != nil {
		return BridgeStatus{}, err
	}
	defer finish()
	r.op.Lock()
	defer r.op.Unlock()
	s := r.snapshot()
	if bridgeEnded(s.State) || !time.Now().Before(s.ExpiresAt) || !time.Now().Before(s.MaxExpiresAt) {
		return BridgeStatus{}, errors.New("bridge is ended or heartbeat expired")
	}
	// A denied caller must neither extend the lease nor end a legitimate
	// debugger. Only failure of an admitted renewal triggers resource cleanup.
	var admissionErr error
	checkWriter := a.leaseMutationCheck(ctx, r.terminal, r.reference)
	check := func() error {
		admissionErr = checkWriter()
		if admissionErr != nil {
			return admissionErr
		}
		if !time.Now().Before(s.ExpiresAt) || !time.Now().Before(s.MaxExpiresAt) {
			return errors.New("bridge heartbeat expired while waiting for renewal")
		}
		return nil
	}
	if _, err := a.renewSessionLease(r.terminal.ID(), r.reference, taskLeaseOwner(r.owner), check); err != nil {
		if admissionErr != nil {
			if cause := context.Cause(ctx); cause != nil {
				return BridgeStatus{}, cause
			}
			return BridgeStatus{}, admissionErr
		}
		r.end("failed", err)
		return r.snapshot(), err
	}
	if !time.Now().Before(s.ExpiresAt) || !time.Now().Before(s.MaxExpiresAt) {
		err := errors.New("bridge expired while renewing the internal lease")
		r.end("failed", err)
		return r.snapshot(), err
	}
	r.mu.Lock()
	r.status.ExpiresAt = minBridgeExpiry(time.Now().Add(debugClientTTL), s.MaxExpiresAt)
	r.mu.Unlock()
	return r.snapshot(), nil
}

// lockBridgeManagement serializes the effect with shutdown and checks the
// original registration after waiting. Retained results need no live lease.
// A close may finish cleanup of an already disconnected original stream.
func (a *Application) lockBridgeManagement(ctx context.Context, id, owner string, closing bool) (*bridgeRun, func() error, error) {
	r, err := a.ownedBridge(ctx, id, owner, ClientWrite)
	if err != nil {
		return nil, nil, err
	}
	ctx, finish, err := a.guardConnection(ctx, r.connection)
	if err != nil {
		return nil, nil, err
	}
	if !localOperator(ctx) {
		ctx = ExternalControl(ctx)
	}
	checkScope := func() error {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		if !localOperator(ctx) {
			scope, err := a.instanceTargetReference(ctx)
			if err != nil || scope != "" && scope != r.reference {
				return ErrClientInstance
			}
		}
		return nil
	}
	r.op.Lock()
	release := func() error {
		r.op.Unlock()
		// Cleanup may have taken long enough for the request or its delegated
		// instance to expire. Keep the actual outcome, but withhold the reply.
		scopeErr := checkScope()
		if err := finish(); err != nil {
			return err
		}
		return scopeErr
	}
	if err := checkScope(); err != nil {
		r.op.Unlock()
		finish()
		return nil, nil, err
	}
	if !bridgeEnded(r.snapshot().State) {
		if denied := r.access.denied(); denied != nil {
			release()
			return nil, nil, denied
		}
		ctx = context.WithValue(ctx, terminalTaskAccessKey{}, r.access)
		ref, registered := a.manager.Reference(r.terminal.ID())
		switch {
		case !registered || ref != r.reference:
			if !closing || r.terminal.State() == session.StateOpen {
				err = ErrSessionNotFound
			}
		case !a.matchesRequestRegistration(ctx, ref):
			err = ErrSessionNotFound
		default:
			err = a.checkDebugWriter(ctx, r.terminal, ref, r.owner)
		}
	}
	if err != nil {
		release()
		return nil, nil, err
	}
	a.observeAgentRegistration(ctx, r.terminal.ID(), r.reference)
	return r, release, nil
}

// CloseRSPBridge idempotently closes both the bridge and its serial Session.
// It never sends RSP commands or claims shell recovery. Use RestoreRSPBridge
// after externally ending RSP to preserve a verified terminal Session instead.
func (a *Application) CloseRSPBridge(ctx context.Context, id, owner string) (status BridgeStatus, err error) {
	r, release, err := a.lockBridgeManagement(ctx, id, owner, true)
	if err != nil {
		return BridgeStatus{}, err
	}
	defer func() {
		if denied := release(); denied != nil {
			status, err = BridgeStatus{}, denied
		}
	}()
	r.end("closed", nil)
	status = r.snapshot()
	if status.State == "failed" {
		return status, errors.New(status.Error)
	}
	return status, nil
}

// RestoreRSPBridge requires explicit confirmation that the target has returned
// to its shell and the exact stty -g value saved before target preparation.
// It refuses an active client. A fresh split-token probe applies and reads back
// that TTY state; only success releases the lease. Recovery has an independent
// ten-second deadline; uncertainty closes the Session. No RSP detach is injected.
func (a *Application) RestoreRSPBridge(caller context.Context, id, owner, ttyState string, confirmShellReady bool) (status BridgeStatus, err error) {
	r, release, err := a.lockBridgeManagement(caller, id, owner, false)
	if err != nil {
		return BridgeStatus{}, err
	}
	defer func() {
		if denied := release(); denied != nil {
			status, err = BridgeStatus{}, denied
		}
	}()
	if !confirmShellReady || ttyState == "" || len(ttyState) > 512 || validateTerminalCommand(ttyState) != nil {
		return r.snapshot(), errors.New("restore requires confirm_shell_ready and the saved pre-debug stty -g value (1..512 printable bytes)")
	}
	s := r.snapshot()
	if s.State == "restored" {
		return s, nil
	}
	if bridgeEnded(s.State) || !time.Now().Before(s.ExpiresAt) {
		return s, errors.New("bridge is ended or heartbeat expired")
	}
	if s.State != "disconnected" {
		return s, errors.New("disconnect the external GDB client before requesting shell restoration")
	}
	<-r.workerDone
	r.mu.Lock()
	relayErr := r.relayErr
	r.mu.Unlock()
	if errors.Is(relayErr, debugger.ErrDataLost) || errors.Is(relayErr, errBridgeSessionIO) || r.terminal.State() != session.StateOpen {
		err = errors.New("bridge lost serial data or its Session; restoration cannot be confirmed")
		r.end("failed", err)
		return r.snapshot(), err
	}
	r.setState("recovering", nil)
	// TODO: Diagnose the reported serial-board restore timeout after GDB detach.
	// The root cause is unconfirmed; see docs/development/known-issues.md.
	ctx, cancel := context.WithTimeout(r.workerCtx, 10*time.Second)
	defer cancel()
	// Closing the Channel on timeout also bounds a blocked probe write.
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { r.terminal.Close(); close(closed) })
	token, err := newTerminalCommandToken()
	if err == nil {
		p := &terminalCommandProtocol{terminal: r.terminal, cursor: sessionOutputCursor(r.terminal), token: token}
		command := rspBridgeRestoreCommand(ttyState, token)
		var n int
		n, err = a.writeToRegistration(ctx, r.terminal, r.reference, r.reference, taskLeaseOwner(r.owner), session.WriteRequest{Actor: session.ActorSystem, Data: []byte(command)})
		if n > 0 {
			r.submitted = true
		}
		if err == nil {
			_, err = p.waitStart(ctx)
		}
	}
	if !stop() {
		<-closed
		err = context.Cause(ctx)
	}
	if err == nil {
		err = r.access.denied()
	}
	if err == nil && r.terminal.State() != session.StateOpen {
		err = errors.New("serial Session closed during recovery")
	}
	if err == nil {
		err = a.releaseTaskLease(r.terminal, r.reference, r.owner)
	}
	if err != nil {
		err = fmt.Errorf("shell/TTY restoration could not be verified; Session closed: %w", err)
		r.end("failed", err)
		return r.snapshot(), err
	}
	r.cancel(nil)
	r.endpoint.Close()
	r.finish("restored", nil)
	return r.snapshot(), nil
}

// rspBridgeRestoreCommand verifies the saved TTY state before emitting the
// split-token response, so neither input echo nor a failed stty proves recovery.
func rspBridgeRestoreCommand(ttyState, token string) string {
	quoted := quoteTerminalCommand(ttyState)
	splitToken := quoteSplitTerminalCommandToken(token)
	cleanup := bashDeleteTokenHistoryEntry(token)
	return cleanup + "stty " + quoted + " && [ \"$(stty -g)\" = " + quoted + " ] && printf '\\036\\037%s\\037\\036' " + splitToken + "\n"
}

// ConnectRSPBridge connects a byte-stream adapter and its independent control
// heartbeat without starting or controlling GDB. ctx bounds dialing/authentication;
// after return the caller owns both sockets through the stream's Close method.
// Secret descriptors must remain private.
func ConnectRSPBridge(ctx context.Context, info debugger.BridgeConnection) (io.ReadWriteCloser, error) {
	return debugger.DialBridgeKeepAlive(ctx, info)
}
