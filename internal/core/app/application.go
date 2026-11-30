package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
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
}

// Application is the UI-independent entry point for ChannelTerm use cases.
//
// It delegates each concern to the internal serial service, Session Manager,
// Device Registry, and Connection Policy packages. Application intentionally
// owns managed debug operations but no terminal presentation, protocol schema,
// host stdin/stdout, or Host process lifetime. The Composition Root owns the
// supplied Manager and Registry.
type Application struct {
	catalog         config.ChannelCatalog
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
	instances       clientInstances
	idle            idleState // protected by instances.mu; admission shares this lock
}

// New creates an Application from Core runtime dependencies.
//
// New does not start or close the supplied Device Registry and does not close
// Manager. The caller that assembled those long-lived resources retains their
// lifecycle ownership, allowing one Application to serve multiple adapters.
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
	for _, key := range dependencies.ManualOnly {
		application.access.blocked[connectionKey(key.Transport, key.Endpoint)] = true
	}
	application.serial.guardAccess = application.guardConnection
	application.leases.onExpired = application.publishExpiredLease
	application.idle.policy = dependencies.Idle
	application.transfers.settings = dependencies.FileTransfer
	// Live grants require an explicit reload after the target Session exists.
	application.transfers.settings.LiveSessions = nil
	application.transfers.settings.SSH = make(map[string]config.FileTransferSSH, len(dependencies.FileTransfer.SSH))
	for name, profile := range dependencies.FileTransfer.SSH {
		application.transfers.settings.SSH[name] = profile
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
	if err := a.checkOpenAccess(ctx, ClientWrite); err != nil {
		return OpenSerialResult{}, err
	}
	finish, err := a.beginIdleWork()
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
// ctx controls only cursor waits. The returned OutputChunk is raw terminal
// data and is never converted to CLI or protocol presentation text.
func (a *Application) ReadSession(ctx context.Context, identifier string, cursor *session.OutputCursor, maxBytes int) (session.OutputChunk, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return session.OutputChunk{}, err
	}
	if cursor == nil {
		return terminal.ReadRecent(maxBytes)
	}
	return terminal.ReadOutput(ctx, *cursor, maxBytes)
}

// ResizeSession forwards character dimensions to a managed Session's optional
// Channel capability. It returns the existing lookup, lifecycle, or unsupported
// errors unchanged. Callers own resize authority; this method does not grant a
// lease or expose resizing through any network adapter. Closing the Session
// interrupts an in-flight resize when the underlying transport supports it.
func (a *Application) ResizeSession(identifier string, cols, rows uint16) error {
	terminal, err := a.session(identifier)
	if err != nil {
		return err
	}
	return terminal.Resize(cols, rows)
}

// ReadSessionActivity returns retained operation activity or waits after the
// supplied cursor. A nil cursor reads the most recent retained events.
//
// ctx controls only cursor waits. Activity remains separate from terminal
// output so adapters cannot accidentally interpret local metadata as device
// bytes.
func (a *Application) ReadSessionActivity(ctx context.Context, identifier string, cursor *session.ActivityCursor, maxEvents int) (session.ActivityChunk, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return session.ActivityChunk{}, err
	}
	if cursor == nil {
		return terminal.ReadRecentActivity(maxEvents)
	}
	return terminal.ReadActivity(ctx, *cursor, maxEvents)
}

// ReadSessionEvents returns retained structured Session events or waits after
// the supplied cursor. A nil cursor reads the newest retained events. Events
// are separate from raw output and activity, so each observer has an
// independent cursor and cannot consume terminal data for another client.
func (a *Application) ReadSessionEvents(ctx context.Context, identifier string, cursor *session.EventCursor, maxEvents int) (session.EventChunk, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return session.EventChunk{}, err
	}
	if cursor == nil {
		return terminal.ReadRecentEvents(maxEvents)
	}
	return terminal.ReadEvents(ctx, *cursor, maxEvents)
}

