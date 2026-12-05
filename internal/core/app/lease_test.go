package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// Coordinator unit fixtures have no Manager registration.
func (c *leaseCoordinator) acquire(id, owner string, typ LeaseType) (SessionLease, error) {
	gate, releaseGate := c.borrowGate(id)
	defer releaseGate()
	gate.Lock()
	defer gate.Unlock()
	lease, err := c.prepareUnderGate(id, owner, typ, "", session.ClientIdentity{}, nil)
	if err != nil {
		return SessionLease{}, err
	}
	return c.publishUnderGate(lease, nil, nil)
}

func (c *leaseCoordinator) release(id, ref, owner string, check func() error) (SessionLease, bool, *FileTransferCancelResolution, error) {
	gate, releaseGate := c.borrowGate(id)
	defer releaseGate()
	gate.Lock()
	defer gate.Unlock()
	return c.releaseUnderGate(id, ref, clientLeaseOwner(owner), check)
}

func (c *leaseCoordinator) remove(id string) { c.removeRegistration(id, "") }

type observedLeasePublication struct {
	*fakeConnectedSession
	observe func(session.Event)
}

func (s *observedLeasePublication) PublishEvent(event session.Event) {
	if s.observe != nil {
		s.observe(event)
	}
	s.fakeConnectedSession.PublishEvent(event)
}

