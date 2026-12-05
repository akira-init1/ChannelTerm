package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/connectionpolicy"
	"github.com/akira-init1/ChannelTerm/internal/core/device"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	serialtransport "github.com/akira-init1/ChannelTerm/internal/core/transport/serial"
)

const (
	// MaxSessionWriteBytes is the largest payload accepted by one application
	// write operation, including writes authorized by a Session lease.
	MaxSessionWriteBytes = 1 * 1024 * 1024
)

var (
	// ErrNilApplicationManager is returned when Application cannot provide
	// Session use cases because no Session Manager was supplied.
	ErrNilApplicationManager = errors.New("application session manager must not be nil")
	// ErrNilDeviceRegistry is returned when a device use case is requested
	// without the optional discovery dependency configured.
	ErrNilDeviceRegistry = errors.New("application device registry must not be nil")
	// ErrSessionNotFound is returned when a Session use case receives no active
	// Session ID or short reference owned by the Application's Manager.
	ErrSessionNotFound = errors.New("application session not found")
	// ErrWritePayloadTooLarge is returned before a Session write when its payload
	// exceeds MaxSessionWriteBytes.
	ErrWritePayloadTooLarge = errors.New("session write payload exceeds maximum size")
)

// Dependencies supplies the Core capabilities assembled into an Application.
//
// Manager is required because Application always provides Session and Serial
// use cases. Devices is optional for callers that only open local sessions;
// device-list and connection-decision use cases return ErrNilDeviceRegistry
// until a Registry is supplied. Policy defaults to connectionpolicy.Default.
// Serial and ListSerialPorts are test seams; nil values select production
// configuration, Serial Transport construction, and port enumeration.
type Dependencies struct {
	// Catalog selects the local Host's persistent terminal resource definitions.
	Catalog config.ChannelCatalog
	// LoginClients authenticates SSH login delegations in the serving HTTP domain.
	LoginClients config.ClientStore
	// ExecutorID is set only while composition holds the designated Host reservation.
	ExecutorID string
	// ConfigPath and ManualOnly supply the durable operator policy loaded before serving requests.
	ConfigPath string
	ManualOnly []config.ManualConnection
	// Idle is immutable Host policy; zero durations retain existing lifetimes.
	Idle IdlePolicy
	// Lifecycle receives sanitized Host decisions outside admission locks. It must support concurrent calls.
	Lifecycle func(LifecycleEvent)
	// Build identifies the running executable in diagnostic manifests. Unknown
	// fields remain explicit when a caller does not supply release provenance.
	Build           BuildProvenance
	Manager         *session.Manager
	Devices         *device.Registry
	Policy          connectionpolicy.Policy
	Serial          SerialDependencies
	ListSerialPorts func() ([]serialtransport.Port, error)
	// FileTransfer is an explicit Host filesystem/SSH grant. Empty disables it.
	FileTransfer config.FileTransfer
	// TaskInterruptions records admitted device tasks for serving Hosts.
	TaskInterruptions config.TaskInterruptions
}

// Application is the UI-independent entry point for ChannelTerm use cases.
//
// It delegates each concern to the internal serial service, Session Manager,
// Device Registry, and Connection Policy packages. Application intentionally
// owns managed debug operations but no terminal presentation, protocol schema,
// host stdin/stdout, or Host process lifetime. The Composition Root owns the
// supplied Manager and Registry.
type Application struct {
	masterValve     masterValve
	shutdownOnce    sync.Once
	shutdownErr     error
	interruptions   config.TaskInterruptions
	catalog         config.ChannelCatalog
	logins          channelLogins
	bindMu          sync.Mutex // serialize human confirmations within this Host
	observe         func(LifecycleEvent)
	configPath      string
	access          connectionAccess
	manager         *session.Manager
	serial          *serialService
	leases          *leaseCoordinator
	devices         *device.Registry
	policy          connectionpolicy.Policy
	listSerialPorts func() ([]serialtransport.Port, error)
	debug           debugCoordinator
	bridges         bridgeCoordinator
	diagnostics     diagnosticStore
	build           BuildProvenance
	resize          resizeControls
	observations    debugObservations
	transfers       transferCoordinator
	sshConnections  sshConnections
	sshOwner        config.SSHExecutionOwner
	instances       clientInstances
	idle            idleState // protected by instances.mu; admission shares this lock
}

// New creates an Application from Core runtime dependencies.
//
// New does not start or close the supplied Device Registry and does not close
// Manager. The caller that assembled those long-lived resources retains their
// lifecycle ownership. A Manager can serve one Application, shared by its adapters.
func New(dependencies Dependencies) (*Application, error) {
	if err := dependencies.Idle.Validate(); err != nil {
		return nil, err
	}
	if dependencies.Manager == nil {
		return nil, ErrNilApplicationManager
	}
	serial, err := newSerialService(dependencies.Manager, dependencies.Serial)
	if err != nil {
		return nil, err
	}
	policy := dependencies.Policy
	if policy == "" {
		policy = connectionpolicy.Default
	}
	if _, err := connectionpolicy.Parse(string(policy)); err != nil {
		return nil, err
	}
	listPorts := dependencies.ListSerialPorts
	if listPorts == nil {
		listPorts = serialtransport.ListPorts
	}
	application := &Application{
		catalog:         dependencies.Catalog,
		logins:          channelLogins{clients: dependencies.LoginClients, executor: dependencies.ExecutorID},
		configPath:      dependencies.ConfigPath,
		build:           dependencies.Build,
		observe:         dependencies.Lifecycle,
		manager:         dependencies.Manager,
		serial:          serial,
		leases:          newLeaseCoordinator(),
		devices:         dependencies.Devices,
		policy:          policy,
		listSerialPorts: listPorts,
	}
	application.access.blocked = make(map[config.ManualConnection]bool)
	if dependencies.LoginClients.Path != "" {
		closed, err := dependencies.LoginClients.ClosedChannelValves()
		if err != nil {
			return nil, fmt.Errorf("load Host Channel Valves: %w", err)
		}
		application.access.channelValves = make(map[string]channelVeto, len(closed))
		for id, key := range closed {
			application.access.channelValves[id] = channelVeto{closed: true, endpoint: key}
		}
	}
	for _, key := range dependencies.ManualOnly {
		application.access.blocked[connectionKey(key.Transport, key.Endpoint)] = true
	}
	application.serial.guardAccess = application.guardConnection
	application.leases.onLoss = application.publishLeaseLoss
	application.idle.policy = dependencies.Idle
	application.transfers.settings = dependencies.FileTransfer
	// Ordinary Host configuration is restorable. Only an explicit management
	// publication may grant an Agent access to a dedicated SSH profile.
	application.transfers.settings.ProfileGrants = nil
	application.interruptions = dependencies.TaskInterruptions
	// Live grants require an explicit reload after the target Session exists.
	application.transfers.settings.LiveSessions = nil
	application.transfers.settings.ChannelGrants = nil
	application.transfers.settings.SSH = make(map[string]config.FileTransferSSH, len(dependencies.FileTransfer.SSH))
	for name, profile := range dependencies.FileTransfer.SSH {
		application.transfers.settings.SSH[name] = profile
	}
	if err := application.manager.BindRegistrationFinalizer(application.leases.removeRegistration); err != nil {
		return nil, err
	}
	return application, nil
}

