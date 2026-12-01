package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/debugger"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/gofrs/flock"
)

const bridgeTestOwner = "EXAMPLE-BRIDGE-MANAGEMENT-CAPABILITY-ONLY"

func bridgeFixture(t *testing.T) (*Application, *fakeConnectedSession) {
	t.Helper()
	m := session.NewManager()
	s := newFakeConnectedSession("bridge-serial")
	s.Connect(context.Background())
	if err := m.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial", Endpoint: "TEST-NO-HARDWARE"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, r := range a.bridges.runs {
			r.op.Lock()
			r.end("closed", nil)
			r.op.Unlock()
		}
		m.Close()
	})
	return a, s
}

func setFixtureBridgeGrant(t *testing.T, a *Application, ctx context.Context, id, issuance string) {
	t.Helper()
	ref, _ := a.manager.Reference(id)
	generation, _ := a.manager.RegistrationIdentity(id, ref)
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), id, generation, "rsp", ClientIdentityFromContext(ctx).ID, issuance); err != nil {
		t.Fatal(err)
	}
}

func bridgeRequest() BridgeStartRequest {
	// Avoid competing with debugger package pool-allocation stress tests when
	// independently built Go package tests run at the same time.
	return BridgeStartRequest{SessionID: "bridge-serial", Owner: bridgeTestOwner, RequestID: "start", ListenAddress: "127.0.0.1:0", AcknowledgeUnverifiedTarget: true}
}

func waitBridgeState(t *testing.T, a *Application, id, want string) BridgeStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, err := a.RSPBridgeStatus(WithLocalOperator(t.Context()), id, bridgeTestOwner)
		if err != nil {
			t.Fatal(err)
		}
		if status.State == want {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("want %s, got %+v", want, status)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestBridgeManagementRequiresOriginalWriterAndPreservesRetainedOutcome(t *testing.T) {
	a, target := bridgeFixture(t)
	removed, ok := a.manager.Remove(target.ID())
	if !ok {
		t.Fatal("missing fixture registration")
	}
	blocked := &idleBlockingClose{Session: removed, started: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(blocked.release) })
	t.Cleanup(release)
	if err := a.manager.RegisterWithMetadata(blocked, session.SessionMetadata{Transport: "serial", Endpoint: "TEST-NO-HARDWARE"}); err != nil {
		t.Fatal(err)
	}
	agent := controlTestWriter(t, a, target.ID())
	setFixtureBridgeGrant(t, a, agent, target.ID(), credentialGeneration(agent))
	idle, err := a.SessionControl(agent, target.ID())
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginControl(agent, target.ID(), controlProof(idle))
	if err != nil {
		t.Fatal(err)
	}
	writer := WithControlProof(agent, controlProof(active))
	start, err := a.StartRSPBridge(writer, bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	id := start.Status.BridgeID
	closeOriginal := func(ctx context.Context) (BridgeStatus, error) {
		return a.CloseRSPBridge(ctx, id, bridgeTestOwner)
	}
	restoreOriginal := func(ctx context.Context) (BridgeStatus, error) {
		return a.RestoreRSPBridge(ctx, id, bridgeTestOwner, "1:2", true)
	}
	for _, act := range []func(context.Context) (BridgeStatus, error){closeOriginal, restoreOriginal} {
		for _, tc := range []struct {
			ctx  context.Context
			want error
		}{
			{t.Context(), ErrControlRequired},
			{WithClientAccess(writer, ClientAccess{}), ErrDevicePermissionDenied},
			{WithLocalOperator(t.Context()), ErrClientPermissionDenied},
			{WithCredentialGeneration(writer, "other-issuance"), ErrClientPermissionDenied},
			{WithInstanceProof(writer, InstanceProof{}), ErrClientInstance},
			{WithControlProof(agent, controlProof(idle)), ErrControlStale},
		} {
			if status, err := act(tc.ctx); !errors.Is(err, tc.want) || status != (BridgeStatus{}) {
				t.Fatalf("management denial: %+v, %v; want %v", status, err, tc.want)
			}
		}
	}
	if target.State() != session.StateOpen || len(target.writtenData()) != 0 {
		t.Fatal("denied management changed original terminal")
	}
	// Once close has removed the original registration, revocation must hide
	// the reply while allowing the already admitted physical cleanup to finish.
	done := make(chan error, 1)
	go func() {
		status, err := closeOriginal(writer)
		if status != (BridgeStatus{}) {
			err = errors.New("revoked close returned private status")
		}
		done <- err
	}()
	select {
	case <-blocked.started:
	case <-time.After(2 * time.Second):
		t.Fatal("authorized close did not reach physical cleanup")
	}
	key := a.bridges.runs[id].connection
	a.applyConnectionPolicy(key, true)
	a.applyConnectionPolicy(key, false)
	release()
	if err := <-done; !errors.Is(err, ErrManualOnly) || target.State() != session.StateClosed {
		t.Fatalf("revoked reply or incomplete physical close: %v, %v", err, target.State())
	}
	if retry, err := closeOriginal(writer); err != nil || retry.State != "closed" {
		t.Fatalf("retained close: %+v, %v", retry, err)
	}
	if retry, err := closeOriginal(WithCredentialGeneration(writer, "reissued")); !errors.Is(err, ErrClientPermissionDenied) || retry != (BridgeStatus{}) {
		t.Fatalf("foreign retained close: %+v, %v", retry, err)
	}
}

func TestRSPBridgeCloseAfterReconnectKeepsNewSessionAndLease(t *testing.T) {
	a, first := bridgeFixture(t)
	started, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CloseSession(WithLocalOperator(t.Context()), first.ID()); err != nil {
		t.Fatal(err)
	}
	next := newFakeConnectedSession(first.ID())
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(next, session.SessionMetadata{Transport: "serial"}); err != nil {
		t.Fatal(err)
	}
	lease, err := a.AcquireLease(WithLocalOperator(t.Context()), next.ID(), "next-owner", LeaseTypeTerminal)
	if err != nil {
		t.Fatal(err)
	}
	defer a.ReleaseLease(WithLocalOperator(t.Context()), next.ID(), lease.Owner)
	if _, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), started.Status.BridgeID, bridgeTestOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RenewLease(WithLocalOperator(t.Context()), next.ID(), lease.Owner); err != nil || next.State() != session.StateOpen {
		t.Fatalf("old bridge affected replacement: state=%v renew=%v", next.State(), err)
	}
}