func TestLeasePublicationExcludesOnlySuccessorWritesOnItsSession(t *testing.T) {
	manager := session.NewManager()
	first := &observedLeasePublication{fakeConnectedSession: newFakeConnectedSession("first")}
	second := newFakeConnectedSession("second")
	for _, terminal := range []session.Session{first, second} {
		if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: terminal.ID()}); err != nil {
			t.Fatal(err)
		}
	}
	a, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithLocalOperator(t.Context())
	gate, releaseGate := a.leases.borrowGate(first.ID())
	defer releaseGate()
	var published []session.EventType
	first.observe = func(event session.Event) {
		if event.Type != session.EventLeaseAcquired && event.Type != session.EventLeaseReleased {
			return
		}
		published = append(published, event.Type)
		if gate.TryLock() {
			gate.Unlock()
			t.Error("a successor write can overtake this lease event")
		}
		if !a.leases.mu.TryLock() {
			t.Fatal("event publication holds the global lease lock")
		}
		a.leases.mu.Unlock()
		if _, err := a.WriteSession(ctx, second.ID(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.AcquireLease(ctx, first.ID(), "fixture-owner", LeaseTypeFileTransfer); err != nil {
		t.Fatal(err)
	}
	if err := a.ReleaseLease(ctx, first.ID(), "fixture-owner"); err != nil {
		t.Fatal(err)
	}
	if len(published) != 2 || published[0] != session.EventLeaseAcquired || published[1] != session.EventLeaseReleased || string(second.writtenData()) != "xx" {
		t.Fatalf("published=%v independent output=%q", published, second.writtenData())
	}
}

func TestWriteGatesReclaimedAcrossRegistrations(t *testing.T) {
	manager := session.NewManager()
	a, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithLocalOperator(t.Context())
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("board-%d", i)
		if err := manager.Register(newFakeConnectedSession(id)); err != nil {
			t.Fatal(err)
		}
		if _, err := a.WriteSession(ctx, id, session.WriteRequest{Actor: session.ActorUser, Data: []byte("x")}); err != nil {
			t.Fatal(err)
		}
		ref, _ := manager.Reference(id)
		stream, ok := manager.TakeRegistrationForClose(id, ref)
		if !ok {
			t.Fatal("lost current registration")
		}
		if err := manager.CloseRemoved(stream, ref, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(a.leases.gates); n != 0 {
		t.Fatalf("%d write gates retained after closure", n)
	}
}

func TestReplacementSharesGateWithOriginalWaiter(t *testing.T) {
	manager := session.NewManager()
	a, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(newFakeConnectedSession("board")); err != nil {
		t.Fatal(err)
	}
	ref, _ := manager.Reference("board")
	held, dropHeld := a.leases.borrowGate("board")
	held.Lock()
	waiting, dropWaiting := a.leases.borrowGate("board")
	stream, ok := manager.TakeRegistrationForClose("board", ref)
	if !ok {
		t.Fatal("original missing")
	}
	if err := manager.CloseRemoved(stream, ref, "test"); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(newFakeConnectedSession("board")); err != nil {
		t.Fatal(err)
	}
	held.Unlock()
	dropHeld()
	next, dropNext := a.leases.borrowGate("board")
	waiting.Lock()
	if next.TryLock() {
		next.Unlock()
		t.Fatal("successor overtook original waiter")
	}
	waiting.Unlock()
	dropWaiting()
	dropNext()
	if len(a.leases.gates) != 0 {
		t.Fatal("idle gate retained")
	}
}

func TestTaskLeaseIsConfinedToItsWorker(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "fixture-human", "user")
	terminal, ref, ok := a.manager.GetWithReference("board")
	if !ok {
		t.Fatal("missing fixture registration")
	}
	idle, err := a.SessionControl(user, ref)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := a.acquireSessionLease(WithControlProof(user, controlProof(idle)), terminal, ref, "fixture-owner", LeaseTypeFileTransfer, nil)
	if err != nil {
		t.Fatal(err)
	}
	caller := WithControlProof(user, lease.Control)
	if _, err := a.RenewLease(caller, ref, lease.Owner); !errors.Is(err, ErrLeaseNotOwned) {
		t.Errorf("client renewed worker lease: %v", err)
	}
	if _, err := a.WriteSessionWithLease(caller, ref, lease.Owner, session.WriteRequest{Actor: session.ActorUser, Data: []byte("fixture")}); !errors.Is(err, ErrLeaseNotOwned) {
		t.Errorf("client wrote through worker lease: %v", err)
	}
	if _, err := a.FileTransferCheckpoint(caller, ref, lease.Owner); !errors.Is(err, ErrLeaseNotOwned) {
		t.Errorf("client used worker checkpoint: %v", err)
	}
	if err := a.ReportFileTransferEvent(caller, ref, lease.Owner, lease.TransferID, session.EventFileTransferProgress, "user", nil); !errors.Is(err, ErrLeaseNotOwned) {
		t.Errorf("client reported worker progress: %v", err)
	}
	if err := a.ReleaseLease(caller, ref, lease.Owner); !errors.Is(err, ErrLeaseNotOwned) {
		t.Errorf("client released worker lease: %v", err)
	}
	if _, err := a.renewTaskLease(terminal.ID(), ref, lease.Owner); err != nil {
		t.Fatalf("worker renewal: %v", err)
	}
	if err := a.releaseTaskLease(terminal, ref, lease.Owner); err != nil {
		t.Fatalf("worker release: %v", err)
	}
	control, err := a.SessionControl(user, ref)
	if err != nil {
		t.Fatal(err)
	}
	client, err := a.AcquireLease(WithControlProof(user, controlProof(control)), ref, lease.Owner, LeaseTypeTerminal)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.releaseTaskLease(terminal, ref, lease.Owner); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatal("delayed worker release affected a client lease with the same token", err)
	}
	if err := a.ReleaseLease(WithControlProof(user, client.Control), ref, client.Owner); err != nil {
		t.Fatal(err)
	}
}

func TestApplicationLeaseBlocksOtherWritersAndPreservesOtherSessions(t *testing.T) {
	manager := session.NewManager()
	first := newFakeConnectedSession("first")
	second := newFakeConnectedSession("second")
	if err := first.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := second.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(first, session.SessionMetadata{Transport: "serial", Endpoint: "COM1"}); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(second, session.SessionMetadata{Transport: "serial", Endpoint: "COM2"}); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}

	lease, err := application.AcquireLease(WithLocalOperator(t.Context()), "SER-1", "file-transfer-owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatalf("AcquireLease() error = %v", err)
	}
	if lease.SessionID != "first" || lease.Type != LeaseTypeFileTransfer || lease.TransferID == "" || lease.State != "active" || lease.CreatedAt.IsZero() {
		t.Errorf("AcquireLease() = %#v, want active lease for first", lease)
	}
	if _, err := application.WriteSession(WithLocalOperator(context.Background()), "SER-1", session.WriteRequest{Actor: session.ActorUser, Data: []byte("blocked")}); !errors.Is(err, ErrSessionBusy) || !strings.Contains(err.Error(), "Session SER-1 is locked by file-transfer") {
		t.Errorf("WriteSession() error = %v, want friendly file-transfer busy error", err)
	}
	if got := string(first.writtenData()); got != "" {
		t.Errorf("blocked Session bytes = %q, want none", got)
	}
	if _, err := application.WriteSessionWithLease(WithLocalOperator(context.Background()), "SER-1", "file-transfer-owner", session.WriteRequest{Actor: session.ActorUser, Data: []byte("transfer")}); err != nil {
		t.Fatalf("WriteSessionWithLease() error = %v", err)
	}
	if _, err := application.WriteSession(WithLocalOperator(context.Background()), "SER-2", session.WriteRequest{Actor: session.ActorAgent, Data: []byte("other")}); err != nil {
		t.Fatalf("WriteSession(other Session) error = %v", err)
	}
	if got := string(second.writtenData()); got != "other" {
		t.Errorf("other Session bytes = %q, want other", got)
	}
	if err := application.ReleaseLease(WithLocalOperator(t.Context()), "SER-1", "wrong-owner"); !errors.Is(err, ErrLeaseNotOwned) {
		t.Errorf("ReleaseLease(wrong owner) error = %v, want ErrLeaseNotOwned", err)
	}
	if err := application.ReleaseLease(WithLocalOperator(t.Context()), "SER-1", "file-transfer-owner"); err != nil {
		t.Fatalf("ReleaseLease() error = %v", err)
	}
	events, err := application.ReadSessionEvents(WithLocalOperator(t.Context()), "SER-1", nil, 8)
	if err != nil {
		t.Fatalf("ReadSessionEvents() error = %v", err)
	}
	if len(events.Events) < 3 || events.Events[len(events.Events)-2].Type != session.EventLeaseAcquired || events.Events[len(events.Events)-1].Type != session.EventLeaseReleased {
		t.Errorf("lease events = %+v, want acquired then released", events.Events)
	}
	if events.Events[len(events.Events)-2].Metadata["type"] != string(LeaseTypeFileTransfer) || events.Events[len(events.Events)-1].Metadata["state"] != "released" {
		t.Errorf("lease event metadata = %+v", events.Events[len(events.Events)-2:])
	}
	if events.Events[len(events.Events)-2].Metadata["transfer_id"] != lease.TransferID || events.Events[len(events.Events)-1].Metadata["transfer_id"] != lease.TransferID {
		t.Errorf("lease transfer IDs = %+v, want %q", events.Events[len(events.Events)-2:], lease.TransferID)
	}
	for _, event := range events.Events[len(events.Events)-2:] {
		if _, ok := event.Metadata["output_cursor"].(uint64); !ok {
			t.Errorf("lease event metadata = %+v, want output_cursor uint64", event.Metadata)
		}
	}
	if _, active, err := application.LeaseStatus("SER-1"); err != nil || active {
		t.Errorf("LeaseStatus() = active:%t err:%v, want inactive nil", active, err)
	}
	if _, err := application.WriteSession(WithLocalOperator(context.Background()), "SER-1", session.WriteRequest{Actor: session.ActorUser, Data: []byte("restored")}); err != nil {
		t.Fatalf("WriteSession(after release) error = %v", err)
	}
	if got := string(first.writtenData()); got != "transferrestored" {
		t.Errorf("first Session bytes = %q, want transferrestored", got)
	}
}