// OpenSerial resolves a profile and explicit overrides, opens or reuses a
// serial Session, and returns structured Manager-owned Session metadata.
//
// ctx cancels configuration access and connection setup. A wake byte is sent
// only when the resolved profile enables it, preserving the existing explicit
// opt-in behavior.
func (a *Application) OpenSerial(ctx context.Context, request OpenSerialRequest) (OpenSerialResult, error) {
	if a == nil || a.serial == nil {
		return OpenSerialResult{}, ErrNilApplicationManager
	}
	if err := a.checkOpenAccess(ctx); err != nil {
		return OpenSerialResult{}, err
	}
	ctx, finish, err := a.beginHostWork(ctx, "")
	if err != nil {
		return OpenSerialResult{}, err
	}
	defer finish()
	return a.serial.open(ctx, request)
}

// ListSessions returns a point-in-time snapshot of Application-managed
// Sessions without exposing their Transport implementations.
func (a *Application) ListSessions() []session.SessionInfo {
	if a == nil || a.manager == nil {
		return nil
	}
	return a.manager.ListInfo()
}

// ReadSession returns retained terminal output or waits for output after the
// supplied cursor. A nil cursor reads recent output without waiting.
//
// The caller needs read access. Endpoint protection interrupts pending reads
// and discards their data. Returned bytes retain their raw terminal encoding.
func (a *Application) ReadSession(ctx context.Context, identifier string, cursor *session.OutputCursor, maxBytes int) (session.OutputChunk, error) {
	return readSessionStream(ctx, a, identifier, cursor, maxBytes, session.Session.ReadRecent, session.Session.ReadOutput)
}

// ReadSessionActivity returns retained operation activity or waits after the
// supplied cursor. A nil cursor reads the most recent retained events.
//
// Read access and cancellation follow the same policy as raw output.
func (a *Application) ReadSessionActivity(ctx context.Context, identifier string, cursor *session.ActivityCursor, maxEvents int) (session.ActivityChunk, error) {
	return readSessionStream(ctx, a, identifier, cursor, maxEvents, session.Session.ReadRecentActivity, session.Session.ReadActivity)
}

// ReadSessionEvents returns retained structured Session events or waits after
// the supplied cursor. A nil cursor reads the newest retained events. Events
// are separate from raw output and activity, so each observer has an
// independent cursor and cannot consume terminal data for another client.
func (a *Application) ReadSessionEvents(ctx context.Context, identifier string, cursor *session.EventCursor, maxEvents int) (session.EventChunk, error) {
	return readSessionStream(ctx, a, identifier, cursor, maxEvents, session.Session.ReadRecentEvents, session.Session.ReadEvents)
}

// Resolve observations against the registration captured by the adapter. An
// earlier check on an opaque ID cannot authorize its replacement.
func (a *Application) observerTarget(ctx context.Context, identifier string) (session.Session, string, config.ManualConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", config.ManualConnection{}, err
	}
	if err := CheckClientAccess(ctx, ClientRead); err != nil {
		return nil, "", config.ManualConnection{}, err
	}
	if a == nil || a.manager == nil {
		return nil, "", config.ManualConnection{}, ErrNilApplicationManager
	}
	terminal, metadata, endpoint := a.manager.LookupRegistration(strings.TrimSpace(identifier))
	if terminal == nil {
		return nil, "", config.ManualConnection{}, ErrSessionNotFound
	}
	if !a.matchesRequestRegistration(ctx, metadata.Reference) {
		return nil, "", config.ManualConnection{}, ErrSessionNotFound
	}
	client := ClientIdentityFromContext(ctx)
	if client.InstanceID != "" || client.ParentInstanceID != "" || client.OperationID != "" || ctx.Value(instanceProofKey{}) != nil {
		scope, err := a.verifiedInstanceTarget(ctx)
		if err != nil {
			return nil, "", config.ManualConnection{}, err
		}
		if scope != "" && scope != metadata.Reference {
			return nil, "", config.ManualConnection{}, ErrClientInstance
		}
	}
	return terminal, metadata.Reference, registeredConnectionKey(metadata.Transport, endpoint), nil
}