// AttachSession records one adapter attachment to an active Session. It does
// not acquire writer ownership or alter Session lifecycle; it only publishes
// observer-visible metadata on the separate Session event stream.
func (a *Application) AttachSession(identifier, actor string) error {
	return a.AttachSessionForClient(context.Background(), identifier, actor)
}

// AttachSessionForClient records authenticated request provenance alongside the event.
// Actor arguments cannot override a registered client identity.
func (a *Application) AttachSessionForClient(ctx context.Context, identifier, actor string) error {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return err
	}
	terminal.PublishEvent(session.Event{Type: session.EventSessionAttached, Actor: string(clientActor(ctx, session.Actor(eventActor(actor)))), Client: ClientIdentityFromContext(ctx)})
	return nil
}

// DetachSession records one adapter detachment from an active Session. It does
// not close the shared Session or affect any other attachment.
func (a *Application) DetachSession(identifier, actor string) error {
	return a.DetachSessionForClient(context.Background(), identifier, actor)
}

// DetachSessionForClient records authenticated request provenance alongside the event.
// Actor arguments cannot override a registered client identity.
func (a *Application) DetachSessionForClient(ctx context.Context, identifier, actor string) error {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return err
	}
	terminal.PublishEvent(session.Event{Type: session.EventSessionDetached, Actor: string(clientActor(ctx, session.Actor(eventActor(actor)))), Client: ClientIdentityFromContext(ctx)})
	return nil
}

// ReportFileTransferEvent publishes one validated file-transfer transition on
// the Session event stream. owner and transferID must match the active
// file-transfer lease. Metadata is presentation data only and must not include
// transfer payload bytes or lease owner capabilities.
func (a *Application) ReportFileTransferEvent(identifier, owner, transferID string, typ session.EventType, actor string, metadata map[string]any) error {
	return a.ReportFileTransferEventForClient(context.Background(), identifier, owner, transferID, typ, actor, metadata)
}

// ReportFileTransferEventForClient records authenticated request provenance alongside the event.
// Actor arguments cannot override a registered client identity.
func (a *Application) ReportFileTransferEventForClient(ctx context.Context, identifier, owner, transferID string, typ session.EventType, actor string, metadata map[string]any) error {
	switch typ {
	case session.EventFileTransferStarted, session.EventFileTransferProgress, session.EventFileTransferCompleted, session.EventFileTransferFailed:
	default:
		return fmt.Errorf("unsupported file transfer event type %q", typ)
	}
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return err
	}
	transferID = strings.TrimSpace(transferID)
	initiator, err := a.leases.fileTransferReporter(terminal.ID(), owner, transferID)
	if err != nil {
		return err
	}
	if initiator != (session.ClientIdentity{}) {
		ctx = WithClientIdentity(ctx, initiator)
	}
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
	a.leases.recordFileTransferProgress(terminal.ID(), eventMetadata)
	// A Host-confirmed cancellation is emitted after lease release below. Do
	// not expose the transfer process's context cancellation as a duplicate
	// failure before cleanup has completed.
	if typ == session.EventFileTransferFailed && a.leases.fileTransferCancelConfirmed(terminal.ID()) {
		return nil
	}
	terminal.PublishEvent(session.Event{Type: typ, Actor: string(clientActor(ctx, session.Actor(eventActor(actor)))), Client: ClientIdentityFromContext(ctx), Metadata: eventMetadata})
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
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := CheckClientAccess(ctx, ClientWrite); err != nil {
		return 0, err
	}
	if !localOperator(ctx) {
		ctx = ExternalControl(ctx)
		if err := RequireControlIdentity(ctx); err != nil {
			return 0, err
		}
	}
	return a.writeSession(ctx, id, owner, request)
}

