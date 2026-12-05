package app

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

type takeoverStream struct {
	*fakeConnectedSession
	closeErr error
	receipt  chan ControlResult
}

func (s *takeoverStream) Close() error {
	_ = s.fakeConnectedSession.Close()
	return s.closeErr
}

func (s *takeoverStream) PublishEvent(event session.Event) {
	s.fakeConnectedSession.PublishEvent(event)
	if result, ok := event.Metadata["result"].(ControlResult); ok {
		s.receipt <- result
	}
}

func TestTakeoverReportsOriginalRegistrationCleanup(t *testing.T) {
	for _, tc := range []struct{ name, recovery, event string }{
		{"normal", "session_closed", "session_closed"},
		{"stream error", "close_failed", "session_close_error"},
		{"release error", "close_failed", "session_close_error"},
		{"competing release", "close_failed", "session_close_error"},
		{"deferred release", "close_failed", "session_close_error"},
		{"untracked removal", "close_unknown", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := make(chan string, 2)
			manager := session.NewObservedManager(func(event, ref, reason string) {
				if ref == "SESSION-1" && event != "session_created" {
					events <- event
				}
			})
			t.Cleanup(func() { _ = manager.Close() })
			injected := errors.New("private fixture device path and account")
			stream := &takeoverStream{fakeConnectedSession: newFakeConnectedSession("board"), receipt: make(chan ControlResult, 1)}
			if tc.name == "stream error" {
				stream.closeErr = injected
			}
			if err := manager.Register(stream); err != nil {
				t.Fatal(err)
			}
			a, err := New(Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			user := controlTestClient(t, a, "CL-human", "user")
			agent := controlTestWriter(t, a, "board")
			view, err := a.SessionControl(user, "board")
			if err != nil {
				t.Fatal(err)
			}
			active, err := a.BeginControl(agent, "board", controlProof(view))
			if err != nil {
				t.Fatal(err)
			}
			key := controlProof(active)
			writer := WithControlProof(agent, key)
			if _, err = a.WriteSession(writer, "board", session.WriteRequest{Actor: "agent", Data: []byte("original")}); err != nil {
				t.Fatal(err)
			}
			info := manager.ListInfo()[0]
			ref := info.Metadata.Reference
			release, started := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			// Binding invalidates an unbound writer grant. Install the release
			// fault only after takeover fences that grant, so this test exercises
			// the selected closer rather than racing a separate revocation.
			a.leases.mu.Lock()
			a.leases.controls.entries[ref].cancel = func(error) {
				switch tc.name {
				case "release error", "competing release", "deferred release":
					finish := func() error { close(started); <-release; return injected }
					err := manager.BindResource("board", info.Generation, "fixture", func() error {
						if tc.name == "deferred release" {
							return manager.DeferResourceRelease(ref, finish)
						}
						return finish()
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				if tc.name == "untracked removal" {
					removed, ok := manager.Remove(ref)
					if !ok {
						t.Fatal("lost original")
					}
					_ = removed.Close()
				} else if tc.name == "competing release" {
					removed, ok := manager.TakeRegistrationForClose("board", ref)
					if !ok {
						t.Fatal("lost close ownership")
					}
					go manager.CloseRemoved(removed, ref, "operator_release")
				}
			}
			a.leases.mu.Unlock()
			pending, err := a.TakeControl(user, ref, key)
			if err != nil || pending.Status != "stopping" || pending.Recovery != "pending" || pending.RetryAllowed {
				t.Fatal(pending, err)
			}
			switch tc.name {
			case "release error", "competing release", "deferred release":
				select {
				case <-started:
				case <-time.After(2 * time.Second):
					t.Fatal("release did not start")
				}
				next := newFakeConnectedSession("board")
				if err := manager.Register(next); err != nil {
					t.Fatal(err)
				}
				for deadline := time.Now().Add(2 * time.Second); ; {
					result, err := a.ControlOutcome(user, "board", key)
					if err == nil && result.Status == "stopping" && result.Recovery == "session_closing" {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal(result, err)
					}
					time.Sleep(time.Millisecond)
				}
				if _, err = a.WriteSession(writer, "board", session.WriteRequest{Actor: "agent", Data: []byte("replay")}); err == nil {
					t.Fatal("old proof admitted")
				}
				unblock()
			}
			result := waitControlOutcome(t, a, user, key)
			if result.Status != "failed" || result.Recovery != tc.recovery || result.RetryAllowed {
				t.Fatal(result)
			}
			duplicate, err := a.TakeControl(user, "board", key)
			if err != nil || result != duplicate {
				t.Fatal(duplicate, err)
			}
			receipt, err := a.ControlOutcome(agent, "board", key)
			if err != nil || receipt.Recovery != result.Recovery || receipt.RequestedBy != (session.ClientIdentity{}) {
				t.Fatal(receipt, err)
			}
			select {
			case event := <-stream.receipt:
				if event != result {
					t.Fatal(event, result)
				}
			case <-time.After(time.Second):
				t.Fatal("missing original stream receipt")
			}
			select {
			case event := <-events:
				if event != tc.event {
					t.Fatal(event, tc.event)
				}
			default:
				if tc.event != "" {
					t.Fatal("missing close event")
				}
			}
			if next, _, ok := manager.GetWithReference("board"); ok {
				if next.State() != session.StateOpen {
					t.Fatal("successor closed")
				}
				if _, err := a.AllowAI(user, "board", key); err == nil {
					t.Fatal("old receipt released successor control")
				}
			}
		})
	}
}