// The final guard check discards buffered results if protection raced a read.
func readSessionStream[C, R any](ctx context.Context, a *Application, identifier string, cursor *C, limit int,
	recent func(session.Session, int) (R, error), wait func(session.Session, context.Context, C, int) (R, error)) (R, error) {
	var zero R
	terminal, ref, endpoint, err := a.observerTarget(ctx, identifier)
	if err != nil {
		return zero, err
	}
	readCtx, finish, err := a.guardTerminalObservation(ctx, terminal.ID(), ref, endpoint)
	if err != nil {
		return zero, err
	}
	a.observeAgentRegistration(readCtx, terminal.ID(), ref)
	var chunk R
	if cursor == nil {
		chunk, err = recent(terminal, limit)
	} else {
		chunk, err = wait(terminal, readCtx, *cursor, limit)
	}
	if denied := finish(); denied != nil {
		return zero, denied
	}
	return chunk, err
}

// AttachSession records one adapter attachment to an active Session. It does
// not acquire writer ownership or alter Session lifecycle; it only publishes
// observer-visible metadata. The returned ID and reference identify that exact registration.
func (a *Application) AttachSession(ctx context.Context, identifier string) (id, reference string, err error) {
	return a.recordAttachment(ctx, identifier, session.EventSessionAttached)
}

// DetachSession records one adapter detachment from an active Session. It does
// not close the shared Session or affect any other attachment. It returns the recorded target.
func (a *Application) DetachSession(ctx context.Context, identifier string) (id, reference string, err error) {
	return a.recordAttachment(ctx, identifier, session.EventSessionDetached)
}

func (a *Application) recordAttachment(ctx context.Context, identifier string, kind session.EventType) (id, reference string, err error) {
	terminal, ref, key, err := a.observerTarget(ctx, identifier)
	if err != nil {
		return "", "", err
	}
	client := ClientIdentityFromContext(ctx)
	actor := client.Kind
	if localOperator(ctx) {
		actor = "user"
	} else if client.ID == "" {
		actor = "unknown"
	}
	// Event publication only appends to the Session buffer. Serialize it with a
	// policy change so a revoked observer cannot add a late attachment event.
	a.access.mu.Lock()
	defer a.access.mu.Unlock()
	if err := a.checkTerminalObservationLocked(ctx, terminal.ID(), ref, key); err != nil {
		return "", "", err
	}
	if err := context.Cause(ctx); err != nil {
		return "", "", err
	}
	a.observeAgentRegistration(ctx, terminal.ID(), ref)
	terminal.PublishEvent(session.Event{Type: kind, Actor: actor, Client: client})
	return terminal.ID(), ref, nil
}

// ReportFileTransferEvent records a transition for the active writer's file
// transfer. Client provenance comes from the original lease. Reporting a
// transition never extends the lease or writes to the device.
func (a *Application) ReportFileTransferEvent(ctx context.Context, identifier, owner, transferID string, typ session.EventType, actor string, metadata map[string]any) error {
	ctx, terminal, ref, err := a.writeTarget(ctx, identifier)
	if err != nil {
		return err
	}
	if client := ClientIdentityFromContext(ctx); client.ID != "" {
		actor = client.Kind
	}
	return a.reportTransferEvent(terminal, ref, clientLeaseOwner(owner), transferID, typ, actor, metadata, a.leaseMutationCheck(ctx, terminal, ref))
}

// A managed worker can report its final cleanup outcome after cancellation.
// It retains the original stream, registration and private lease capability.
func (a *Application) reportTransferEvent(terminal session.Session, ref string, owner leaseOwner, transferID string, typ session.EventType, actor string, metadata map[string]any, check func() error) error {
	switch typ {
	case session.EventFileTransferStarted, session.EventFileTransferProgress, session.EventFileTransferCompleted, session.EventFileTransferFailed:
	default:
		return fmt.Errorf("unsupported file transfer event type %q", typ)
	}
	transferID = strings.TrimSpace(transferID)
	eventMetadata := copyFileTransferEventMetadata(metadata)
	if err := normalizeCheckpointEventMetadata(eventMetadata); err != nil {
		return err
	}
	eventMetadata["transfer_id"] = transferID
	if typ == session.EventFileTransferCompleted {
		if err := validateCompletedFileTransferMetadata(eventMetadata); err != nil {
			return err
		}
	}
	initiator, cancelled, err := a.leases.recordFileTransferProgress(terminal.ID(), ref, owner, transferID, eventMetadata, check)
	if err != nil {
		return err
	}
	// A Host-confirmed cancellation is emitted after lease release below. Do
	// not expose the transfer process's context cancellation as a duplicate
	// failure before cleanup has completed.
	if typ == session.EventFileTransferFailed && cancelled {
		return nil
	}
	terminal.PublishEvent(session.Event{Type: typ, Actor: eventActor(actor), Client: initiator, Metadata: eventMetadata})
	return nil
}

func copyFileTransferEventMetadata(metadata map[string]any) map[string]any {
	copy := make(map[string]any, len(metadata)+1)
	for key, value := range metadata {
		copy[key] = value
	}
	return copy
}

func validateCompletedFileTransferMetadata(metadata map[string]any) error {
	for _, field := range []string{"source_path", "requested_path", "resolved_path"} {
		value, ok := metadata[field].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return fmt.Errorf("completed file transfer requires non-empty string %s", field)
		}
	}
	if _, ok := metadata["renamed"].(bool); !ok {
		return errors.New("completed file transfer requires boolean renamed")
	}
	return nil
}

func eventActor(actor string) string {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return string(session.ActorSystem)
	}
	return actor
}

// WriteSession writes one complete payload to a managed Session. It rejects
// writes while another operation owns an exclusive lease.
//
// ctx is checked before the operation and between short-write retries. The
// Session retains responsibility for serializing concurrent writers and for
// recording actor and authenticated client provenance; Application never changes
// request.Data. Registered user/agent labels come from the credential. A
// request larger than MaxSessionWriteBytes returns ErrWritePayloadTooLarge
// without looking up or writing to a Session.
func (a *Application) WriteSession(ctx context.Context, identifier string, request session.WriteRequest) (int, error) {
	return a.writeForClient(ctx, identifier, "", request)
}

