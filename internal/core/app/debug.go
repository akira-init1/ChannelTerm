package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/debugger"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

const debugTimeout = 30 * time.Second
const debugClientTTL = 60 * time.Second

// DebugStartRequest starts one Linux all-stop inferior on an idle Bash Session.
// Owner is a caller-generated secret capability (at least 32 characters).
// RequestID must be reused unchanged after a lost response; conflicting reuse
// is rejected. The Host selects its debugger executables. ELF is an absolute
// local path. PID zero launches
// ELF; a positive PID attaches only after local terminal-isolation checks.
type DebugStartRequest struct {
	SessionID string   `json:"session_id"`
	Owner     string   `json:"owner"`
	RequestID string   `json:"request_id"`
	ELF       string   `json:"elf"`
	Args      []string `json:"args,omitempty"`
	PID       int      `json:"pid,omitempty"`
}

// DebugRecoveryError identifies the stage that failed while shell recovery was
// unconfirmed. The original registration is isolated; the inferior's outcome is unknown.
type DebugRecoveryError struct {
	Stage string
	Cause error
}

// Error includes the failing stage and its underlying diagnostic.
func (e *DebugRecoveryError) Error() string {
	return fmt.Sprintf("debug recovery failed (%s); shell unconfirmed: %v", e.Stage, e.Cause)
}

// Unwrap preserves the original MI, protocol, transport or deadline error.
func (e *DebugRecoveryError) Unwrap() error { return e.Cause }

// DebugStatus describes a debug operation without disclosing owner capabilities.
// Closed means the shell probe succeeded and its lease was released.
// RecoveryFailure identifies the failure stage when submitted shell input left
// the original registration unsafe to reuse.
type DebugStatus struct {
	RecoveryFailure string       `json:"recovery_failure,omitempty"`
	Control         ControlProof `json:"control"` // Fences follow-up calls to the admitted Session operation.
	RecordWarning   string       `json:"record_warning,omitempty"`
	DebugID         string       `json:"debug_id"`
	SessionID       string       `json:"session_id"`
	State           string       `json:"state"`
	Next            uint64       `json:"next"`
	ExpiresAt       time.Time    `json:"expires_at"`
	Error           string       `json:"error,omitempty"`
}

// DebugCommandRequest selects one supported MI action. RequestID makes retrying
// a mutation safe. Argument is one MI-quoted value, never a raw MI command.
// Multi-inferior and non-stop commands are deliberately absent.
type DebugCommandRequest struct {
	DebugID   string `json:"debug_id"`
	Owner     string `json:"owner"`
	RequestID string `json:"request_id"`
	Action    string `json:"action"`
	Argument  string `json:"argument,omitempty"`
}

// DebugEvent is an ordered MI record or a lifecycle transition.
type DebugEvent struct {
	Sequence uint64          `json:"sequence"`
	Record   debugger.Record `json:"record"`
}

// DebugEvents is a bounded event page. A stale cursor returns an explicit error;
// callers must never treat lost stop events as an unchanged inferior state.
type DebugEvents struct {
	Status DebugStatus  `json:"status"`
	Events []DebugEvent `json:"events"`
	Next   uint64       `json:"next"`
}

// A start retry belongs to one credential issuance (or local operator) and delegation.
type debugStartKey struct {
	principal resultOwner
	requestID string
}

type debugCoordinator struct {
	mu       sync.Mutex
	runs     map[string]*debugRun
	requests map[debugStartKey]*debugRun
}
type debugCommandResult struct {
	request DebugCommandRequest
	record  debugger.Record
	err     error
}
type debugRun struct {
	principal     resultOwner
	gdbPath       string // resolved on the Host before acquiring the device lease
	gdbserverPath string
	interruption  *config.ActiveTaskRecord
	recordWarning string       // guarded by mu
	control       ControlProof // captured at lease acquisition, guarded by mu
	credential    *credentialUse
	retirement    <-chan struct{}
	// controlRecovery permits only this run's relay while stop holds op.
	controlRecovery       bool
	updated               time.Time
	clientIdentity        session.ClientIdentity
	app                   *Application
	terminal              session.Session
	request               DebugStartRequest
	fingerprint           string
	id, owner, token, dir string
	connection            config.ManualConnection // Original endpoint policy also protects retained events.
	reference             string                  // Original registration for control checks and delayed cleanup.
	op                    sync.Mutex              // Serializes setup, MI actions, and recovery; never held by readers.
	mu                    sync.Mutex              // State/events only; never held across I/O.
	state                 string
	err                   error
	expires               time.Time
	events                []DebugEvent
	eventBytes            int
	next                  uint64
	changed               chan struct{}
	commands              map[string]debugCommandResult
	commandBytes          int
	client                *debugger.Client
	listener              net.Listener
	bridgeCancel          context.CancelFunc
	bridgeDone            chan struct{}
	bridgeErr             error
	bridgeFinalACK        bool
	bridgeLastACK         bool
	bridgeStarted         bool
	protocol              *terminalCommandProtocol
	touched               bool // A shell write was attempted; a failed run isolates its stream.
	shellUnconfirmed      bool // A write submitted bytes and shell recovery is still unverified. Guarded by op.
	finished              chan struct{}
	server                *debugProcess
}