func TestLeaseCoordinatorExpiresAbandonedLeaseAndProtectsReplacement(t *testing.T) {
	const leaseTTL = 20 * time.Millisecond
	coordinator := newLeaseCoordinatorWithTTL(leaseTTL)

	first, err := coordinator.acquire("session-1", "abandoned-owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatalf("acquire first lease: %v", err)
	}
	if first.ExpiresAt.IsZero() || !first.ExpiresAt.After(first.CreatedAt) {
		t.Fatalf("first lease expiry = %v, created = %v", first.ExpiresAt, first.CreatedAt)
	}

	time.Sleep(2 * leaseTTL)
	if _, err := coordinator.acquire("session-1", "replacement-owner", LeaseTypeFileTransfer); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("expired transfer admitted replacement before closure: %v", err)
	}
	// Only closing/removing the original registration permits a new Session
	// with this test ID. Expiry alone no longer permits replacement ownership.
	coordinator.remove("session-1")
	replacement, err := coordinator.acquire("session-1", "replacement-owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatalf("acquire replacement lease after removal: %v", err)
	}
	if replacement.Owner != "replacement-owner" || replacement.TransferID == first.TransferID {
		t.Fatalf("replacement lease = %#v, first = %#v", replacement, first)
	}
	if _, _, _, err := coordinator.release("session-1", "", "abandoned-owner", nil); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("release replacement with abandoned owner error = %v, want ErrLeaseNotOwned", err)
	}
}