// WriteSessionWithLease writes one complete payload using owner as the
// capability for an active lease on identifier. owner must match the active
// lease exactly; ordinary writes must continue to use WriteSession. It applies
// the same MaxSessionWriteBytes limit as WriteSession.
func (a *Application) WriteSessionWithLease(ctx context.Context, identifier, owner string, request session.WriteRequest) (int, error) {
	if strings.TrimSpace(owner) == "" {
		return 0, ErrInvalidLeaseOwner
	}
	return a.writeForClient(ctx, identifier, owner, request)
}

// A client-facing write requires a declared principal even when it presents
// a lease. Credentialed callers must pass the instance and generation fence
// at the write gate regardless of which adapter admitted the request.
func (a *Application) writeForClient(ctx context.Context, id, owner string, request session.WriteRequest) (int, error) {
	ctx, terminal, ref, err := a.writeTarget(ctx, id)
	if err != nil {
		return 0, err
	}
	ctx, err = a.admitRawWriter(ctx, ref)
	if err != nil {
		return 0, err
	}
	ctx, finishApproval, err := a.guardCollaboration(ctx, ref, "terminal.write")
	if err != nil {
		return 0, err
	}
	defer finishApproval()
	ctx, finish, err := a.beginHostWork(ctx, ref)
	if err != nil {
		return 0, err
	}
	defer finish()
	grant := requestTerminalGrant(ctx)
	written, err := a.writeToRegistration(ctx, terminal, ref, strings.TrimSpace(id), clientLeaseOwner(owner), request)
	if grant.revoked() {
		return written, errors.Join(ErrClientPermissionDenied, err)
	}
	return written, err
}

// writeTarget establishes caller identity before resolving a terminal for a device
// effect. The caller must recheck the captured registration after taking its gate.
func (a *Application) writeTarget(ctx context.Context, id string) (context.Context, session.Session, string, error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, "", err
	}
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return ctx, nil, "", err
	}
	if a.hostDraining() {
		return ctx, nil, "", ErrHostDraining
	}
	if !localOperator(ctx) {
		ctx = ExternalControl(ctx)
		if err := RequireControlIdentity(ctx); err != nil {
			return ctx, nil, "", err
		}
	}
	terminal, ref, err := a.activityRegistration(ctx, id)
	return ctx, terminal, ref, err
}

// writeToRegistration uses the captured stream through every short write.
// checkControlLocked rechecks its registration after acquiring the write gate.
func (a *Application) writeToRegistration(ctx context.Context, terminal session.Session, ref, display string, writer leaseOwner, request session.WriteRequest) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(request.Data) > MaxSessionWriteBytes {
		return 0, fmt.Errorf("%w: got %d bytes, maximum %d", ErrWritePayloadTooLarge, len(request.Data), MaxSessionWriteBytes)
	}
	if !request.Actor.Valid() {
		return 0, session.ErrInvalidActor
	}
	request.Client = ClientIdentityFromContext(ctx)
	request.Actor = clientActor(ctx, request.Actor)
	// The Session can submit several Channel writes while this payload holds
	// the gate. Recheck the original control and lease on every submission:
	// takeover publishes its fence before recovery can close a blocked stream.
	request.BeforeWrite = func() error {
		a.leases.mu.Lock()
		defer a.leases.mu.Unlock()
		return a.checkControlLocked(ctx, terminal, ref, writer)
	}
	owner := writer.token
	return a.leases.write(ctx, terminal.ID(), writer, display, func() (int, error) {
		a.leases.mu.Lock()
		controlErr := a.checkControlLocked(ctx, terminal, ref, writer)
		if controlErr == nil && controlExternal(ctx) && owner == "" {
			r := a.leases.controls.entries[ref]
			if ClientIdentityFromContext(ctx).Kind == "agent" && (r.view.State != "active" || r.lifetime == managedScope) {
				controlErr = ErrControlRequired
			}
		}
		if controlErr == nil {
			r := a.leases.controls.entries[ref]
			if r.view.State == "active" {
				r.touched = true
			}
		}
		a.leases.mu.Unlock()
		if controlErr != nil {
			return 0, controlErr
		}
		if owner != "" {
			request.Client = a.leases.writeClient(terminal.ID(), writer)
		}
		remaining := request.Data
		written := 0
		for len(remaining) > 0 {
			if err := ctx.Err(); err != nil {
				return written, err
			}
			a.leases.mu.Lock()
			controlErr = a.checkControlLocked(ctx, terminal, ref, writer)
			if controlErr == nil && owner == "" && controlExternal(ctx) {
				r := a.leases.controls.entries[ref]
				if r.credential != nil || r.writer != nil {
					r.rawWriteAttempted = true
				}
			}
			if controlErr == nil && owner != "" {
				if lease := a.leases.leases[terminal.ID()]; (lease.credential != nil || lease.writer != nil || len(terminalTaskFrom(ctx)) > 0) && !lease.writeAttempted {
					lease.writeAttempted = true
					a.leases.leases[terminal.ID()] = lease
				}
			}
			a.leases.mu.Unlock()
			if controlErr != nil {
				return written, controlErr
			}
			request.Data = remaining
			n, err := terminal.Write(request)
			written += n
			if err != nil {
				return written, err
			}
			if n <= 0 {
				return written, io.ErrShortWrite
			}
			remaining = remaining[n:]
		}
		// The write gate still excludes successor writes. A concurrent takeover
		// may already have fenced this operation while the transport was writing.
		if owner == "" && controlExternal(ctx) {
			a.leases.mu.Lock()
			r := a.leases.controls.entries[ref]
			p, _ := ctx.Value(controlProofKey{}).(ControlProof)
			if r != nil && r.lifetime == singleOperationScope && r.view.State == "active" && r.view.Version == p.Version && r.view.OperationID == p.OperationID && (r.credential == nil || !r.credential.accessDenied()) && !r.writer.revoked() {
				finishControlLocked(r)
			}
			a.leases.mu.Unlock()
		}
		return written, nil
	})
}