func (c *debugCoordinator) get(id, owner string) (*debugRun, error) {
	c.mu.Lock()
	r := c.runs[id]
	c.mu.Unlock()
	if r == nil || subtle.ConstantTimeCompare([]byte(r.request.Owner), []byte(owner)) != 1 {
		return nil, errors.New("unknown debug operation or invalid owner")
	}
	return r, nil
}

// StartDebug takes over a Session, starts gdbserver and GDB/MI, and returns only
// after remote connection is established. Setup is bounded to 30 seconds.
// Cancellation after terminal mutation closes the Session unless recovery can
// be proven; a duplicate request returns the original operation, never launches
// another inferior. At most 128 operations are retained per Application.
func (a *Application) StartDebug(ctx context.Context, request DebugStartRequest) (status DebugStatus, err error) {
	ctx = context.WithValue(ctx, controlKindKey{}, "debug")
	if len(request.Owner) < 32 || len(request.Owner) > 128 || len(request.RequestID) < 1 || len(request.RequestID) > 128 {
		return DebugStatus{}, errors.New("owner must have 32..128 characters and request_id 1..128")
	}
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return DebugStatus{}, err
	}
	// The local backend accepts a caller-selected ELF, arguments and PID.
	// A terminal or RSP grant cannot authorize that Host-wide process scope.
	if CheckClientAccess(ctx, ClientManage) != nil || managedDebugScoped(ctx) {
		return DebugStatus{}, ErrManagedDebugTargetRequired
	}
	ctx, terminal, source, e := a.operationTarget(ctx, request.SessionID)
	if e != nil {
		return DebugStatus{}, e
	}
	issuer := requestCredentialUse(ctx)
	if issuer != nil {
		defer func() {
			if issuer.accessDenied() {
				status, err = DebugStatus{}, ErrClientPermissionDenied
			}
		}()
	}
	ctx, finish, idleErr := a.beginHostWork(ctx, source.metadata.Reference)
	if idleErr != nil {
		return DebugStatus{}, idleErr
	}
	defer finish()
	reference := source.metadata.Reference
	request.SessionID = terminal.ID()
	encoded, _ := json.Marshal(request)
	key := debugStartKey{source.owner, request.RequestID}
	a.debug.mu.Lock()
	if a.hostDraining() {
		a.debug.mu.Unlock()
		return DebugStatus{}, ErrHostDraining
	}
	if r := a.debug.requests[key]; r != nil {
		a.debug.mu.Unlock()
		replayCtx, _, finishReplay, admissionErr := a.guardDebugCall(ctx, r.id, request.Owner)
		if admissionErr != nil {
			return DebugStatus{}, admissionErr
		}
		defer func() {
			if denied := finishReplay(); denied != nil {
				status, err = DebugStatus{}, denied
			}
		}()
		if r.reference != reference {
			return DebugStatus{}, ErrControlStale
		}
		if r.fingerprint != string(encoded) {
			return DebugStatus{}, errors.New("debug request_id reused with different parameters")
		}
		r.op.Lock()
		defer r.op.Unlock()
		if _, _, _, err := a.operationTarget(replayCtx, reference); err != nil {
			return DebugStatus{}, err
		}
		return r.status(), r.err
	}
	if len(a.debug.runs) >= 128 {
		a.debug.mu.Unlock()
		return DebugStatus{}, errors.New("debug operation retention limit reached; restart Host after closing Sessions")
	}
	token, e := newTerminalCommandToken()
	if e != nil {
		a.debug.mu.Unlock()
		return DebugStatus{}, e
	}
	owner, e := newTerminalCommandToken()
	if e != nil {
		a.debug.mu.Unlock()
		return DebugStatus{}, e
	}
	r := &debugRun{updated: time.Now(), clientIdentity: ClientIdentityFromContext(ctx), app: a, terminal: terminal, request: request, fingerprint: string(encoded), id: "DBG-" + token, token: token, owner: "debug-" + owner, state: "starting", expires: time.Now().Add(debugClientTTL), changed: make(chan struct{}), commands: map[string]debugCommandResult{}, finished: make(chan struct{})}
	r.reference = reference
	r.connection = source.connection
	r.principal = source.owner
	r.op.Lock()
	defer r.op.Unlock()
	if a.debug.runs == nil {
		a.debug.runs = map[string]*debugRun{}
		a.debug.requests = map[debugStartKey]*debugRun{}
	}
	a.debug.runs[r.id] = r
	a.debug.requests[key] = r
	a.debug.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, debugTimeout)
	defer cancel()
	if e = r.validateStart(); e != nil {
		r.transition("failed", e)
		close(r.finished)
		return r.status(), e
	}
	lease, e := a.acquireSessionLease(ctx, terminal, reference, r.owner, LeaseTypeDebug, nil)
	if e != nil {
		r.transition("failed", e)
		close(r.finished)
		return r.status(), e
	}
	r.mu.Lock()
	r.control = lease.Control
	r.mu.Unlock()
	e = checkDebugPendingInput(terminal)
	if e == nil && issuer != nil {
		e = r.retainCredential(issuer)
	}
	if e == nil {
		r.interruption, e = openTaskRecord(ctx, a.interruptions, r.id)
	}
	if e == nil {
		e = r.start(ctx)
	}
	if e != nil {
		e = r.fail("setup", e)
		return r.status(), e
	}
	r.transition("stopped", nil)
	go r.monitor()
	return r.status(), nil
}
func (r *debugRun) status() DebugStatus { r.mu.Lock(); defer r.mu.Unlock(); return r.statusLocked() }
func (r *debugRun) statusLocked() DebugStatus {
	s := DebugStatus{Control: r.control, RecordWarning: r.recordWarning, DebugID: r.id, SessionID: r.terminal.ID(), State: r.state, Next: r.next, ExpiresAt: r.expires}
	if r.err != nil {
		s.Error = r.err.Error()
		var recovery *DebugRecoveryError
		if errors.As(r.err, &recovery) {
			s.RecoveryFailure = recovery.Stage
		}
	}
	return s
}
func (r *debugRun) transition(state string, e error) {
	r.mu.Lock()
	r.state = state
	r.err = e
	r.appendLocked(debugger.Record{Kind: "lifecycle", Class: state})
	r.mu.Unlock()
	r.terminal.PublishEvent(session.Event{Type: session.EventDebugState, Actor: string(session.ActorSystem), Metadata: map[string]any{"debug_id": r.id, "state": state}})
}
func (r *debugRun) appendLocked(record debugger.Record) {
	r.updated = time.Now()
	encoded, _ := json.Marshal(record)
	r.events = append(r.events, DebugEvent{Sequence: r.next, Record: record})
	r.next++
	r.eventBytes += len(encoded)
	for len(r.events) > 512 || r.eventBytes > 4*1024*1024 {
		old, _ := json.Marshal(r.events[0].Record)
		r.eventBytes -= len(old)
		r.events[0] = DebugEvent{}
		r.events = r.events[1:]
	}
	close(r.changed)
	r.changed = make(chan struct{})
}
func (r *debugRun) record(record debugger.Record) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if (record.Kind == "*" || record.Kind == "^" && record.Class == "running") && (r.state == "starting" || r.state == "running" || r.state == "stopped") {
		switch record.Class {
		case "running":
			r.state = "running"
		case "stopped":
			r.state = "stopped"
			if reason, _ := record.Results["reason"].(string); strings.HasPrefix(reason, "exited") {
				r.state = "exited"
			}
		}
	}
	r.appendLocked(record)
}
func (r *debugRun) write(ctx context.Context, b []byte) (int, error) {
	r.mu.Lock()
	recovering := r.controlRecovery
	r.mu.Unlock()
	if recovering {
		ctx = context.WithValue(ctx, controlRecoveryKey{}, true)
	}
	return r.app.writeToRegistration(ctx, r.terminal, r.reference, r.reference, taskLeaseOwner(r.owner), session.WriteRequest{Actor: session.ActorSystem, Data: b})
}