func TestLeaseCoordinatorRejectsStaleOwnerWriteAfterExpiry(t *testing.T) {
	const leaseTTL = 20 * time.Millisecond
	coordinator := newLeaseCoordinatorWithTTL(leaseTTL)
	if _, err := coordinator.acquire("session-1", "expired-owner", LeaseTypeFileTransfer); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * leaseTTL)
	called := false
	if _, err := coordinator.write(t.Context(), "session-1", clientLeaseOwner("expired-owner"), "SER-1", func() (int, error) {
		called = true
		return 1, nil
	}); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("stale leased write error = %v, want ErrLeaseNotOwned", err)
	}
	if called {
		t.Fatal("stale leased write operation was called after expiry")
	}
}

func TestApplicationLeasedWriteRequiresCurrentOwner(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeConnectedSession("first")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM1"}); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	request := session.WriteRequest{Actor: session.ActorSystem, Data: []byte("protocol")}

	if _, err := application.WriteSessionWithLease(WithLocalOperator(context.Background()), "SER-1", "", request); !errors.Is(err, ErrInvalidLeaseOwner) {
		t.Fatalf("empty-owner leased write error = %v, want ErrInvalidLeaseOwner", err)
	}
	if _, err := application.WriteSessionWithLease(WithLocalOperator(context.Background()), "SER-1", "stale-owner", request); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("unleased write error = %v, want ErrLeaseNotOwned", err)
	}
	if _, err := application.AcquireLease(WithLocalOperator(t.Context()), "SER-1", "current-owner", LeaseTypeFileTransfer); err != nil {
		t.Fatal(err)
	}
	if _, err := application.WriteSessionWithLease(WithLocalOperator(context.Background()), "SER-1", "stale-owner", request); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("wrong-owner write error = %v, want ErrLeaseNotOwned", err)
	}
	if err := application.ReleaseLease(WithLocalOperator(t.Context()), "SER-1", "current-owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := application.WriteSessionWithLease(WithLocalOperator(context.Background()), "SER-1", "current-owner", request); !errors.Is(err, ErrLeaseNotOwned) {
		t.Fatalf("released-owner write error = %v, want ErrLeaseNotOwned", err)
	}
	if got := terminal.writtenData(); len(got) != 0 {
		t.Fatalf("rejected leased writes reached Session: %q", got)
	}
}

func TestExpiredLeaseClosesSessionWithInFlightWrite(t *testing.T) {
	manager := session.NewManager()
	terminal := newBlockingWriteSession("first")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM1"}); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	application.leases.ttl = 20 * time.Millisecond
	if _, err := application.AcquireLease(WithLocalOperator(t.Context()), "SER-1", "blocked-owner", LeaseTypeFileTransfer); err != nil {
		t.Fatal(err)
	}

	writeResult := make(chan error, 1)
	go func() {
		_, writeErr := application.WriteSessionWithLease(WithLocalOperator(context.Background()), "SER-1", "blocked-owner", session.WriteRequest{Actor: session.ActorSystem, Data: []byte("blocked")})
		writeResult <- writeErr
	}()
	select {
	case <-terminal.writeStarted:
	case <-time.After(time.Second):
		t.Fatal("leased write did not start")
	}
	select {
	case writeErr := <-writeResult:
		if !errors.Is(writeErr, session.ErrNotOpen) {
			t.Fatalf("write error = %v, want Session close error", writeErr)
		}
	case <-time.After(time.Second):
		t.Fatal("lease expiry did not close Session and release blocked write")
	}
	if _, ok := manager.Get("first"); ok {
		t.Fatal("expired Session with blocked write remains registered")
	}
}

