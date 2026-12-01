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
	t.Cleanup(func() { _ = m.Close() })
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
	now := time.Now()
	a.instances.now = func() time.Time { return now }
	ctx := WithClientIdentity(context.Background(), session.ClientIdentity{ID: "test", Kind: "agent"})
	ctx = grantFixtureRead(t, a, WithClientAccess(ctx, ClientAccess{}), board.ID())
	_, first := registerInstance(t, a, ctx)
	_, second := registerInstance(t, a, ctx)
	for _, p := range []InstanceProof{first, second} {
		if _, err := a.SetClientUse(ctx, p, "private-label", "SER-1", "monitor"); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.EndClientInstance(ctx, first); err != nil {
		t.Fatal(err)
	}
	now = now.Add(ClientInstanceTTL)
	for range 5 {
		sweepIdle(t, a)
		now = now.Add(time.Second)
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
