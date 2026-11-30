package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/gofrs/flock"
)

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
				a.leases.notifyExpired(expired, abort)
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
	original, ok := a.manager.RemoveRegistration(terminal.ID(), ref)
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
