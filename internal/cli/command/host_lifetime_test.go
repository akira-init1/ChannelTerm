package command

import (
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

type idleTestSession struct{ session.Session }

func (idleTestSession) PublishEvent(session.Event)  {}
func (idleTestSession) ID() string                  { return "test-open" }
func (idleTestSession) State() session.SessionState { return session.StateOpen }
func (idleTestSession) Close() error                { return nil }

func TestAutoHostExpiry(t *testing.T) {
	for _, source := range []string{"cli", "agent", "manual", "autostart"} {
		t.Run(source, func(t *testing.T) {
			t.Setenv(hostSourceEnv, source)
			manager := session.NewManager()
			defer manager.Close()
			a, err := app.New(app.Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			h := newHostLifetime(a, config.Host{})
			if h.expire(h.started.Add(299 * time.Second)) {
				t.Fatal("expired early")
			}
			if !h.enter() || h.expire(h.started.Add(time.Hour)) {
				t.Fatal("expired during call")
			}
			h.leave()
			if err := manager.Register(idleTestSession{}); err != nil {
				t.Fatal(err)
			}
			if h.expire(h.started.Add(time.Hour)) {
				t.Fatal("closed open Session")
			}
			manager.Remove("test-open")
			automatic := source == "cli" || source == "agent"
			if h.expire(h.started.Add(time.Hour+300*time.Second)) != automatic {
				t.Fatalf("unexpected expiry for %s", source)
			}
			if h.enter() == automatic {
				t.Fatal("incorrect admission after expiry")
			}
			if automatic && manager.Register(idleTestSession{}) == nil {
				t.Fatal("registration raced idle shutdown")
			}
		})
	}
}
func TestAutoHostTimeoutDisabled(t *testing.T) {
	t.Setenv(hostSourceEnv, "cli")
	n := 0
	h := newHostLifetime(nil, config.Host{IdleTimeout: &n})
	if h.expire(h.started.Add(time.Hour)) {
		t.Fatal("zero should disable idle shutdown")
	}
}