func TestLeaseExpiryReleasesConfirmedCancellationWait(t *testing.T) {
	const leaseTTL = 20 * time.Millisecond
	coordinator := newLeaseCoordinatorWithTTL(leaseTTL)
	if _, err := coordinator.acquire("session-1", "abandoned-owner", LeaseTypeFileTransfer); err != nil {
		t.Fatal(err)
	}
	request, err := coordinator.beginFileTransferCancel(confirmationFixtureTarget("session-1"))
	if err != nil {
		t.Fatal(err)
	}
	resolved := make(chan FileTransferCancelResolution, 1)
	go func() {
		resolution, _ := coordinator.resolveFileTransferCancel(context.Background(), confirmationFixtureTarget("session-1"), request.RequestID, true)
		resolved <- resolution
	}()

	select {
	case resolution := <-resolved:
		if resolution.State != "expired" {
			t.Fatalf("resolution state = %q, want expired", resolution.State)
		}
	case <-time.After(4 * leaseTTL):
		t.Fatal("confirmed cancellation remained blocked after lease expiry")
	}
}

type blockingWriteSession struct {
	*fakeConnectedSession
	writeStarted chan struct{}
	closed       chan struct{}
	startOnce    sync.Once
	closeOnce    sync.Once
}

func newBlockingWriteSession(id string) *blockingWriteSession {
	return &blockingWriteSession{
		fakeConnectedSession: newFakeConnectedSession(id),
		writeStarted:         make(chan struct{}),
		closed:               make(chan struct{}),
	}
}

func (s *blockingWriteSession) Write(session.WriteRequest) (int, error) {
	s.startOnce.Do(func() { close(s.writeStarted) })
	<-s.closed
	return 0, session.ErrNotOpen
}

func (s *blockingWriteSession) Close() error {
	s.closeOnce.Do(func() { close(s.closed) })
	return s.fakeConnectedSession.Close()
}

