package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/gofrs/flock"
)

func TestHostShutdownWaitsForBridgeCleanup(t *testing.T) {
	a, _ := bridgeFixture(t)
	a.interruptions.Directory = t.TempDir()
	start, err := a.StartRSPBridge(WithLocalOperator(t.Context()), bridgeRequest())
	if err != nil {
		t.Fatal(err)
	}
	run := a.bridges.runs[start.Status.BridgeID]
	// Hold the real journal transaction after admission. The relay can stop,
	// but the active marker cannot be retired until this lock is released.
	lock := flock.New(filepath.Join(a.interruptions.Directory, "records.lock"))
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() {
		if err := lock.Close(); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(release)
	done := make(chan error, 2)
	go func() { done <- a.Shutdown(t.Context()) }()
	select {
	case <-run.workerDone:
	case err := <-done:
		t.Fatalf("shutdown returned before bridge cleanup: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not reach bridge cleanup")
	}
	go func() { done <- a.Shutdown(t.Context()) }()
	if _, err := a.AcquireLease(WithLocalOperator(t.Context()), "SER-1", "new-owner", LeaseTypeFileTransfer); !errors.Is(err, ErrHostDraining) {
		t.Fatalf("new file lease during shutdown: %v", err)
	}
	select {
	case err := <-done:
		t.Fatalf("shutdown returned during bridge cleanup: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	for range 2 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("shutdown did not finish after cleanup")
		}
	}
}

func TestHostShutdownClosesBlockedCommandAfterGrace(t *testing.T) {
	m := session.NewManager()
	s := newBlockingWriteSession("blocked")
	if err := s.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := m.RegisterWithMetadata(s, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	a.interruptions.Directory = t.TempDir()
	command := make(chan error, 1)
	go func() {
		_, err := a.ExecuteTerminalCommand(WithLocalOperator(t.Context()), "SER-1", "pwd")
		command <- err
	}()
	select {
	case <-s.writeStarted:
	case err := <-command:
		t.Fatalf("command returned before its first write: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("command did not reach its first write")
	}
	grace, cancel := context.WithCancel(t.Context())
	cancel()
	if err := a.Shutdown(grace); !errors.Is(err, context.Canceled) {
		t.Fatalf("expired shutdown grace: %v", err)
	}
	if err := <-command; err == nil {
		t.Fatal("blocked command reported success")
	}
	if err := a.Shutdown(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("repeat shutdown lost original result: %v", err)
	}
}

func TestHostDeviceWorkProtectsOnlyItsRegistrationFromIdleReclamation(t *testing.T) {
	a, _ := bridgeFixture(t)
	_, finish, err := a.beginHostWork(t.Context(), "SER-1")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	a.leases.mu.Lock()
	defer a.leases.mu.Unlock()
	a.instances.mu.Lock()
	defer a.instances.mu.Unlock()
	for reference, expected := range map[string]string{"SER-1": "setup", "SER-2": "idle"} {
		if got := a.idleReasonLocked(reference, reference, nil, a.instances.clock()); got != expected {
			t.Errorf("work on SER-1, idle reason for %s: got %s, want %s", reference, got, expected)
		}
	}
}