func TestRSPGrantWithdrawalFencesDetachedRelayAndStartReplay(t *testing.T) {
	a, original := bridgeFixture(t)
	a.interruptions.Directory = t.TempDir()
	agent := controlTestWriter(t, a, original.ID())
	view, err := a.SessionControl(agent, original.ID())
	if err != nil {
		t.Fatal(err)
	}
	caller := WithControlProof(agent, controlProof(view))
	if got, err := a.StartRSPBridge(caller, bridgeRequest()); !errors.Is(err, ErrRSPGrantRequired) || got.Connection != nil || len(a.bridges.runs) != 0 {
		t.Fatal("raw writer started a bridge", got.Status, err)
	}
	ref, _ := a.manager.Reference(original.ID())
	gen, _ := a.manager.RegistrationIdentity(original.ID(), ref)
	setFixtureBridgeGrant(t, a, agent, original.ID(), credentialGeneration(agent))
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), original.ID(), gen, "write", fixtureWriterID, ""); err != nil {
		t.Fatal(err)
	}
	request, cancel := context.WithCancel(caller)
	started, err := a.StartRSPBridge(request, bridgeRequest())
	cancel()
	if err != nil || started.Connection == nil {
		t.Fatal("independent bridge permission", err)
	}
	r := a.bridges.runs[started.Status.BridgeID]
	conn, err := debugger.DialBridge(t.Context(), *started.Connection)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("prior")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for string(original.writtenData()) != "prior" {
		if time.Now().After(deadline) {
			t.Fatal("detached relay did not submit authorized input")
		}
		time.Sleep(time.Millisecond)
	}
	// Keep cleanup queued. The old grant must already fence replay and data
	// even if the administrator immediately republishes the same issuance.
	func() {
		r.op.Lock()
		defer r.op.Unlock()
		setFixtureBridgeGrant(t, a, agent, original.ID(), "")
		setFixtureBridgeGrant(t, a, agent, original.ID(), credentialGeneration(agent))
		if got, err := r.startResult(caller); !errors.Is(err, ErrRSPGrantRequired) || got.Connection != nil {
			t.Fatal("regrant revived a descriptor", err)
		}
		stream := bridgeSessionStream{run: r}
		original.emitOutput([]byte("fixture"))
		if data, _, err := stream.Read(context.WithoutCancel(r.workerCtx)); !errors.Is(err, ErrRSPGrantRequired) || len(data) != 0 {
			t.Fatal("revoked relay exposed copied data", err)
		}
		if err := stream.Write(context.WithoutCancel(r.workerCtx), []byte("fixture")); !errors.Is(err, ErrRSPGrantRequired) || string(original.writtenData()) != "prior" {
			t.Fatal("revoked relay submitted bytes", err)
		}
	}()
	select {
	case <-r.finished:
	case <-time.After(3 * time.Second):
		t.Fatal("withdrawal did not finish bridge cleanup")
	}
	if got := r.snapshot(); got.State != "failed" || original.State() != session.StateClosed {
		t.Fatal("unexpected cleanup outcome", got.State, original.State())
	}
	assertBridgePortReleased(t, started.Status.Address)
	rows, err := a.interruptions.List(t.Context())
	if err != nil || len(rows) != 1 || rows[0].ID != r.id || rows[0].State != "interrupted" || rows[0].DeviceOutcome != "unknown" {
		t.Fatal("missing previously submitted input outcome", rows, err)
	}
}