func (r *debugRun) monitor() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastRenew := time.Now()
	for {
		select {
		case <-r.retirement:
			r.op.Lock()
			select {
			case <-r.finished:
			default:
				_ = r.stop(nil)
			}
			r.op.Unlock()
			return
		case <-r.finished:
			return
		case <-ticker.C:
			s := r.status()
			if s.State == "exited" || time.Now().After(s.ExpiresAt) {
				r.op.Lock()
				current := r.status()
				ended := current.State == "closed" || current.State == "failed"
				expired := current.State == "exited" || time.Now().After(current.ExpiresAt)
				if !ended && expired {
					_ = r.stop(nil)
				}
				r.op.Unlock()
				if ended || expired {
					return
				}
				continue
			}
			if r.terminal.State() != session.StateOpen {
				r.op.Lock()
				r.fail("session", fmt.Errorf("terminal disconnected during debugging: %w", session.ErrNotOpen))
				r.op.Unlock()
				return
			}
			if time.Since(lastRenew) >= 10*time.Second {
				if _, e := r.app.renewTaskLease(r.terminal.ID(), r.reference, r.owner); e != nil {
					r.op.Lock()
					r.fail("lease", e)
					r.op.Unlock()
					return
				}
				if e := r.heartbeat(); e != nil {
					r.op.Lock()
					r.fail("heartbeat", e)
					r.op.Unlock()
					return
				}
				lastRenew = time.Now()
			}
		case <-r.bridgeDone:
			// GDB can close RSP before its MI reader receives the exit record.
			// Wait for that record, never infer successful exit from socket EOF.
			deadline := time.NewTimer(2 * time.Second)
			for {
				r.mu.Lock()
				state, changed, cause := r.state, r.changed, r.bridgeErr
				r.mu.Unlock()
				if cause != nil || state == "exited" || state == "closed" || state == "failed" || state == "recovering" {
					break
				}
				select {
				case <-changed:
					continue
				case <-deadline.C:
				}
				break
			}
			deadline.Stop()
			r.op.Lock()
			s := r.status()
			if s.State == "exited" {
				_ = r.stop(nil)
			} else if s.State != "closed" && s.State != "failed" {
				r.mu.Lock()
				cause := r.bridgeErr
				r.mu.Unlock()
				if cause == nil {
					cause = errors.New("RSP peer disconnected before inferior exit")
				}
				r.fail("rsp", cause)
			}
			r.op.Unlock()
			return
		case <-r.client.Done():
			r.op.Lock()
			if s := r.status(); s.State != "closed" && s.State != "failed" {
				r.fail("mi", errors.New("GDB exited unexpectedly"))
			}
			r.op.Unlock()
			return
		}
	}
}

