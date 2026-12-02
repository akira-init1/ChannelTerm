package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestLifecycleReportsFinalUseExpiryAndReclamationOnce(t *testing.T) {
	var mu sync.Mutex
	var events []LifecycleEvent
	observe := func(e LifecycleEvent) { mu.Lock(); defer mu.Unlock(); events = append(events, e) }
	m := session.NewObservedManager(func(event, ref, reason string) { observe(LifecycleEvent{Type: event, Reference: ref, Reason: reason}) })
	board := newFakeConnectedSession("untrusted-terminal-label")
	if err := board.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Label: "untrusted-label"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: m, Lifecycle: observe, Idle: IdlePolicy{SessionTimeout: time.Second, ExitTimeout: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := a.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	now := time.Now()
	a.instances.now = func() time.Time { return now }
	ctx := WithClientIdentity(context.Background(), session.ClientIdentity{ID: "test", Kind: "agent"})
	ctx = grantFixtureRead(t, a, WithClientAccess(ctx, ClientAccess{}), board.ID())
	_, first := registerInstance(t, a, ctx)
	_, second := registerInstance(t, a, ctx)
	firstUse, err := a.SetClientUse(ctx, first, "private-label", "SER-1", "monitor")
	if err != nil {
		t.Fatal(err)
	}
	secondUse, err := a.SetClientUse(ctx, second, "private-label", "SER-1", "monitor")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.EndClientInstance(ctx, first); err != nil {
		t.Fatal(err)
	}
	// Removing an observation can invalidate a concurrent sweep's admission
	// snapshot. Advance the clock only after the corresponding cleanup finishes.
	waitObservationCleanup(t, firstUse)
	now = now.Add(ClientInstanceTTL)
	if sweepIdle(t, a) {
		t.Fatal("exit on instance expiry")
	}
	waitObservationCleanup(t, secondUse)
	now = now.Add(a.idle.policy.SessionTimeout)
	if sweepIdle(t, a) || board.State() != session.StateClosed {
		t.Fatal("expected Session reclamation before Host exit")
	}
	if sweepIdle(t, a) {
		t.Fatal("exit before Host grace")
	}
	now = now.Add(a.idle.policy.ExitTimeout)
	if !sweepIdle(t, a) || !sweepIdle(t, a) {
		t.Fatal("expected an irreversible Host exit decision after grace")
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []LifecycleEvent{
		{Type: "session_created", Reference: "SER-1"},
		{Type: "instance_expired", Reason: "presence_ttl", Reference: "SER-1", InstanceID: second.ID},
		{Type: "last_user_left", Reason: "instance_expired", Reference: "SER-1"},
		{Type: "session_reclaimed", Reason: "idle_timeout", Reference: "SER-1"},
		{Type: "session_closed", Reason: "idle_timeout", Reference: "SER-1"},
		{Type: "host_idle", Reason: "no_retained_work"},
		{Type: "host_draining", Reason: "idle_timeout"},
	}
	if len(events) != len(want) {
		t.Fatalf("events: %+v", events)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event %d: got %+v want %+v", i, events[i], want[i])
		}
	}
}