func TestRSPWithdrawalUnblocksSerialWriteWhileRenewalHoldsManagement(t *testing.T) {
	a, first := bridgeFixture(t)
	a.manager.Remove(first.ID())
	blocked := newBlockingWriteSession(first.ID())
	if err := a.manager.RegisterWithMetadata(blocked, session.SessionMetadata{Transport: "serial"}); err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	agent := controlTestWriter(t, a, first.ID())
	setFixtureBridgeGrant(t, a, agent, first.ID(), credentialGeneration(agent))
	idle, err := a.SessionControl(agent, first.ID())
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.StartRSPBridge(WithControlProof(agent, controlProof(idle)), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	r := a.bridges.runs[result.Status.BridgeID]
	conn, err := debugger.DialBridge(t.Context(), *result.Connection)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("fixture")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked.writeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not reach serial write")
	}
	renew := make(chan error, 1)
	go func() {
		_, err := a.RenewRSPBridge(WithControlProof(agent, result.Status.Control), r.id, bridgeTestOwner)
		renew <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for r.op.TryLock() {
		r.op.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("renewal did not enter management")
		}
		time.Sleep(time.Millisecond)
	}
	setFixtureBridgeGrant(t, a, agent, first.ID(), "")
	select {
	case err := <-renew:
		if err == nil {
			t.Fatal("renewal was admitted after withdrawal")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("revocation deadlocked behind the renewal and serial write")
	}
	select {
	case <-r.finished:
	case <-time.After(3 * time.Second):
		t.Fatal("bridge cleanup did not finish")
	}
	if r.snapshot().State != "failed" || blocked.State() != session.StateClosed {
		t.Fatal("revoked bridge still active")
	}
}

func TestRetiredCredentialClosesDetachedRSPBridge(t *testing.T) {
	for _, state := range []string{"listening", "connected"} {
		t.Run(state, func(t *testing.T) {
			a, original := bridgeFixture(t)
			a.manager.Remove(original.ID())
			blocked := &idleBlockingClose{Session: original, started: make(chan struct{}), release: make(chan struct{})}
			unblock := sync.OnceFunc(func() { close(blocked.release) })
			defer unblock()
			if err := a.manager.RegisterWithMetadata(blocked, session.SessionMetadata{Transport: "serial", Endpoint: "TEST-NO-HARDWARE"}); err != nil {
				t.Fatal(err)
			}
			host, ctx, finishRequest, id := credentialTestWriter(t, a, original.ID())
			setFixtureBridgeGrant(t, a, ctx, original.ID(), credentialGeneration(ctx))
			result, err := a.StartRSPBridge(ctx, bridgeRequest())
			if err != nil {
				t.Fatal(err)
			}
			finishRequest()
			run := a.bridges.runs[result.Status.BridgeID]
			if state == "connected" {
				conn, err := debugger.DialBridge(t.Context(), *result.Connection)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				original.emitOutput([]byte("ready"))
				if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
					t.Fatal(err)
				}
				buf := make([]byte, 5)
				if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ready" {
					t.Fatal("detached relay did not survive ordinary HTTP completion", err)
				}
			}
			admin := transferOperator(t.Context())
			resultChange, err := host.ManageAgent(admin, AgentRequest{Action: "revoke", ID: id})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-blocked.started:
			case <-time.After(3 * time.Second):
				t.Fatal("retirement did not close the original registration")
			}
			query := AgentRequest{Action: "enforce_retirement", Generation: resultChange.RegistrationChange.RetiredGeneration}
			checkPending := func(want int) {
				t.Helper()
				got, err := host.ManageAgent(admin, query)
				if err != nil || got.HostRetirement == nil || got.HostRetirement.PendingUses != want {
					t.Fatalf("expected %d pending, got %+v (%v)", want, got.HostRetirement, err)
				}
			}
			checkPending(1)
			if stale, err := run.startResult(context.WithoutCancel(ctx)); !errors.Is(err, ErrClientPermissionDenied) || stale.Connection != nil {
				t.Fatal("retired request received a bridge descriptor", err)
			}
			next := newFakeConnectedSession(original.ID())
			if err := next.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := a.manager.RegisterWithMetadata(next, session.SessionMetadata{Transport: "serial"}); err != nil {
				t.Fatal(err)
			}
			unblock()
			select {
			case <-run.finished:
			case <-time.After(3 * time.Second):
				t.Fatal("bridge cleanup did not finish")
			}
			checkPending(0)
			if s := run.snapshot(); s.State != "failed" || s.TargetState != "unverified" || s.Error != ErrClientPermissionDenied.Error() {
				t.Fatalf("incorrect retirement outcome: %+v", s)
			}
			if next.State() != session.StateOpen || original.State() != session.StateClosed || len(original.writtenData()) != 0 {
				t.Fatal("retirement changed the successor, failed to close the original, or sent device data")
			}
			assertBridgePortReleased(t, result.Status.Address)
		})
	}
}