// AcquireLease creates one exclusive application-level lease for an active
// Session. Readers and raw output are unaffected. Expired file-transfer and
// debug leases close the Session because terminal restoration is unconfirmed.
// File transfers reject pending interactive input before publishing acquisition.
func (a *Application) AcquireLease(ctx context.Context, identifier, owner string, typ LeaseType) (SessionLease, error) {
	ctx, terminal, reference, err := a.writeTarget(ctx, identifier)
	if err != nil {
		return SessionLease{}, err
	}
	ctx, err = a.admitRawWriter(ctx, reference)
	if err != nil {
		return SessionLease{}, err
	}
	ctx, finish, err := a.guardCollaboration(ctx, reference, "terminal.write")
	if err != nil {
		return SessionLease{}, err
	}
	defer finish()
	return a.acquireSessionLease(ctx, terminal, reference, owner, typ, &clientLeaseResources{a.interruptions, requestCredentialUse(ctx)})
}

// Subordinate task leases use their enclosing task's credential and journal.
// A directly issued lease must own these resources itself.
type clientLeaseResources struct {
	journal config.TaskInterruptions
	issuer  *credentialUse
}

func (a *Application) acquireSessionLease(ctx context.Context, terminal session.Session, reference, owner string, typ LeaseType, client *clientLeaseResources) (SessionLease, error) {
	// Publish the acquisition and its output cursor before a competing writer
	// or normal release can use this Session gate.
	gate, releaseGate := a.leases.borrowGate(terminal.ID())
	defer releaseGate()
	if err := gate.lockForWrite(ctx); err != nil {
		return SessionLease{}, err
	}
	defer gate.Unlock()
	check := func() error { return a.checkControlLocked(ctx, terminal, reference, leaseOwner{}) }
	draft, err := a.leases.prepareUnderGate(terminal.ID(), owner, typ, reference, ClientIdentityFromContext(ctx), check)
	if err != nil {
		return SessionLease{}, err
	}
	draft.taskOwned = client == nil
	draft.operationUse = explicitUseID(ctx)
	if typ == LeaseTypeFileTransfer {
		// The Session gate excludes other writers throughout inspection and
		// storage. No control scope or expiry timer exists for an unissued lease.
		var pending bool
		pending, err = terminalHasPendingInteractiveInput(terminal)
		if pending && err == nil {
			err = fmt.Errorf("%w; clear the shell line with Ctrl+C before starting file transfer", ErrTerminalCommandInputPending)
		}
		if err == nil && client != nil {
			admission, cancel := context.WithTimeout(ctx, 5*time.Second)
			draft.fileRecord, err = openTaskRecord(admission, client.journal, draft.TransferID)
			cancel()
		}
		if err != nil {
			a.retireFailedLeaseProof(ctx, terminal.ID(), reference)
			return SessionLease{}, err
		}
	}
	presentationCursor := sessionOutputCursor(terminal)
	lease, err := a.leases.publishUnderGate(draft, check, func(lease *SessionLease) error {
		if client != nil && client.issuer != nil {
			if err := a.leases.bindCredentialLocked(lease, client.issuer); err != nil {
				return err
			}
		}
		if grant := requestTerminalGrant(ctx); client != nil && grant != nil {
			lease.writer = &leaseWriter{grant: grant}
			lease.writer.stop = context.AfterFunc(grant.lifetime, func() { a.leases.revokeClientLease(lease) })
			if window := collaborationWindow(ctx); window != nil {
				lease.writer.approval = window
				lease.writer.stopApproval = context.AfterFunc(window, func() { a.leases.revokeClientLease(lease) })
			}
		}
		if controlExternal(ctx) {
			r := a.leases.controls.entries[reference]
			if r.view.State != "active" {
				a.startControlLocked(r, ctx, managedScope)
			}
			lease.controlVersion = r.view.Version
			lease.Control = ControlProof{Version: r.view.Version, OperationID: r.view.OperationID}
			lease.controlKind, _ = ctx.Value(controlKindKey{}).(string)
		}
		return nil
	})
	if err != nil {
		if draft.fileRecord != nil {
			err = errors.Join(err, taskRecord(draft.fileRecord.Finish).finish())
		}
		return SessionLease{}, err
	}
	terminal.PublishEvent(session.Event{
		Type:   session.EventLeaseAcquired,
		Client: lease.Client,
		Actor:  string(session.ActorSystem),
		Metadata: fileTransferLeaseEventMetadata(lease, map[string]any{
			"type":          string(lease.Type),
			"created_at":    lease.CreatedAt.Format(time.RFC3339Nano),
			"expires_at":    lease.ExpiresAt.Format(time.RFC3339Nano),
			"state":         lease.State,
			"output_cursor": uint64(presentationCursor),
		}),
	})
	if client != nil && typ == LeaseTypeFileTransfer {
		lease.CheckpointTarget = a.fileCheckpointTarget(ctx, terminal.ID(), reference)
	}
	if lease.authorityRevoked() {
		return SessionLease{}, ErrClientPermissionDenied
	}
	return lease, nil
}

// RenewLease extends an active lease only when owner matches its opaque
// capability. Callers must renew before ExpiresAt to retain writer ownership.
func (a *Application) RenewLease(ctx context.Context, identifier, owner string) (SessionLease, error) {
	ctx, terminal, reference, err := a.writeTarget(ctx, identifier)
	if err != nil {
		return SessionLease{}, err
	}
	return a.renewSessionLease(terminal.ID(), reference, clientLeaseOwner(owner), a.leaseMutationCheck(ctx, terminal, reference))
}

// leaseMutationCheck runs under the lease lock. A client
// cannot renew or release another instance's lease by presenting its owner token.
func (a *Application) leaseMutationCheck(ctx context.Context, terminal session.Session, reference string) func() error {
	return func() error {
		if err := a.checkControlLocked(ctx, terminal, reference, leaseOwner{}); err != nil {
			return err
		}
		if lease, ok := a.leases.leases[terminal.ID()]; ok {
			if lease.authorityRevoked() {
				return ErrClientPermissionDenied
			}
			// The file worker already passed its private submission check above.
			// All mutation callers also check the exact lease owner token.
			fileWorker := lease.taskOwned && ctx.Value(serialFileSubmissionKey{}) != nil
			if controlExternal(ctx) && !fileWorker && !ownsControlUse(ctx, lease.Client, lease.operationUse) {
				return ErrLeaseNotOwned
			}
		}
		return nil
	}
}

