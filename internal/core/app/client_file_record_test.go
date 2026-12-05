package app

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/channel"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/gofrs/flock"
)

func TestChannelReadFailureRetiresOriginalClientFileLease(t *testing.T) {
	closed := make(chan string, 1)
	manager := session.NewObservedManager(func(event, ref, reason string) {
		if event == "session_closed" && reason == "channel_read_failed" {
			closed <- ref
		}
	})
	defer manager.Close()
	a, err := New(Dependencies{Manager: manager, TaskInterruptions: config.TaskInterruptions{Directory: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	register := func() (*session.Core, net.Conn) {
		t.Helper()
		local, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		stream, err := channel.NewStream(local)
		if err != nil {
			t.Fatal(err)
		}
		s, err := session.New("board", stream)
		if err != nil {
			t.Fatal(err)
		}
		if err := manager.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
			t.Fatal(err)
		}
		return s, peer
	}
	original, peer := register()
	host, ctx, finishRequest, agent := credentialTestWriter(t, a, original.ID())
	lease, err := a.AcquireLease(ctx, original.ID(), "fixture-owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}
	finishRequest()
	// Drop only the peer so the Core reader, rather than an Application API,
	// initiates registration cleanup.
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case ref := <-closed:
		if ref != lease.sessionReference {
			t.Fatal("wrong registration closed", ref)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing read failure cleanup")
	}
	admin := transferOperator(t.Context())
	rows, err := a.interruptions.List(admin)
	want := config.InterruptedTask{ID: lease.TransferID, State: "interrupted", DeviceOutcome: "unknown"}
	if err != nil || len(rows) != 1 || rows[0] != want {
		t.Fatal("read failure left the client transfer active", rows, err)
	}
	change, err := host.ManageAgent(admin, AgentRequest{Action: "revoke", ID: agent})
	if err != nil {
		t.Fatal(err)
	}
	retired, err := host.ManageAgent(admin, AgentRequest{Action: "enforce_retirement", Generation: change.RegistrationChange.RetiredGeneration})
	if err != nil || retired.HostRetirement.PendingUses != 0 {
		t.Fatal("closed registration retained the client credential", err)
	}
	replacement, _ := register()
	operator := WithLocalOperator(t.Context())
	next, err := a.AcquireLease(operator, replacement.ID(), lease.Owner, LeaseTypeTerminal)
	if err != nil {
		t.Fatal("original lease blocked the new registration", err)
	}
	if err := a.ReleaseLease(operator, replacement.ID(), next.Owner); err != nil {
		t.Fatal(err)
	}
}

func TestCredentialRetirementReleasesOnlyItsClientLease(t *testing.T) {
	for _, tc := range []struct {
		name          string
		typ           LeaseType
		write         bool
		closeOriginal bool
	}{
		{"unused terminal", LeaseTypeTerminal, false, false},
		{"terminal with partial input", LeaseTypeTerminal, true, true},
		{"debug", LeaseTypeDebug, false, true},
		{"file", LeaseTypeFileTransfer, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, original := newSerialTestApplication(t)
			a.interruptions = config.TaskInterruptions{Directory: t.TempDir()}
			a.manager.Remove(original.ID())
			blocked := &idleBlockingClose{Session: original, started: make(chan struct{}), release: make(chan struct{})}
			unblock := sync.OnceFunc(func() { close(blocked.release) })
			defer unblock()
			if err := a.manager.RegisterWithMetadata(blocked, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
				t.Fatal(err)
			}
			host, ctx, finishRequest, agent := credentialTestWriter(t, a, original.ID())
			lease, err := a.AcquireLease(ctx, original.ID(), "test-owner", tc.typ)
			if err != nil {
				t.Fatal(err)
			}
			if tc.write {
				_, err = a.WriteSessionWithLease(WithControlProof(ctx, lease.Control), original.ID(), lease.Owner, session.WriteRequest{Actor: session.ActorAgent, Data: []byte("partial")})
				if err != nil {
					t.Fatal(err)
				}
			}
			finishRequest()
			admin := transferOperator(t.Context())
			change, err := host.ManageAgent(admin, AgentRequest{Action: "revoke", ID: agent})
			if err != nil {
				t.Fatal(err)
			}
			query := AgentRequest{Action: "enforce_retirement", Generation: change.RegistrationChange.RetiredGeneration}
			pending := func() int {
				t.Helper()
				r, err := host.ManageAgent(admin, query)
				if err != nil {
					t.Fatal(err)
				}
				return r.HostRetirement.PendingUses
			}
			survivor := original
			if tc.closeOriginal {
				select {
				case <-blocked.started:
				case <-time.After(3 * time.Second):
					t.Fatal("original registration did not enter quarantine")
				}
				if pending() != 1 {
					t.Fatal("credential released before physical close")
				}
				survivor = newFakeConnectedSession(original.ID())
				if err := survivor.Connect(t.Context()); err != nil {
					t.Fatal(err)
				}
				if err := a.manager.RegisterWithMetadata(survivor, session.SessionMetadata{Transport: "serial", Endpoint: "successor"}); err != nil {
					t.Fatal(err)
				}
				unblock()
			}
			deadline := time.Now().Add(3 * time.Second)
			for pending() != 0 {
				if time.Now().After(deadline) {
					t.Fatal("retired lease still pending")
				}
				time.Sleep(time.Millisecond)
			}
			if survivor.State() != session.StateOpen || tc.closeOriginal && original.State() != session.StateClosed {
				t.Fatal("incorrect terminal after cleanup")
			}
			if !tc.closeOriginal {
				current, err := a.SessionControl(WithLocalOperator(t.Context()), survivor.ID())
				if err != nil || current.State != "idle" || current.Version == lease.Control.Version {
					t.Fatal("unused lease retained its retired control proof", current.State, err)
				}
			}
			if tc.typ == LeaseTypeFileTransfer {
				rows, err := a.interruptions.List(admin)
				want := config.InterruptedTask{ID: lease.TransferID, State: "interrupted", DeviceOutcome: "unknown"}
				if err != nil || len(rows) != 1 || rows[0] != want {
					t.Fatal("missing interrupted file transfer", rows, err)
				}
			}
			// The old callback cannot revoke a later lease even if the caller
			// selects the same owner token and the registration itself survived.
			operator := WithLocalOperator(t.Context())
			newLease, err := a.AcquireLease(operator, survivor.ID(), lease.Owner, LeaseTypeTerminal)
			if err != nil {
				t.Fatal(err)
			}
			a.leases.revokeClientLease(&lease)
			if _, err = a.RenewLease(operator, survivor.ID(), newLease.Owner); err != nil {
				t.Fatal("old callback affected successor", err)
			}
			if err = a.ReleaseLease(operator, survivor.ID(), newLease.Owner); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClientFileLeaseRecordFollowsOriginalCleanup(t *testing.T) {
	for _, end := range []string{"release", "disconnect", "host shutdown", "expiry"} {
		t.Run(end, func(t *testing.T) {
			a, terminal := newSerialTestApplication(t)
			store := config.TaskInterruptions{Directory: t.TempDir()}
			a.interruptions = store
			ctx := WithLocalOperator(t.Context())
			lease, err := a.AcquireLease(ctx, terminal.ID(), "test-owner", LeaseTypeFileTransfer)
			if err != nil {
				t.Fatal(err)
			}
			switch end {
			case "release":
				err = a.ReleaseLease(ctx, terminal.ID(), lease.Owner)
			case "disconnect":
				_, err = a.CloseSession(ctx, terminal.ID())
			case "host shutdown":
				err = a.Shutdown(t.Context())
			case "expiry":
				a.leases.mu.Lock()
				expired, abort := a.leases.expireLocked(terminal.ID())
				a.leases.mu.Unlock()
				a.leases.notifyLoss(expired, abort)
			}
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				rows, err := store.List(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if end == "release" {
					if _, err := os.Stat(filepath.Join(store.Directory, lease.TransferID+".pending")); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("released record still exists", rows, err)
					}
					break
				}
				want := config.InterruptedTask{ID: lease.TransferID, State: "interrupted", DeviceOutcome: "unknown"}
				if len(rows) == 1 && rows[0] == want {
					break
				}
				if end != "expiry" || time.Now().After(deadline) {
					t.Fatal("missing interruption", rows)
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}

func TestClientLeaseCredentialReleasedOnNormalEnd(t *testing.T) {
	for _, end := range []string{"release", "expiry", "shutdown"} {
		t.Run(end, func(t *testing.T) {
			a, s := newSerialTestApplication(t)
			host, writer, finish, id := credentialTestWriter(t, a, s.ID())
			lease, err := a.AcquireLease(writer, s.ID(), "owner", LeaseTypeTerminal)
			if err != nil {
				t.Fatal(err)
			}
			switch end {
			case "release":
				err = a.ReleaseLease(WithControlProof(writer, lease.Control), s.ID(), lease.Owner)
			case "expiry":
				a.leases.mu.Lock()
				a.leases.stopExpiryLocked(s.ID())
				expired, abort := a.leases.expireLocked(s.ID())
				a.leases.mu.Unlock()
				a.leases.notifyLoss(expired, abort)
			case "shutdown":
				err = a.Shutdown(t.Context())
			}
			if err != nil {
				t.Fatal(err)
			}
			finish()
			if !lease.credential.accessDenied() {
				t.Fatal("completed lease retained its credential")
			}
			admin := transferOperator(t.Context())
			change, err := host.ManageAgent(admin, AgentRequest{Action: "revoke", ID: id})
			if err != nil {
				t.Fatal(err)
			}
			r, err := host.ManageAgent(admin, AgentRequest{Action: "enforce_retirement", Generation: change.RegistrationChange.RetiredGeneration})
			if err != nil || r.HostRetirement.PendingUses != 0 {
				t.Fatal("lease counted after cleanup", end, err)
			}
		})
	}
}

func TestRevocationResolvesFileCancellationWithReportedProgress(t *testing.T) {
	a, s := newSerialTestApplication(t)
	defer a.Shutdown(t.Context())
	host, writer, finish, id := credentialTestWriter(t, a, s.ID())
	lease, err := a.AcquireLease(writer, s.ID(), "fixture", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}
	progress := map[string]any{"sent": 25, "total": 100, "percent": 25}
	err = a.ReportFileTransferEvent(WithControlProof(writer, lease.Control), s.ID(), lease.Owner, lease.TransferID, session.EventFileTransferProgress, "agent", progress)
	if err != nil {
		t.Fatal(err)
	}
	finish()
	operator := WithLocalOperator(t.Context())
	prompt, err := a.BeginFileTransferCancel(operator, s.ID())
	if err != nil {
		t.Fatal(err)
	}
	a.leases.mu.Lock()
	changed := a.leases.fileTransfers[s.ID()].changed
	a.leases.mu.Unlock()
	type answer struct {
		result FileTransferCancelResolution
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		result, err := a.ResolveFileTransferCancel(operator, s.ID(), prompt.RequestID, true)
		done <- answer{result, err}
	}()
	select {
	case <-changed:
	case <-time.After(3 * time.Second):
		t.Fatal("confirmation did not reach the active lease")
	}
	if _, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "revoke", ID: id}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || got.result != (FileTransferCancelResolution{State: "revoked", Transferred: 25, Total: 100, Percent: 25}) {
			t.Fatal("incorrect revoked resolution", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("retirement did not resolve pending confirmation")
	}
}

func TestClientFileLeaseStorageFailurePreservesExplicitControl(t *testing.T) {
	a, _, _ := instanceFixture(t)
	user := controlTestClient(t, a, "lease-user", "user")
	idle, err := a.SessionControl(user, "board")
	if err != nil {
		t.Fatal(err)
	}
	held, err := a.BeginControl(user, "board", controlProof(idle))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "original")
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	a.interruptions = config.TaskInterruptions{Directory: path}
	owner := WithControlProof(user, controlProof(held))
	if _, err := a.AcquireLease(owner, "board", "test-owner", LeaseTypeFileTransfer); err == nil {
		t.Fatal("admitted despite storage failure")
	}
	if _, err := a.RenewControl(user, "board", controlProof(held)); err != nil {
		t.Fatal("failed file admission consumed the explicit control scope", err)
	}
	a.interruptions = config.TaskInterruptions{Directory: t.TempDir()}
	lease, err := a.AcquireLease(owner, "board", "test-owner", LeaseTypeFileTransfer)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ReleaseLease(WithControlProof(user, lease.Control), "board", lease.Owner); err != nil {
		t.Fatal(err)
	}
}

type journalTestSession struct {
	*fakeConnectedSession
	inspected chan struct{}
}

func (s *journalTestSession) ReadRecentActivity(limit int) (session.ActivityChunk, error) {
	chunk, err := s.fakeConnectedSession.ReadRecentActivity(limit)
	close(s.inspected)
	return chunk, err
}

func TestWaitingClientFileAdmissionRechecksRegistrationBeforePublication(t *testing.T) {
	a, _ := newSerialTestApplication(t)
	terminal := &journalTestSession{fakeConnectedSession: newFakeConnectedSession("recorded"), inspected: make(chan struct{})}
	if err := terminal.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(terminal); err != nil {
		t.Fatal(err)
	}
	store := config.TaskInterruptions{Directory: t.TempDir()}
	a.interruptions = store
	lock := flock.New(filepath.Join(store.Directory, "records.lock"))
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx := WithLocalOperator(t.Context())
	ref, _ := a.manager.Reference(terminal.ID())
	other := newFakeConnectedSession("another-device")
	if err := other.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(other); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := a.AcquireLease(ctx, ref, "test-owner", LeaseTypeFileTransfer)
		result <- err
	}()
	select {
	case <-terminal.inspected:
	case <-time.After(3 * time.Second):
		t.Fatal("admission did not complete the initial authority check")
	}
	a.leases.mu.Lock()
	_, active := a.leases.leases[terminal.ID()]
	a.leases.mu.Unlock()
	if active {
		t.Fatal("lease visible before its durable admission")
	}
	if _, err := a.WriteSession(ctx, other.ID(), session.WriteRequest{Actor: session.ActorUser, Data: []byte("independent")}); err != nil {
		t.Fatal("independent Session blocked", err)
	}
	original, ok := a.manager.TakeRegistrationForClose(terminal.ID(), ref)
	if !ok {
		t.Fatal("original registration missing")
	}
	if err := a.manager.CloseRemoved(original, ref, "test-replacement"); err != nil {
		t.Fatal(err)
	}
	next := newFakeConnectedSession(terminal.ID())
	if err := next.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.Register(next); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, ErrSessionNotFound) {
		t.Fatal("admission reached the successor", err)
	}
	entries, err := filepath.Glob(filepath.Join(store.Directory, "*.pending"))
	if err != nil || len(entries) != 0 || len(next.writtenData()) != 0 {
		t.Fatal("rejected admission left a marker or device bytes", entries, err)
	}
}