func TestRSPBridgeReadinessLeaseAndBinaryRelay(t *testing.T) {
	a, s := bridgeFixture(t)
	q := bridgeRequest()
	q.AcknowledgeUnverifiedTarget = false
	if _, err := a.StartRSPBridge(WithLocalOperator(t.Context()), q); err == nil || !strings.Contains(err.Error(), "unverified") {
		t.Fatalf("readiness: %v", err)
	}
	if _, active, _ := a.LeaseStatus(s.ID()); active {
		t.Fatal("unconfirmed target acquired lease")
	}
	q.AcknowledgeUnverifiedTarget = true
	s.emitOutput([]byte("old shell history"))
	result, err := a.StartRSPBridge(WithLocalOperator(t.Context()), q)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status.TargetState != "unverified" || result.Status.Warning == "" {
		t.Fatal(result.Status)
	}
	if len(s.writtenData()) != 0 {
		t.Fatal("start sent target commands")
	}
	if _, err = a.WriteSession(WithLocalOperator(context.Background()), s.ID(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("bad")}); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("lease bypass: %v", err)
	}
	if err := a.ReleaseLease(WithLocalOperator(t.Context()), s.ID(), a.bridges.runs[result.Status.BridgeID].owner); err == nil {
		t.Fatal("managed lease released")
	}
	client, err := debugger.DialBridge(context.Background(), *result.Connection)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	waitBridgeState(t, a, result.Status.BridgeID, "connected")
	payload := []byte{0, 0xff, '$', '}', '#', '+', 3}
	s.emitOutput(payload)
	client.SetReadDeadline(time.Now().Add(time.Second))
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(client, got); err != nil || !bytes.Equal(payload, got) {
		t.Fatalf("relay replayed/changed bytes: %x %v", got, err)
	}
	if _, err := client.Write(payload); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for !bytes.Equal(s.writtenData(), payload) {
		if time.Now().After(deadline) {
			t.Fatalf("request changed: %x", s.writtenData())
		}
		time.Sleep(time.Millisecond)
	}
	client.Close()
	status := waitBridgeState(t, a, result.Status.BridgeID, "disconnected")
	if status.TargetState != "unverified" {
		t.Fatal("disconnect claimed target recovery")
	}
	if _, active, _ := a.LeaseStatus(s.ID()); !active {
		t.Fatal("disconnect released lease")
	}
	if _, err := a.RestoreRSPBridge(WithLocalOperator(t.Context()), status.BridgeID, bridgeTestOwner, "saved", false); err == nil {
		t.Fatal("unconfirmed shell probed")
	}
	if !bytes.Equal(s.writtenData(), payload) {
		t.Fatal("disconnect/failed restore injected commands")
	}
	status, err = a.CloseRSPBridge(WithLocalOperator(t.Context()), status.BridgeID, bridgeTestOwner)
	if err != nil || status.State != "closed" || s.State() != session.StateClosed {
		t.Fatalf("close: %+v %v", status, err)
	}
	if _, err = a.CloseRSPBridge(WithLocalOperator(t.Context()), status.BridgeID, bridgeTestOwner); err != nil {
		t.Fatal(err)
	}
	assertBridgePortReleased(t, status.Address)
}