// DebugCommand executes an allow-listed action with token correlation and
// retry deduplication. A timeout with uncertain execution fails the operation
// closed. Completed GDB errors remain retryable with a new request ID.
func (a *Application) DebugCommand(ctx context.Context, q DebugCommandRequest) (out debugger.Record, err error) {
	ctx, r, finish, e := a.guardDebugCall(ctx, q.DebugID, q.Owner)
	if e != nil {
		return debugger.Record{}, e
	}
	defer func() {
		if denied := finish(); denied != nil {
			out, err = debugger.Record{}, denied
		}
	}()
	if q.RequestID == "" || len(q.RequestID) > 128 {
		return debugger.Record{}, errors.New("request_id is required (maximum 128 characters)")
	}
	command, e := debugMICommand(q.Action, q.Argument)
	if e != nil {
		return debugger.Record{}, e
	}
	r.op.Lock()
	defer r.op.Unlock()
	if e = a.checkDebugWriter(ctx, r.terminal, r.reference, r.owner); e != nil {
		return debugger.Record{}, e
	}
	a.observeAgentRegistration(ctx, r.terminal.ID(), r.reference)
	old, retry := r.commands[q.RequestID]
	if retry && old.request != q {
		return debugger.Record{}, errors.New("command request_id reused with different parameters")
	}
	if !retry && (len(r.commands) >= 4096 || r.commandBytes >= 16*1024*1024) {
		return debugger.Record{}, errors.New("debug command retention limit reached")
	}
	if e := r.admitCommand(retry); e != nil {
		return debugger.Record{}, e
	}
	if retry {
		return old.record, old.err
	}
	ctx, cancel := context.WithTimeout(ctx, debugTimeout)
	defer cancel()
	var record debugger.Record
	if q.Action == "renew" {
		record = debugger.Record{Kind: "^", Class: "done"}
	} else {
		record, e = r.client.Command(ctx, command)
	}
	r.commands[q.RequestID] = debugCommandResult{request: q, record: record, err: e}
	encoded, _ := json.Marshal(record)
	r.commandBytes += len(encoded) + len(q.Argument) + len(q.RequestID)
	if e != nil && !debugger.IsCommandError(e) {
		e = r.fail("mi", e)
	}
	return record, e
}