// renewTaskLease extends an admitted worker's lease on its captured registration.
func (a *Application) renewTaskLease(id, reference, owner string) (SessionLease, error) {
	return a.renewSessionLease(id, reference, taskLeaseOwner(owner), nil)
}

func (a *Application) renewSessionLease(id, reference string, owner leaseOwner, check func() error) (SessionLease, error) {
	lease, err := a.leases.renew(id, reference, owner, check)
	if err == nil {
		a.leases.mu.Lock()
		if r := a.leases.controls.entries[reference]; r != nil && r.lifetime != explicitScope && r.view.State == "active" && r.view.Version == lease.controlVersion {
			a.renewControlLocked(r)
		}
		a.leases.mu.Unlock()
	}
	return lease, err
}

// ReleaseLease releases identifier's lease only when owner matches its owner
// capability. Releasing an already absent lease is successful and idempotent.
// Managed debug leases must end through their MI or RSP bridge lifecycle to
// verify terminal restoration or close the Session.
func (a *Application) ReleaseLease(ctx context.Context, identifier, owner string) error {
	ctx, terminal, reference, err := a.writeTarget(ctx, identifier)
	if err != nil {
		return err
	}
	return a.releaseLease(terminal, reference, clientLeaseOwner(owner), a.leaseMutationCheck(ctx, terminal, reference))
}

// releaseTaskLease lets a worker finish cleanup after its initiating request has ended.
func (a *Application) releaseTaskLease(terminal session.Session, reference, owner string) error {
	return a.releaseLease(terminal, reference, taskLeaseOwner(owner), nil)
}

func (a *Application) releaseLease(terminal session.Session, reference string, owner leaseOwner, check func() error) error {
	// Keep successor output outside this lease's release cursor. Publication
	// runs without the global lease lock and never waits for an observer.
	gate, releaseGate := a.leases.borrowGate(terminal.ID())
	defer releaseGate()
	gate.Lock()
	defer gate.Unlock()
	lease, released, cancelled, err := a.leases.releaseUnderGate(terminal.ID(), reference, owner, check)
	if err != nil {
		return err
	}
	if released {
		defer lease.finishCredential()
		presentationCursor := sessionOutputCursor(terminal)
		terminal.PublishEvent(session.Event{
			Type:   session.EventLeaseReleased,
			Client: lease.Client,
			Actor:  string(session.ActorSystem),
			Metadata: fileTransferLeaseEventMetadata(lease, map[string]any{
				"type":          string(lease.Type),
				"created_at":    lease.CreatedAt.Format(time.RFC3339Nano),
				"state":         "released",
				"output_cursor": uint64(presentationCursor),
			}),
		})
		if cancelled != nil {
			terminal.PublishEvent(session.Event{
				Type:  session.EventFileTransferCancelled,
				Actor: string(session.ActorUser),
				Metadata: map[string]any{
					"transfer_id":    lease.TransferID,
					"transferred":    cancelled.Transferred,
					"total":          cancelled.Total,
					"percent":        cancelled.Percent,
					"reason":         "user_cancelled",
					"lease_released": true,
				},
			})
		}
		if lease.fileRecord != nil {
			return taskRecord(lease.fileRecord.Finish).finish()
		}
	}
	return nil
}

func fileTransferLeaseEventMetadata(lease SessionLease, metadata map[string]any) map[string]any {
	if lease.TransferID != "" {
		metadata["transfer_id"] = lease.TransferID
	}
	return metadata
}

func (a *Application) publishLeaseLoss(lease SessionLease, abortSession bool) {
	reason, message := "lease_expired", "lease expired"
	if lease.State == "revoked" {
		reason, message = "permission_revoked", "lease credential retired"
	}
	if abortSession {
		// Publish the events before closing. The timer cannot wait for the
		// write gate, because closing the stream may be what releases it.
		defer func() {
			go a.closeTaskRegistration(lease.SessionID, lease.sessionReference, reason)
		}()
	} else {
		defer lease.finishCredential()
	}
	terminal, ref, ok := a.manager.GetWithReference(lease.SessionID)
	if !ok || ref != lease.sessionReference || terminal.ID() != lease.SessionID {
		return
	}
	presentationCursor := sessionOutputCursor(terminal)
	if lease.Type == LeaseTypeFileTransfer {
		terminal.PublishEvent(session.Event{
			Type:   session.EventFileTransferFailed,
			Client: lease.Client,
			Actor:  string(session.ActorSystem),
			Metadata: map[string]any{
				"transfer_id":    lease.TransferID,
				"error":          message,
				"reason":         reason,
				"lease_released": true,
			},
		})
	}
	terminal.PublishEvent(session.Event{
		Type:   session.EventLeaseReleased,
		Client: lease.Client,
		Actor:  string(session.ActorSystem),
		Metadata: fileTransferLeaseEventMetadata(lease, map[string]any{
			"type":          string(lease.Type),
			"created_at":    lease.CreatedAt.Format(time.RFC3339Nano),
			"expires_at":    lease.ExpiresAt.Format(time.RFC3339Nano),
			"state":         lease.State,
			"output_cursor": uint64(presentationCursor),
		}),
	})
}

// closeTaskRegistration quarantines a task's terminal when recovery is
// uncertain. The closer that removes this exact registration also releases
// its lease exclusion after Close has interrupted any blocked stream write.
// Independent SSH file tasks retain their own references to the connection. A nil
// result includes loss of close ownership; takeover receipts must join the
// captured registration completion to confirm cleanup.
func (a *Application) closeTaskRegistration(id, ref, reason string) error {
	terminal, ok := a.manager.TakeRegistrationForClose(id, ref)
	if !ok {
		return nil
	}
	return a.manager.CloseRemoved(terminal, ref, reason)
}