func assertBridgePortReleased(t *testing.T, address string) {
	t.Helper()
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("bridge port retained after finalization: %v", err)
	}
	listener.Close()
}

func TestManagedOperationsRequireExplicitPrincipal(t *testing.T) {
	a, target := bridgeFixture(t)
	for _, ctx := range []context.Context{t.Context(), WithStdioObserver(t.Context())} {
		if result, err := a.ExecuteTerminalCommand(ctx, target.ID(), "pwd"); err == nil || result.CommandID != "" {
			t.Fatal("command admitted without a writer")
		}
		q := bridgeRequest()
		if result, err := a.StartDebug(ctx, DebugStartRequest{SessionID: q.SessionID, RequestID: q.RequestID, Owner: q.Owner}); err == nil || result.DebugID != "" {
			t.Fatal("debug task recorded without a writer")
		}
		if result, err := a.StartRSPBridge(ctx, q); err == nil || result.Connection != nil {
			t.Fatal("bridge admitted without a writer")
		}
	}
	if len(a.debug.runs) != 0 || len(a.bridges.runs) != 0 || len(target.writtenData()) != 0 {
		t.Fatal("denied operation created work or wrote terminal bytes")
	}
}

func TestRSPBridgeRetriesCanLeaveWhileAdmissionWaitsForStorage(t *testing.T) {
	a, _ := bridgeFixture(t)
	a.interruptions.Directory = t.TempDir()
	lock := flock.New(filepath.Join(a.interruptions.Directory, "records.lock"))
	defer lock.Close()
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		result BridgeStartResult
		err    error
	}
	q := bridgeRequest()
	ctx, cancel := context.WithTimeout(WithLocalOperator(t.Context()), 4*time.Second)
	defer cancel()
	done := make(chan answer, 1)
	go func() {
		result, err := a.StartRSPBridge(ctx, q)
		done <- answer{result, err}
	}()
	for {
		if _, active, _ := a.LeaseStatus(q.SessionID); active {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("first caller did not reserve the Session")
		case <-time.After(time.Millisecond):
		}
	}
	waiter, stop := context.WithTimeout(ctx, 40*time.Millisecond)
	defer stop()
	if result, err := a.StartRSPBridge(waiter, q); !errors.Is(err, context.DeadlineExceeded) || result.Connection != nil {
		t.Fatal("pending retry ignored its own deadline", err)
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	first := <-done
	if first.err != nil || first.result.Connection == nil {
		t.Fatal("cancelled retry affected the first caller", first.err)
	}
	id := first.result.Status.BridgeID
	if err := a.interruptions.Acknowledge(ctx, id); err == nil {
		t.Fatal("active bridge record could be acknowledged")
	}
	if _, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), id, q.Owner); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.interruptions.Directory, id+".pending")); !os.IsNotExist(err) {
		t.Fatal("closed bridge retained its marker", err)
	}
}

