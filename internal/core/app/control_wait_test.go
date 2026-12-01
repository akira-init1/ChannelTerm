package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// Exercise both sides of the handback race using the runtime's virtual clock.
func TestInterruptedTaskWaitDeadlineAndEarlyReturn(t *testing.T) {
	for _, mode := range []string{"early", "timeout", "disconnect", "exit"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, _, _ := instanceFixture(t)
				user := controlTestClient(t, a, "CL-operator", "user")
				agent := controlTestWriter(t, a, "board")
				idle, _ := a.SessionControl(user, "board")
				active, e := a.BeginControl(agent, "board", controlProof(idle))
				if e != nil {
					t.Fatal(e)
				}
				start := time.Now()
				_, e = a.TakeControl(user, "board", controlProof(active))
				if e != nil {
					t.Fatal(e)
				}
				synctest.Wait()
				human, _ := a.SessionControl(user, "board")
				if mode == "early" {
					if _, e := a.AllowAI(user, "board", controlProof(human)); e != nil {
						t.Fatal(e)
					}
				}
				ctx, cancel := context.WithCancel(agent)
				defer cancel()
				type result struct {
					notice WaitNotice
					err    error
				}
				done := make(chan result, 1)
				go func() { n, err := a.WaitForHuman(ctx, "board", controlProof(active)); done <- result{n, err} }()
				synctest.Wait()
				switch mode {
				case "early":
					r := <-done
					if r.err != nil || r.notice.Status != "allowed" || r.notice.RetryAllowed {
						t.Fatal(r)
					}
					if _, err := a.WaitForHuman(ctx, "board", controlProof(active)); !errors.Is(err, ErrControlStale) {
						t.Fatal(err)
					}
				case "timeout":
					time.Sleep(180 * time.Second)
					r := <-done
					if r.err != nil || r.notice.Deadline.Sub(start) != 180*time.Second || r.notice.Status != "timed_out" || !r.notice.WriteForbidden {
						t.Fatal(r)
					}
				case "disconnect":
					cancel()
					if r := <-done; !errors.Is(r.err, context.Canceled) {
						t.Fatal(r)
					}
				case "exit":
					proof := agent.Value(instanceProofKey{}).(InstanceProof)
					if err := a.EndClientInstance(agent, proof); err != nil {
						t.Fatal(err)
					}
					time.Sleep(time.Second)
					if r := <-done; !errors.Is(r.err, ErrClientInstance) {
						t.Fatal(r)
					}
				}
				status, _ := a.SessionControl(user, "board")
				if status.Waiting || (mode != "early" && !status.AIPaused) {
					t.Fatal(status)
				}
			})
		})
	}
}

func TestSavedPolicyPrecedesSessionPublicationAndSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	manager := session.NewManager()
	defer manager.Close()
	a, err := New(Dependencies{Manager: manager, ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	user := controlTestClient(t, a, "CL-operator", "user")
	if err := a.SetSavedConnectionPolicy(user, "ssh", "dev@build:22", true); err != nil {
		t.Fatal(err)
	}
	file, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	manager = session.NewManager()
	defer manager.Close()
	restarted, err := New(Dependencies{Manager: manager, ConfigPath: path, ManualOnly: file.ManualOnly})
	if err != nil {
		t.Fatal(err)
	}
	agent := controlTestClient(t, restarted, "CL-agent", "agent")
	for _, id := range []string{"first", "second"} {
		terminal := newFakeConnectedSession(id)
		if err := terminal.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		meta := session.SessionMetadata{Transport: "ssh", Endpoint: "dev@build:22", Label: id}
		_, created, err := manager.Open(context.Background(), meta, meta.Endpoint, true, func(context.Context) (session.Session, error) { return terminal, nil }, nil)
		if !created || err != nil {
			t.Fatal(err)
		}
		if _, _, err := restarted.GuardSessionCall(agent, id); !errors.Is(err, ErrManualOnly) {
			t.Fatal(id, err)
		}
	}
}

func TestGuardedManualPolicyStopsOnlyRegistrationsOnConfirmedEndpoint(t *testing.T) {
	m := session.NewManager()
	defer m.Close()
	a, err := New(Dependencies{Manager: m})
	if err != nil {
		t.Fatal(err)
	}
	user := controlTestClient(t, a, "CL-operator", "user")
	agent := controlTestClient(t, a, fixtureWriterID, "agent")
	for _, tc := range []struct{ id, endpoint string }{
		{"selected", "dev@board:22"}, {"sibling", "dev@board:22"}, {"unrelated", "dev@other:22"},
	} {
		term := newFakeConnectedSession(tc.id)
		if err := term.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		_, created, err := m.Open(t.Context(), session.SessionMetadata{Transport: "ssh", Endpoint: tc.endpoint}, tc.endpoint, true,
			func(context.Context) (session.Session, error) { return term, nil }, nil)
		if err != nil || !created {
			t.Fatal(tc, err)
		}
		if tc.id != "selected" {
			grantFixtureWriter(t, a, agent, tc.id)
			idle, err := a.SessionControl(agent, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.BeginControl(agent, tc.id, controlProof(idle)); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx, finish, err := a.GuardSessionCall(user, "selected")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	selected, err := a.SessionControl(ctx, "selected")
	if err != nil {
		t.Fatal(err)
	}
	proof := user.Value(instanceProofKey{}).(InstanceProof)
	use, err := a.SetClientUse(user, proof, "task", "selected", "operation")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := a.DelegateClientInstance(user, proof, use.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, childProof, err := a.RegisterClientInstance(user, InstanceRegistration{Name: "child", Entry: "cli", Delegation: ticket})
	if err != nil {
		t.Fatal(err)
	}
	child, err := a.BindClientInstance(WithInstanceProof(ctx, childProof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetManualOnly(child, "selected", controlProof(selected), true); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("delegate changed endpoint policy", err)
	}
	if _, err := a.SetManualOnly(ctx, "selected", controlProof(selected), true); err != nil {
		t.Fatal(err)
	}
	if s, err := a.SessionControl(user, "sibling"); !errors.Is(err, ErrSessionNotFound) && (err != nil || s.State == "active") {
		t.Fatal("original sibling operation retained control or failed lookup", s, err)
	}
	if s, err := a.SessionControl(user, "unrelated"); err != nil || s.State != "active" || s.AIPaused {
		t.Fatalf("unrelated endpoint changed: %+v, %v", s, err)
	}
}