func (a *Application) writeSession(ctx context.Context, identifier, owner string, request session.WriteRequest) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(request.Data) > MaxSessionWriteBytes {
		return 0, fmt.Errorf("%w: got %d bytes, maximum %d", ErrWritePayloadTooLarge, len(request.Data), MaxSessionWriteBytes)
	}
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return 0, err
	}
	if !request.Actor.Valid() {
		return 0, session.ErrInvalidActor
	}
	request.Client = ClientIdentityFromContext(ctx)
	request.Actor = clientActor(ctx, request.Actor)
	return a.leases.write(terminal.ID(), owner, strings.TrimSpace(identifier), func() (int, error) {
		ref, ok := a.manager.Reference(terminal.ID())
		if !ok {
			return 0, ErrSessionNotFound
		}
		a.leases.mu.Lock()
		controlErr := a.checkControlLocked(ctx, terminal, ref, owner)
		if controlErr == nil && controlExternal(ctx) && owner == "" {
			r := a.leases.controls.entries[terminal.ID()]
			if ClientIdentityFromContext(ctx).Kind == "agent" && r.view.State != "active" {
				controlErr = ErrControlRequired
			}
		}
		if controlErr == nil {
			r := a.leases.controls.entries[terminal.ID()]
			if r.view.State == "active" {
				r.touched = true
			}
		}
		a.leases.mu.Unlock()
		if controlErr != nil {
			return 0, controlErr
		}
		if owner != "" {
			request.Client = a.leases.writeClient(terminal.ID(), owner)
		}
		remaining := request.Data
		written := 0
		for len(remaining) > 0 {
			if err := ctx.Err(); err != nil {
				return written, err
			}
			a.leases.mu.Lock()
			controlErr = a.checkControlLocked(ctx, terminal, ref, owner)
			a.leases.mu.Unlock()
			if controlErr != nil {
				return written, controlErr
			}
			n, err := terminal.Write(session.WriteRequest{Actor: request.Actor, Client: request.Client, Data: remaining})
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
			r := a.leases.controls.entries[terminal.ID()]
			p, _ := ctx.Value(controlProofKey{}).(ControlProof)
			if r != nil && r.lifetime == singleOperationScope && r.view.State == "active" && r.view.Version == p.Version && r.view.OperationID == p.OperationID {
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
func (a *Application) AcquireLease(identifier, owner string, typ LeaseType) (SessionLease, error) {
	return a.AcquireLeaseForClient(context.Background(), identifier, owner, typ)
}

// AcquireLeaseForClient binds an authenticated initiator to the complete lease
// lifetime, including asynchronous system writes and bounded recovery.
func (a *Application) AcquireLeaseForClient(ctx context.Context, identifier, owner string, typ LeaseType) (SessionLease, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return SessionLease{}, err
	}
	presentationCursor := sessionOutputCursor(terminal)
	reference, ok := a.manager.Reference(terminal.ID())
	if !ok {
		return SessionLease{}, ErrSessionNotFound
	}
	lease, err := a.leases.acquireChecked(terminal.ID(), owner, typ, reference, ClientIdentityFromContext(ctx), func() error {
		return a.checkControlLocked(ctx, terminal, reference, "")
	}, func(lease *SessionLease) {
		if controlExternal(ctx) {
			r := a.leases.controls.entries[terminal.ID()]
			if r.view.State != "active" {
				a.startControlLocked(r, ClientIdentityFromContext(ctx), managedScope)
			}
			lease.controlVersion = r.view.Version
			lease.Control = ControlProof{Version: r.view.Version, OperationID: r.view.OperationID}
			lease.controlKind, _ = ctx.Value(controlKindKey{}).(string)
		}
	})
	if err != nil {
		return SessionLease{}, err
	}
	if typ == LeaseTypeFileTransfer {
		// Inspect after acquiring ownership so another client cannot append input
		// between validation and the transfer bootstrap. Never clear or execute a
		// user's unfinished command merely to make a transfer possible.
		pending, inspectErr := terminalHasPendingInteractiveInput(terminal)
		if inspectErr != nil || pending {
			_, _, _, releaseErr := a.leases.release(terminal.ID(), lease.Owner)
			if inspectErr == nil {
				inspectErr = fmt.Errorf("%w; clear the shell line with Ctrl+C before starting file transfer", ErrTerminalCommandInputPending)
			}
			return SessionLease{}, errors.Join(inspectErr, releaseErr)
		}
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
	return lease, nil
}

// RenewLease extends an active lease only when owner matches its opaque
// capability. Callers must renew before ExpiresAt to retain writer ownership.
func (a *Application) RenewLease(identifier, owner string) (SessionLease, error) {
	return a.RenewLeaseForClient(context.Background(), identifier, owner)
}

// RenewLeaseForClient observes the resolved target of a client renewal request.
func (a *Application) RenewLeaseForClient(ctx context.Context, identifier, owner string) (SessionLease, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return SessionLease{}, err
	}
	lease, err := a.leases.renew(terminal.ID(), owner)
	if err == nil {
		a.leases.mu.Lock()
		if r := a.leases.controls.entries[terminal.ID()]; r != nil && r.lifetime != explicitScope && r.view.State == "active" && r.view.Version == lease.controlVersion {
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
func (a *Application) ReleaseLease(identifier, owner string) error {
	return a.ReleaseLeaseForClient(context.Background(), identifier, owner)
}

// ReleaseLeaseForClient observes the resolved target of a client release request.
func (a *Application) ReleaseLeaseForClient(ctx context.Context, identifier, owner string) error {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return err
	}
	if a.bridges.owns(terminal.ID(), owner) {
		return errors.New("managed RSP bridge lease must end through bridge close or verified restoration")
	}
	if a.debug.owns(terminal.ID(), owner) {
		return errors.New("managed debug lease must end through StopDebug")
	}
	return a.releaseLease(terminal, owner)
}

func (a *Application) releaseLease(terminal session.Session, owner string) error {
	lease, released, cancelled, err := a.leases.release(terminal.ID(), owner)
	if err != nil {
		return err
	}
	if released {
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
	}
	return nil
}

func fileTransferLeaseEventMetadata(lease SessionLease, metadata map[string]any) map[string]any {
	if lease.TransferID != "" {
		metadata["transfer_id"] = lease.TransferID
	}
	return metadata
}

func (a *Application) publishExpiredLease(lease SessionLease, abortSession bool) {
	identifier := lease.SessionID
	if lease.Type == LeaseTypeFileTransfer {
		identifier = lease.sessionReference
	}
	if abortSession {
		// Expiry must not wait for the per-Session lease gate: the active write
		// holds it until Channel.Write returns. Close runs asynchronously so the
		// Channel is released first, which unblocks the write and lets lease-state
		// cleanup acquire the gate afterward.
		defer func() {
			go func() {
				if lease.Type == LeaseTypeFileTransfer {
					if removed, _ := a.removeAndCloseSession(identifier, "lease_expired"); removed {
						a.leases.finishFileTransferExpiry(lease)
					}
					// Another closer may have removed the registration but not
					// closed its Channel yet. It owns exclusion cleanup too.
					return
				}
				a.closeSessionAfterExpiredWrite(lease.SessionID)
			}()
		}()
	}
	terminal, err := a.session(identifier)
	if err != nil {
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
				"error":          "lease expired",
				"reason":         "lease_expired",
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
			"state":         "expired",
			"output_cursor": uint64(presentationCursor),
		}),
	})
}

// closeSessionAfterExpiredWrite removes the Manager-owned Session before
// clearing its recovering lease state. Session.Close interrupts the write that
// still holds the lease gate, after which remove can acquire that gate safely.
func (a *Application) closeSessionAfterExpiredWrite(sessionID string) {
	_, _ = a.removeAndCloseSession(sessionID, "lease_expired")
	a.leases.remove(sessionID)
}

// BeginFileTransferCancel atomically opens a confirmation request only when
// identifier currently has an active file-transfer lease. Ordinary terminal
// input can therefore preserve its existing Ctrl+C byte semantics. The Host
// withdraws an unanswered request after FileTransferCancelConfirmationTimeout,
// independently of client disconnection and lease renewal.
func (a *Application) BeginFileTransferCancel(identifier string) (FileTransferCancelRequest, error) {
	return a.BeginFileTransferCancelForClient(context.Background(), identifier)
}

// BeginFileTransferCancelForClient observes the resolved cancellation target.
func (a *Application) BeginFileTransferCancelForClient(ctx context.Context, identifier string) (FileTransferCancelRequest, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return FileTransferCancelRequest{}, err
	}
	return a.leases.beginFileTransferCancel(terminal.ID())
}

// ResolveFileTransferCancel answers a Host-owned confirmation. A negative
// answer resumes immediately. A positive answer waits until the transfer owner
// restores protocol state and releases its lease. Answers after the confirmation
// deadline are rejected; a confirmed cancellation never times out into resume.
func (a *Application) ResolveFileTransferCancel(ctx context.Context, identifier, requestID string, cancel bool) (FileTransferCancelResolution, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return FileTransferCancelResolution{}, err
	}
	return a.leases.resolveFileTransferCancel(ctx, terminal.ID(), requestID, cancel)
}