// BeginFileTransferCancel atomically opens a confirmation request only when
// identifier currently has an active file-transfer lease. Ordinary terminal
// input can therefore preserve its existing Ctrl+C byte semantics. The Host
// withdraws an unanswered request after FileTransferCancelConfirmationTimeout,
// independently of client disconnection and lease renewal.
func (a *Application) BeginFileTransferCancel(ctx context.Context, identifier string) (FileTransferCancelRequest, error) {
	target, err := a.transferConfirmationTarget(ctx, identifier)
	if err != nil {
		return FileTransferCancelRequest{}, err
	}
	return a.leases.beginFileTransferCancel(target)
}

func (a *Application) transferConfirmationTarget(ctx context.Context, identifier string) (transferLeaseTarget, error) {
	if err := CheckClientAccess(ctx, ClientManage); err != nil {
		return transferLeaseTarget{}, err
	}
	if !localOperator(ctx) && !controlIdentity(ctx) {
		return transferLeaseTarget{}, ErrControlRequired
	}
	terminal, ref, err := a.activityRegistration(ctx, identifier)
	if err != nil {
		return transferLeaseTarget{}, err
	}
	return transferLeaseTarget{sessionID: terminal.ID(), reference: ref, check: func() error {
		return a.checkControlGenerationLocked(ctx, terminal, ref)
	}}, nil
}

// ResolveFileTransferCancel answers a Host-owned confirmation. A negative
// answer resumes immediately. A positive answer waits until the transfer owner
// restores protocol state and releases its lease. Answers after the confirmation
// deadline are rejected; a confirmed cancellation never times out into resume.
func (a *Application) ResolveFileTransferCancel(ctx context.Context, identifier, requestID string, cancel bool) (FileTransferCancelResolution, error) {
	target, err := a.transferConfirmationTarget(ctx, identifier)
	if err != nil {
		return FileTransferCancelResolution{}, err
	}
	return a.leases.resolveFileTransferCancel(ctx, target, requestID, cancel)
}

// FileTransferCheckpoint blocks a lease owner at a safe protocol boundary
// while a user confirmation is pending, then returns continue or cancel. An
// unanswered confirmation expires independently; continuation still requires
// the original transfer's valid lease.
func (a *Application) FileTransferCheckpoint(ctx context.Context, identifier, owner string) (FileTransferControlAction, error) {
	ctx, terminal, reference, err := a.writeTarget(ctx, identifier)
	if err != nil {
		return "", err
	}
	return a.transferCheckpoint(ctx, terminal, reference, clientLeaseOwner(owner))
}

func (a *Application) transferCheckpoint(ctx context.Context, terminal session.Session, reference string, owner leaseOwner) (FileTransferControlAction, error) {
	target := transferLeaseTarget{sessionID: terminal.ID(), reference: reference, check: a.leaseMutationCheck(ctx, terminal, reference)}
	action, err := a.leases.fileTransferCheckpoint(ctx, target, owner)
	if err != nil {
		return "", err
	}
	// A confirmation can outlive Manager removal or a direct stream closure.
	// Waking a checkpoint must not report continuation of that old Session.
	if current, ok := a.manager.Reference(terminal.ID()); !ok || current != reference {
		return "", ErrSessionNotFound
	}
	if terminal.State() != session.StateOpen {
		return "", session.ErrNotOpen
	}
	return action, nil
}

// sessionOutputCursor snapshots the current raw-output tail for presentation
// metadata. It does not consume output or alter any reader's independent
// cursor; an unavailable snapshot merely falls back to the zero cursor.
func sessionOutputCursor(terminal session.Session) session.OutputCursor {
	chunk, err := terminal.ReadRecent(1)
	if err != nil {
		return 0
	}
	return chunk.Next
}

// LeaseStatus reports identifier's current exclusive lease, if any.
func (a *Application) LeaseStatus(identifier string) (SessionLease, bool, error) {
	terminal, err := a.session(identifier)
	if err != nil {
		return SessionLease{}, false, err
	}
	lease, ok := a.leases.status(terminal.ID())
	return lease, ok, nil
}

// closeSession releases the local operator's selected registration. Task
// recovery uses its captured ID and reference directly.
func (a *Application) closeSession(ctx context.Context, identifier string) (session.SessionInfo, error) {
	t, ref, ok := a.manager.GetWithReference(strings.TrimSpace(identifier))
	if !ok || !a.matchesRequestRegistration(ctx, ref) {
		return session.SessionInfo{}, ErrSessionNotFound
	}
	for _, info := range a.ListSessions() {
		if info.ID != t.ID() || info.Metadata.Reference != ref {
			continue
		}
		terminal, closed := a.manager.TakeRegistrationForClose(info.ID, ref)
		if !closed {
			return session.SessionInfo{}, ErrSessionNotFound
		}
		closeErr := a.closeDisconnectedRegistration(terminal, ref, "close_requested")
		if closeErr != nil {
			return session.SessionInfo{}, closeErr
		}
		return info, nil
	}
	return session.SessionInfo{}, ErrSessionNotFound
}

// ListSerialPorts returns operating-system-reported ports without opening a
// Transport, creating a Session, or changing device discovery state.
func (a *Application) ListSerialPorts(ctx context.Context) ([]serialtransport.Port, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a == nil || a.listSerialPorts == nil {
		return nil, errors.New("application serial port lister must not be nil")
	}
	ports, err := a.listSerialPorts()
	if err != nil {
		return nil, fmt.Errorf("list serial ports: %w", err)
	}
	if ports == nil {
		return []serialtransport.Port{}, nil
	}
	return ports, nil
}