func TestDebugStartRetryRequiresOriginalRegistration(t *testing.T) {
	a, original := bridgeFixture(t)
	operator := WithLocalOperator(t.Context())
	bridge := bridgeRequest()
	first, err := a.StartRSPBridge(operator, bridge)
	if err != nil {
		t.Fatal(err)
	}
	// An invalid ELF is rejected before any debugger process starts. Its
	// retained error still belongs to the original registration.
	debug := DebugStartRequest{SessionID: original.ID(), RequestID: "debug", Owner: bridge.Owner}
	failed, err := a.StartDebug(operator, debug)
	if err == nil || failed.DebugID == "" {
		t.Fatal("expected the original debug setup failure to be retained")
	}
	if _, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), first.Status.BridgeID, bridge.Owner); err != nil {
		t.Fatal(err)
	}
	a.manager.Remove(original.ID())
	next := newFakeConnectedSession(original.ID())
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(next, session.SessionMetadata{Transport: "serial", Endpoint: "replacement"}); err != nil {
		t.Fatal(err)
	}
	if result, err := a.StartRSPBridge(operator, bridge); !errors.Is(err, ErrControlStale) || result.Connection != nil {
		t.Fatal("bridge retry crossed a new registration", err)
	}
	if result, err := a.StartDebug(operator, debug); !errors.Is(err, ErrControlStale) || result.DebugID != "" {
		t.Fatal("debug retry crossed a new registration", err)
	}
}

func TestRSPBridgeAuthorizationRetryAndExpiry(t *testing.T) {
	a, s := bridgeFixture(t)
	q := bridgeRequest()
	first, err := a.StartRSPBridge(WithLocalOperator(t.Context()), q)
	if err != nil {
		t.Fatal(err)
	}
	again, err := a.StartRSPBridge(WithLocalOperator(t.Context()), q)
	if err != nil || first.Status.BridgeID != again.Status.BridgeID || *first.Connection != *again.Connection {
		t.Fatalf("retry changed operation: %v", err)
	}
	for _, denied := range []context.Context{t.Context(), WithStdioObserver(t.Context())} {
		result, err := a.StartRSPBridge(denied, q)
		if err == nil || result.Connection != nil || result.Status.BridgeID != "" {
			t.Fatal("retry exposed private bridge data without an authorized principal")
		}
	}
	other := controlTestClient(t, a, "CL-other", "user")
	view, err := a.SessionControl(other, q.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.StartRSPBridge(WithControlProof(other, controlProof(view)), q)
	if err == nil || result.Status.BridgeID != "" || result.Connection != nil {
		t.Fatal("another authenticated caller recovered the original descriptor")
	}
	q.AllowedPeer = "127.0.0.1"
	if _, err = a.StartRSPBridge(WithLocalOperator(t.Context()), q); err == nil {
		t.Fatal("conflicting retry accepted")
	}
	q.RequestID = "other"
	if _, err = a.StartRSPBridge(WithLocalOperator(t.Context()), q); !errors.Is(err, ErrSessionBusy) {
		t.Fatalf("second bridge: %v", err)
	}
	id := first.Status.BridgeID
	if _, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), id, "wrong"); err == nil {
		t.Fatal("wrong close owner")
	}
	if _, err := a.RSPBridgeStatus(WithLocalOperator(t.Context()), id, "wrong"); err == nil {
		t.Fatal("wrong read owner")
	}
	if _, err := a.RenewRSPBridge(WithLocalOperator(t.Context()), id, "wrong"); err == nil {
		t.Fatal("wrong renew owner")
	}
	// Model elapsed lease time without sleeping or requiring a finer OS clock.
	r := a.bridges.runs[id]
	r.op.Lock()
	r.mu.Lock()
	r.status.ExpiresAt = r.status.ExpiresAt.Add(-debugClientTTL / 2)
	beforeRenewal := r.status.ExpiresAt
	r.mu.Unlock()
	r.op.Unlock()
	renewed, err := a.RenewRSPBridge(WithLocalOperator(t.Context()), id, bridgeTestOwner)
	if err != nil || !renewed.ExpiresAt.After(beforeRenewal) {
		t.Fatalf("renew: %v", err)
	}
	statusJSON, _ := json.Marshal(renewed)
	events, _ := s.ReadRecentEvents(100)
	eventJSON, _ := json.Marshal(events)
	for _, secret := range []string{bridgeTestOwner, first.Connection.Token, a.bridges.runs[id].owner} {
		if strings.Contains(string(statusJSON), secret) || strings.Contains(string(eventJSON), secret) {
			t.Fatal("secret leaked in status/events")
		}
	}
	r.mu.Lock()
	r.status.ExpiresAt = time.Now().Add(-time.Second)
	r.mu.Unlock()
	if _, err := a.RenewRSPBridge(WithLocalOperator(t.Context()), id, bridgeTestOwner); err == nil {
		t.Fatal("expired heartbeat resurrected")
	}
	waitBridgeState(t, a, id, "failed")
	if s.State() != session.StateClosed {
		t.Fatal("expiry left serial open")
	}
}