// FileTransferCheckpoint blocks a lease owner at a safe protocol boundary
// while a user confirmation is pending, then returns continue or cancel. An
// unanswered confirmation expires independently; continuation still requires
// the original transfer's valid lease.
func (a *Application) FileTransferCheckpoint(ctx context.Context, identifier, owner string) (FileTransferControlAction, error) {
	terminal, err := a.activitySession(ctx, identifier)
	if err != nil {
		return "", err
	}
	reference, ok := a.manager.Reference(terminal.ID())
	if !ok {
		return "", ErrSessionNotFound
	}
	action, err := a.leases.fileTransferCheckpoint(ctx, terminal.ID(), owner)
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

// CloseSession removes and closes a managed Session identified by its opaque
// ID or short reference. It returns the pre-close SessionInfo so adapters can
// report stable metadata without retaining the Session object.
func (a *Application) CloseSession(identifier string) (session.SessionInfo, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return session.SessionInfo{}, ErrSessionNotFound
	}
	for _, info := range a.ListSessions() {
		if info.ID != identifier && info.Metadata.Reference != identifier {
			continue
		}
		closed, closeErr := a.removeAndCloseSession(info.Metadata.Reference, "close_requested")
		if !closed {
			return session.SessionInfo{}, ErrSessionNotFound
		}
		a.leases.removeRegistration(info.ID, info.Metadata.Reference)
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
		if info.Metadata.Transport != transport || info.Metadata.Endpoint != endpoint || !activeSessionState(info.State) {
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

// removeAndCloseSession transfers one Session out of Manager ownership before
// closing its Channel. Transport-specific services open Sessions but do not
// own transport-neutral lookup or cleanup after registration.
func (a *Application) removeAndCloseSession(identifier, reason string) (bool, error) {
	if a == nil || a.manager == nil {
		return false, ErrNilApplicationManager
	}
	terminal, ref, ok := a.manager.RemoveWithReference(strings.TrimSpace(identifier))
	if !ok {
		return false, nil
	}
	return true, a.closeDisconnectedRegistration(terminal, ref, reason)
}

// activeSessionState identifies lifecycles that still own an endpoint and
// therefore suppress a discovery-driven duplicate connection attempt.
func activeSessionState(state session.SessionState) bool {
	switch state {
	case session.StateNew, session.StateConnecting, session.StateOpen, session.StateClosing:
		return true
	default:
		return false
	}
}