func TestApplicationPublishesFileTransferExpiryBeforeLeaseRelease(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeConnectedSession("first")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM1"}); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	application.leases.ttl = 20 * time.Millisecond
	lease, err := application.AcquireLease(WithLocalOperator(t.Context()), "SER-1", "abandoned-owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(40 * time.Millisecond)
	if _, err := application.AcquireLease(WithLocalOperator(t.Context()), "SER-1", "replacement-owner", LeaseTypeFileTransfer); err == nil {
		t.Fatal("AcquireLease() reopened expired transfer Session")
	}
	// The fake retains events after Close so publication order can be checked
	// even though the original registration is no longer publicly readable.
	events, err := terminal.ReadRecentEvents(8)
	if err != nil {
		t.Fatal(err)
	}
	var failedIndex, releasedIndex = -1, -1
	for index, event := range events.Events {
		if event.Metadata["transfer_id"] != lease.TransferID {
			continue
		}
		switch event.Type {
		case session.EventFileTransferFailed:
			if event.Metadata["reason"] == "lease_expired" {
				failedIndex = index
			}
		case session.EventLeaseReleased:
			if event.Metadata["state"] == "expired" {
				releasedIndex = index
			}
		}
	}
	if failedIndex < 0 || releasedIndex <= failedIndex {
		t.Fatalf("expiry events = %#v, want failed before released for %s", events.Events, lease.TransferID)
	}
}

func TestFileTransferCancellationConfirmationPausesResumesAndCancels(t *testing.T) {
	manager := session.NewManager()
	terminal := newFakeConnectedSession("first")
	if err := terminal.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "COM1"}); err != nil {
		t.Fatal(err)
	}
	application, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := application.AcquireLease(WithLocalOperator(t.Context()), "SER-1", "transfer-owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}
	if lease.TransferID == "" {
		t.Fatal("file-transfer lease has empty TransferID")
	}
	if err := application.ReportFileTransferEvent(WithLocalOperator(t.Context()), "SER-1", "transfer-owner", lease.TransferID, session.EventFileTransferProgress, "user", map[string]any{"sent": int64(24576), "total": int64(65536), "percent": 37.5}); err != nil {
		t.Fatal(err)
	}

	request, err := application.BeginFileTransferCancel(WithLocalOperator(t.Context()), "SER-1")
	if err != nil || !request.Active || request.RequestID == "" || request.State != "confirming" {
		t.Fatalf("BeginFileTransferCancel() = %#v, %v", request, err)
	}
	checkpoint := make(chan FileTransferControlAction, 1)
	go func() {
		action, checkpointErr := application.FileTransferCheckpoint(WithLocalOperator(t.Context()), "SER-1", "transfer-owner")
		if checkpointErr != nil {
			checkpoint <- FileTransferControlAction(checkpointErr.Error())
			return
		}
		checkpoint <- action
	}()
	select {
	case action := <-checkpoint:
		t.Fatalf("checkpoint returned %q while confirmation was pending", action)
	case <-time.After(20 * time.Millisecond):
	}
	resumed, err := application.ResolveFileTransferCancel(WithLocalOperator(t.Context()), "SER-1", request.RequestID, false)
	if err != nil || resumed.State != "resumed" {
		t.Fatalf("ResolveFileTransferCancel(false) = %#v, %v", resumed, err)
	}
	if action := <-checkpoint; action != FileTransferContinue {
		t.Fatalf("checkpoint action = %q, want continue", action)
	}

	request, err = application.BeginFileTransferCancel(WithLocalOperator(t.Context()), "SER-1")
	if err != nil {
		t.Fatal(err)
	}
	type resolutionResult struct {
		resolution FileTransferCancelResolution
		err        error
	}
	resolved := make(chan resolutionResult, 1)
	go func() {
		resolution, resolveErr := application.ResolveFileTransferCancel(WithLocalOperator(t.Context()), "SER-1", request.RequestID, true)
		resolved <- resolutionResult{resolution: resolution, err: resolveErr}
	}()
	action, err := application.FileTransferCheckpoint(WithLocalOperator(t.Context()), "SER-1", "transfer-owner")
	if err != nil || action != FileTransferCancel {
		t.Fatalf("FileTransferCheckpoint() = %q, %v, want cancel", action, err)
	}
	if err := application.ReportFileTransferEvent(WithLocalOperator(t.Context()), "SER-1", "transfer-owner", lease.TransferID, session.EventFileTransferFailed, "user", map[string]any{"error": "user_cancelled", "sent": int64(24576), "total": int64(65536), "percent": 37.5}); err != nil {
		t.Fatal(err)
	}
	if err := application.ReleaseLease(WithLocalOperator(t.Context()), "SER-1", "transfer-owner"); err != nil {
		t.Fatal(err)
	}
	result := <-resolved
	if result.err != nil || result.resolution.State != "cancelled" || result.resolution.Transferred != 24576 || result.resolution.Total != 65536 || result.resolution.Percent != 37.5 {
		t.Fatalf("ResolveFileTransferCancel(true) = %#v, %v", result.resolution, result.err)
	}
	events, err := application.ReadSessionEvents(WithLocalOperator(t.Context()), "SER-1", nil, 16)
	if err != nil {
		t.Fatal(err)
	}
	if got := events.Events[len(events.Events)-1]; got.Type != session.EventFileTransferCancelled || got.Metadata["transfer_id"] != lease.TransferID || got.Metadata["reason"] != "user_cancelled" || got.Metadata["lease_released"] != true {
		t.Fatalf("last event = %#v, want released cancellation status", got)
	}
}