func TestRSPBridgeVerifiedRestorationAndEchoFailure(t *testing.T) {
	for _, verified := range []bool{true, false} {
		t.Run(map[bool]string{true: "verified", false: "echo-is-not-proof"}[verified], func(t *testing.T) {
			a, s := bridgeFixture(t)
			pattern := regexp.MustCompile(`'([0-9a-f]{12})''([0-9a-f]{12})'`)
			s.onWrite = func(q session.WriteRequest) {
				if verified {
					parts := pattern.FindSubmatch(q.Data)
					if len(parts) == 3 {
						s.emitOutput([]byte("\x1e\x1f" + string(parts[1]) + string(parts[2]) + "\x1f\x1e"))
					}
				} else {
					s.emitOutput(q.Data)
				}
			}
			result, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
			if err != nil {
				t.Fatal(err)
			}
			client, err := debugger.DialBridge(context.Background(), *result.Connection)
			if err != nil {
				t.Fatal(err)
			}
			waitBridgeState(t, a, result.Status.BridgeID, "connected")
			if _, err = a.RestoreRSPBridge(WithLocalOperator(t.Context()), result.Status.BridgeID, bridgeTestOwner, "1:2:3", true); err == nil {
				t.Fatal("restored while external client active")
			}
			client.Close()
			waitBridgeState(t, a, result.Status.BridgeID, "disconnected")
			status, err := a.RestoreRSPBridge(WithLocalOperator(t.Context()), result.Status.BridgeID, bridgeTestOwner, "1:2:3", true)
			if verified {
				if err != nil || status.State != "restored" || status.TargetState != "shell_verified" {
					t.Fatalf("restore: %+v %v", status, err)
				}
				if replay, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest()); err == nil || replay.Connection != nil {
					t.Fatal("restored bridge returned its old descriptor", err)
				}
				if _, err := a.WriteSession(WithLocalOperator(context.Background()), s.ID(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("safe\n")}); err != nil {
					t.Fatal(err)
				}
				if _, err := a.RestoreRSPBridge(WithLocalOperator(t.Context()), status.BridgeID, bridgeTestOwner, "1:2:3", true); err != nil {
					t.Fatal(err)
				}
			} else if err == nil || status.State != "failed" || s.State() != session.StateClosed {
				t.Fatalf("echo falsely recovered: %+v %v", status, err)
			}
			assertBridgePortReleased(t, status.Address)
		})
	}
}

func TestRSPBridgeRestoreCommandPreservesBashHistory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Bash history check runs on Unix")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is unavailable")
	}
	const token = "00112233445566778899aabb"
	for _, mode := range []struct{ name, setup string }{
		{"normal", ":"},
		{"ignore-space", "HISTCONTROL=ignorespace"},
		{"ignore-probe", "HISTIGNORE='*stty*'"},
		{"disabled", "set +o history"},
	} {
		for _, probe := range []struct {
			name, stty string
			verified   bool
		}{
			{"verified", `stty() { if [ "$1" = -g ]; then printf '1:2:3'; fi; }`, true},
			{"stty-failed", `stty() { return 1; }`, false},
			{"readback-mismatch", `stty() { if [ "$1" = -g ]; then printf '4:5:6'; fi; }`, false},
		} {
			t.Run(mode.name+"/"+probe.name, func(t *testing.T) {
				historyPath := filepath.Join(t.TempDir(), "history")
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, bash, "--noprofile", "--norc", "-i")
				cmd.Env = append(os.Environ(), "HISTFILE=/dev/null", "HISTSIZE=100", "HISTCONTROL=", "HISTIGNORE=", "HISTTIMEFORMAT=", "PS1=", "PS2=")
				// A fake stty isolates history semantics from TTY availability; the
				// Linux PTY test separately checks actual terminal restoration.
				cmd.Stdin = strings.NewReader(probe.stty + "\nhistory -c\n" + mode.setup + "\necho USER_BEFORE_RESTORE\n" + rspBridgeRestoreCommand("1:2:3", token) + "echo USER_AFTER_RESTORE\nhistory -w " + quoteTerminalCommand(historyPath) + "\nexit 0\n")
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("Bash: %v, output=%q", err, output)
				}
				history, err := os.ReadFile(historyPath)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(history), token[:12]) || strings.Contains(string(history), "history -d") {
					t.Fatalf("restore probe retained in history: %s", history)
				}
				if mode.name != "disabled" {
					for _, line := range []string{"echo USER_BEFORE_RESTORE\n", "echo USER_AFTER_RESTORE\n"} {
						if !strings.Contains(string(history), line) {
							t.Fatalf("user history lost %q: %s", line, history)
						}
					}
				} else if !strings.Contains(string(history), "set +o history\n") {
					t.Fatalf("last recorded user command was deleted: %s", history)
				}
				if got := bytes.Contains(output, []byte("\x1e\x1f"+token+"\x1f\x1e")); got != probe.verified {
					t.Fatalf("verified response=%t, want %t; output=%q", got, probe.verified, output)
				}
			})
		}
	}
}