// admitCommand checks asynchronous MI state and the heartbeat together.
// Reading a cached result does not renew the run or repeat the command.
func (r *debugRun) admitCommand(retry bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.state == "closed" || r.state == "failed" || r.state == "exited" {
		return fmt.Errorf("debug operation is %s", r.state)
	}
	if !now.Before(r.expires) {
		return errors.New("debug client heartbeat expired; wait for recovery")
	}
	if !retry {
		r.expires = now.Add(debugClientTTL)
	}
	return nil
}

func debugMICommand(action, argument string) (string, error) {
	if len(argument) > 4096 || strings.ContainsAny(argument, "\x00\r\n") {
		return "", errors.New("invalid debug argument")
	}
	plain := map[string]string{"continue": "-exec-continue", "next": "-exec-next", "step": "-exec-step", "finish": "-exec-finish", "interrupt": "-exec-interrupt", "stack": "-stack-list-frames", "arguments": "-stack-list-arguments 1", "variables": "-stack-list-variables --all-values", "threads": "-thread-info", "registers": "-data-list-register-values x", "register_names": "-data-list-register-names", "renew": ""}
	if cmd, ok := plain[action]; ok {
		if argument != "" {
			return "", errors.New("action takes no argument")
		}
		return cmd, nil
	}
	switch action {
	case "break_insert":
		if argument != "" {
			return "-break-insert -- " + debugger.Quote(argument), nil
		}
	case "evaluate":
		if argument != "" {
			return "-data-evaluate-expression " + debugger.Quote(argument), nil
		}
	case "break_delete", "thread", "frame":
		if argument != "" && strings.Trim(argument, "0123456789") == "" {
			prefix := map[string]string{"break_delete": "-break-delete ", "thread": "-thread-select ", "frame": "-stack-select-frame "}
			return prefix[action] + argument, nil
		}
	}
	return "", errors.New("unsupported action or invalid argument; single inferior/all-stop only")
}

// ReadDebugEvents waits up to the caller's deadline for events after cursor.
// Live reads renew the heartbeat. After disconnect, the original instance can
// inspect a retained failure under the original endpoint's access policy.
func (a *Application) ReadDebugEvents(ctx context.Context, id, owner string, cursor uint64) (page DebugEvents, err error) {
	ctx, r, finish, e := a.guardDebugCall(ctx, id, owner)
	if e != nil {
		return DebugEvents{}, e
	}
	a.observeAgentRegistration(ctx, r.terminal.ID(), r.reference)
	defer func() {
		if denied := finish(); denied != nil {
			page, err = DebugEvents{}, denied
		}
	}()
	for {
		if e := a.checkDebugInstance(ctx, r); e != nil {
			return DebugEvents{}, e
		}
		// Capture the wakeup before checking the lease. Shutdown may release the
		// lease just before publishing its final event.
		r.mu.Lock()
		state, changed := r.state, r.changed
		r.mu.Unlock()
		live := state != "closed" && state != "failed"
		if live {
			e := a.checkDebugWriter(ctx, r.terminal, r.reference, r.owner)
			// A disconnected stream can remain registered until its monitor
			// publishes the outcome. Wait for that event without renewing control.
			if errors.Is(e, ErrSessionNotFound) || errors.Is(e, ErrLeaseNotOwned) || r.terminal.State() != session.StateOpen {
				select {
				case <-ctx.Done():
					return DebugEvents{}, ctx.Err()
				case <-changed:
					continue
				}
			}
			if e != nil {
				return DebugEvents{}, e
			}
		}
		r.mu.Lock()
		if live && time.Now().Before(r.expires) && r.state != "closed" && r.state != "failed" {
			r.expires = time.Now().Add(debugClientTTL)
		}
		base := r.next - uint64(len(r.events))
		if cursor < base || cursor > r.next {
			r.mu.Unlock()
			return DebugEvents{}, errors.New("debug event cursor lost or invalid; inspect status and stop/restart debugging")
		}
		if cursor < r.next || r.state == "closed" || r.state == "failed" {
			end := min(r.next, cursor+128)
			events := append([]DebugEvent{}, r.events[cursor-base:end-base]...)
			out := DebugEvents{Status: r.statusLocked(), Events: events, Next: end}
			r.mu.Unlock()
			return out, nil
		}
		changed = r.changed
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return DebugEvents{}, ctx.Err()
		case <-changed:
		}
	}
}