// ListDevices returns the current Device Registry snapshot without opening an
// endpoint or creating a Session.
func (a *Application) ListDevices(ctx context.Context) ([]device.Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a == nil || a.devices == nil {
		return nil, ErrNilDeviceRegistry
	}
	return a.devices.List(), nil
}

// DeviceSnapshot returns discovery and scan freshness without opening endpoints.
// Failed or stale snapshots retain the last successful enumeration as historical
// evidence; callers must not present it as current device availability.
func (a *Application) DeviceSnapshot(ctx context.Context) (device.DiscoverySnapshot, error) {
	if err := ctx.Err(); err != nil {
		return device.DiscoverySnapshot{}, err
	}
	if a == nil || a.devices == nil {
		return device.DiscoverySnapshot{}, ErrNilDeviceRegistry
	}
	return a.devices.Snapshot(), nil
}

// ReadDeviceEvents returns retained device transitions or waits after cursor.
// A nil cursor reads recent retained events without waiting.
func (a *Application) ReadDeviceEvents(ctx context.Context, cursor *device.Cursor, maxEvents int) (device.EventChunk, error) {
	if a == nil || a.devices == nil {
		return device.EventChunk{}, ErrNilDeviceRegistry
	}
	if cursor == nil {
		return a.devices.ReadRecent(maxEvents)
	}
	return a.devices.Read(ctx, *cursor, maxEvents)
}

// ConnectionDecision returns the policy action for one discovered endpoint.
// It never opens a Transport, creates a Session, or prompts a user.
func (a *Application) ConnectionDecision(ctx context.Context, transport, endpoint string) (ConnectionDecision, error) {
	if err := ctx.Err(); err != nil {
		return ConnectionDecision{}, err
	}
	if a == nil || a.devices == nil {
		return ConnectionDecision{}, ErrNilDeviceRegistry
	}
	transport = strings.TrimSpace(transport)
	endpoint = strings.TrimSpace(endpoint)
	if transport == "" {
		return ConnectionDecision{}, errors.New("connection decision transport is required")
	}
	if endpoint == "" {
		return ConnectionDecision{}, errors.New("connection decision endpoint is required")
	}
	present := false
	for _, discovered := range a.devices.List() {
		if discovered.Transport == transport && discovered.Endpoint == endpoint && discovered.State == device.StatePresent {
			present = true
			break
		}
	}
	var connectedID string
	for _, info := range a.ListSessions() {
		if info.Metadata.Transport != transport || info.Metadata.Endpoint != endpoint || !info.State.OwnsEndpoint() {
			continue
		}
		if connectedID == "" || info.ID < connectedID {
			connectedID = info.ID
		}
	}
	decision := ConnectionDecision{
		Transport: transport,
		Endpoint:  endpoint,
		Present:   present,
		Connected: connectedID != "",
		Policy:    a.policy,
		Action:    connectionpolicy.Decide(a.policy, present, connectedID != ""),
		SessionID: connectedID,
	}
	if connectedID != "" {
		for _, info := range a.ListSessions() {
			if info.ID == connectedID {
				decision.SessionReference = info.Metadata.Reference
				break
			}
		}
	}
	return decision, nil
}

// ConnectionDecision is the structured result of evaluating a discovered
// endpoint against the current Device Registry, Session snapshot, and policy.
type ConnectionDecision struct {
	Transport        string
	Endpoint         string
	Present          bool
	Connected        bool
	Policy           connectionpolicy.Policy
	Action           connectionpolicy.Action
	SessionID        string
	SessionReference string
}

// SerialProfileInfo is one named, fully resolved Serial connection profile.
// Name identifies the configuration entry; Profile contains inherited values
// after resolution and is never rendered for a particular Adapter.
type SerialProfileInfo struct {
	Name    string
	Profile config.SerialProfile
}

// ListSerialProfiles loads an existing configuration file and returns named
// Serial profiles after inheritance resolution. An absent file is treated as
// an empty profile list so read-only discovery never creates configuration.
func (a *Application) ListSerialProfiles(ctx context.Context, configuredPath string) ([]SerialProfileInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := strings.TrimSpace(configuredPath)
	if path == "" {
		var err error
		path, err = config.DefaultPath()
		if err != nil {
			return nil, fmt.Errorf("resolve serial configuration path: %w", err)
		}
	}
	file, err := config.Load(path)
	if errors.Is(err, os.ErrNotExist) {
		return []SerialProfileInfo{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load serial configuration %q: %w", path, err)
	}
	names := make([]string, 0, len(file.Serial.Profiles))
	for name := range file.Serial.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	profiles := make([]SerialProfileInfo, 0, len(names))
	for _, name := range names {
		profile, err := file.ResolveSerial(name)
		if err != nil {
			return nil, fmt.Errorf("resolve serial profile %q: %w", name, err)
		}
		profiles = append(profiles, SerialProfileInfo{Name: name, Profile: profile})
	}
	return profiles, nil
}

// ResolveSerialTarget verifies that an operating-system serial endpoint is
// currently present and returns the exact name reported by discovery. It never
// opens a Transport or creates a Session. See "Identifiers and References"
// (docs/reference/identifiers.md) for the target and Session identifier boundary.
func (a *Application) ResolveSerialTarget(ctx context.Context, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("serial target must not be empty")
	}
	ports, err := a.ListSerialPorts(ctx)
	if err != nil {
		return "", fmt.Errorf("list serial targets: %w", err)
	}
	for _, port := range ports {
		if serialtransport.SamePortName(port.Name, target) {
			return port.Name, nil
		}
	}
	return "", fmt.Errorf("serial target %q is not present; run channelterm list --transport serial", target)
}

// session resolves one Manager-owned Session without transferring ownership.
func (a *Application) session(identifier string) (session.Session, error) {
	if a == nil || a.manager == nil {
		return nil, ErrNilApplicationManager
	}
	terminal, ok := a.manager.Get(strings.TrimSpace(identifier))
	if !ok {
		return nil, ErrSessionNotFound
	}
	return terminal, nil
}