func TestRSPBridgeRestoreCommandSupportsPOSIXShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell check runs on Unix")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is unavailable")
	}
	const token = "00112233445566778899aabb"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh)
	cmd.Stdin = strings.NewReader("unset BASH_VERSION\nstty() { if [ \"$1\" = -g ]; then printf '1:2:3'; fi; }\n" + rspBridgeRestoreCommand("1:2:3", token))
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "\x1e\x1f"+token+"\x1f\x1e" {
		t.Fatalf("POSIX restoration: %v, output=%q", err, output)
	}
}

func TestRSPBridgeSerialLossAndPreflightFailure(t *testing.T) {
	a, s := bridgeFixture(t)
	q := bridgeRequest()
	q.ListenAddress = "0.0.0.0:0"
	if _, err := a.StartRSPBridge(WithLocalOperator(t.Context()), q); err == nil {
		t.Fatal("unsafe listener")
	}
	if _, active, _ := a.LeaseStatus(s.ID()); active {
		t.Fatal("failed setup retained lease")
	}
	s.Write(session.WriteRequest{Actor: session.ActorUser, Data: []byte("pending")})
	if _, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest()); !errors.Is(err, ErrTerminalCommandInputPending) {
		t.Fatalf("pending input: %v", err)
	}
	s.Write(session.WriteRequest{Actor: session.ActorUser, Data: []byte("\n")})
	result, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	waitBridgeState(t, a, result.Status.BridgeID, "failed")
}

func TestRSPBridgeCloseInterruptsBlockedSerialWrite(t *testing.T) {
	m := session.NewManager()
	defer m.Close()
	s := newBlockingWriteSession("bridge-serial")
	s.Connect(context.Background())
	if err := m.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	defer a.CloseRSPBridge(WithLocalOperator(t.Context()), result.Status.BridgeID, bridgeTestOwner)
	client, err := debugger.DialBridge(context.Background(), *result.Connection)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.Write([]byte("blocked"))
	select {
	case <-s.writeStarted:
	case <-time.After(time.Second):
		t.Fatal("write did not start")
	}
	done := make(chan error, 1)
	go func() {
		_, err := a.CloseRSPBridge(WithLocalOperator(t.Context()), result.Status.BridgeID, bridgeTestOwner)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("close did not release blocked relay")
	}
}

type lostBridgeSession struct{ *fakeConnectedSession }

func (s lostBridgeSession) ReadOutput(context.Context, session.OutputCursor, int) (session.OutputChunk, error) {
	return session.OutputChunk{Dropped: true}, nil
}

func TestRSPBridgeLostBytesFailClosed(t *testing.T) {
	m := session.NewManager()
	defer m.Close()
	s := lostBridgeSession{newFakeConnectedSession("bridge-serial")}
	s.Connect(context.Background())
	if err := m.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	defer a.CloseRSPBridge(WithLocalOperator(t.Context()), result.Status.BridgeID, bridgeTestOwner)
	client, err := debugger.DialBridge(context.Background(), *result.Connection)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	status := waitBridgeState(t, a, result.Status.BridgeID, "failed")
	if !strings.Contains(status.Error, "data lost") || s.State() != session.StateClosed {
		t.Fatalf("data loss: %+v", status)
	}
}