// StopDebug idempotently detaches by default. terminate is permitted only for
// an inferior launched by this operation. Recovery uses its own bounded context
// so a cancelled MCP request cannot release an unverified terminal.
func (a *Application) StopDebug(ctx context.Context, id, owner string, terminate bool) (status DebugStatus, err error) {
	ctx, r, finish, e := a.guardDebugCall(ctx, id, owner)
	if e != nil {
		return DebugStatus{}, e
	}
	defer func() {
		if denied := finish(); denied != nil {
			status, err = DebugStatus{}, denied
		}
	}()
	r.op.Lock()
	defer r.op.Unlock()
	if e := a.checkDebugInstance(ctx, r); e != nil {
		return DebugStatus{}, e
	}
	s := r.status()
	if s.State != "closed" && s.State != "failed" {
		if e := a.checkDebugWriter(ctx, r.terminal, r.reference, r.owner); e != nil {
			return DebugStatus{}, e
		}
	}
	a.observeAgentRegistration(ctx, r.terminal.ID(), r.reference)
	if terminate && r.request.PID > 0 {
		return s, errors.New("termination of an attached process is not supported; detach instead")
	}
	if s.State == "closed" {
		return s, nil
	}
	if s.State == "failed" {
		return s, r.err
	}
	// Interrupting a running inferior can take time. Recheck authority at the
	// termination decision, while the operation still excludes other commands.
	var authorizeTermination func() error
	if terminate {
		authorizeTermination = func() error {
			if err := a.checkDebugInstance(ctx, r); err != nil {
				return err
			}
			return a.checkDebugWriter(ctx, r.terminal, r.reference, r.owner)
		}
	}
	e = r.stop(authorizeTermination)
	return r.status(), e
}

// fail runs under op. Fence the captured registration before publishing the
// terminal result so event readers can rely on it independently of Stop.
func (r *debugRun) fail(stage string, cause error) error {
	if s := r.status(); s.State == "closed" || s.State == "failed" {
		return r.err
	}
	var cleanupErr error
	if r.touched {
		cleanupErr = r.app.closeTaskRegistration(r.terminal.ID(), r.reference, "debug_failure")
	} else {
		cleanupErr = r.app.releaseTaskLease(r.terminal, r.reference, r.owner)
	}
	if cleanupErr != nil {
		cause = errors.Join(cause, fmt.Errorf("debug registration cleanup: %w", cleanupErr))
	}
	if r.shellUnconfirmed {
		cause = &DebugRecoveryError{Stage: stage, Cause: cause}
	}
	r.transition("failed", cause)
	r.cleanup()
	close(r.finished)
	return cause
}
func (r *debugRun) cleanup() {
	if r.server == nil && r.touched && r.dir != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_ = r.openServer(ctx)
		cancel()
	}
	if r.bridgeCancel != nil {
		r.bridgeCancel()
	}
	if r.listener != nil {
		_ = r.listener.Close()
	}
	if r.client != nil {
		r.client.Close()
	}
	if r.bridgeStarted {
		<-r.bridgeDone
		r.bridgeStarted = false
	}
	if r.server != nil {
		r.server.close()
	}
	if r.dir != "" {
		_ = os.RemoveAll(r.dir)
	}
	if err := finishTaskRecord(r.interruption, r.shellUnconfirmed); err != nil {
		r.mu.Lock()
		r.recordWarning = err.Error()
		r.mu.Unlock()
	}
	if r.credential != nil {
		r.credential.finish()
	}
}
