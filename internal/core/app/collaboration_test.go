package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestCollaborationFencesFirstSubmissionAcrossIndependentAgentRequests(t *testing.T) {
	a, _, _ := instanceFixture(t)
	human := transferOperator(t.Context())
	if _, err := a.ManageMasterValve(human, "open"); err != nil {
		t.Fatal(err)
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	id, token, err := store.AddAgent("fixture", "bench")
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := a.manager.Reference("board")
	gen, _ := a.manager.RegistrationIdentity("board", ref)
	if err := store.SetWriteAllowed(id.ID, true); err != nil {
		t.Fatal(err)
	}
	auth := a.HostCredentials(store)
	for _, effect := range []string{"write", "exec"} {
		if err := a.SetTemporaryTerminalAccess(human, "board", gen, effect, id.ID, config.CredentialGenerationTag(token)); err != nil {
			t.Fatal(err)
		}
	}
	login := func(secret string) context.Context {
		t.Helper()
		ctx, finish, err := auth.Authenticate(t.Context(), secret)
		if err != nil || ctx == nil {
			t.Fatal("authenticate", err)
		}
		t.Cleanup(finish)
		return a.CaptureMasterValve(ctx)
	}
	match := func(ctx context.Context, effect string, allowed bool) context.Context {
		t.Helper()
		work, finish, err := a.guardCollaboration(ctx, ref, effect)
		if allowed {
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(finish)
		} else if !errors.Is(err, ErrCollaborationRequired) {
			t.Fatalf("unexpected admission for %s: %v", effect, err)
		}
		return work
	}
	old := login(token)
	q := CollaborationRequest{Action: "start", AgentID: id.ID, SessionID: "board", Registration: gen, Effects: []string{"terminal.exec"}, Duration: "manual"}
	if _, err := a.ManageCollaborations(old, store, q); err == nil {
		t.Fatal("Agent approved itself")
	}
	rows, err := a.ManageCollaborations(human, store, q)
	if err != nil || len(rows) != 1 || rows[0].Deadline != nil || rows[0].Registration != gen {
		t.Fatal(rows, err)
	}
	if _, err := a.ManageCollaborations(human, store, q); err == nil {
		t.Fatal("accepted overlapping approval")
	}
	match(old, "terminal.exec", false)
	first, second := login(token), login(token)
	w := match(first, "terminal.exec", true)
	match(second, "terminal.exec", true)
	match(second, "terminal.write", false)
	_, otherToken, err := store.AddAgent("fixture", "other")
	if err != nil {
		t.Fatal(err)
	}
	match(login(otherToken), "terminal.exec", false)
	action := func(verb, state string) {
		t.Helper()
		receipt, err := a.ManageCollaborations(human, store, CollaborationRequest{Action: verb, ID: rows[0].ID})
		if err != nil || len(receipt) != 1 || receipt[0].State != state {
			t.Fatal(verb, receipt, err)
		}
	}
	action("pause", "paused")
	select {
	case <-w.Done():
	case <-time.After(time.Second):
		t.Fatal("admitted work was not cancelled")
	}
	action("resume", "active")
	match(second, "terminal.exec", false)
	match(login(token), "terminal.exec", true)
	if _, err := auth.ManageAgent(human, AgentRequest{Action: "revoke_write", ID: id.ID}); err != nil {
		t.Fatal(err)
	}
	action("status", "ended")
	match(login(token), "terminal.exec", false)
}

func TestCollaborationDeadlinesAndValveReopen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, _ := instanceFixture(t)
		human := transferOperator(t.Context())
		agent := controlTestClient(t, a, fixtureWriterID, "agent")
		ref, _ := a.manager.Reference("board")
		gen, _ := a.manager.RegistrationIdentity("board", ref)
		tag := credentialGeneration(agent)
		if err := a.SetTemporaryTerminalAccess(human, "board", gen, "exec", fixtureWriterID, tag); err != nil {
			t.Fatal(err)
		}
		q := CollaborationRequest{AgentID: fixtureWriterID, SessionID: "board", Registration: gen, Effects: []string{"terminal.exec"}}
		if _, err := a.startCollaboration(human, q, tag); !errors.Is(err, ErrValveClosed) {
			t.Fatal("closed Host admitted approval", err)
		}
		for _, tc := range []struct {
			mode     string
			duration time.Duration
		}{{"fixed", time.Hour}, {"72h", 72 * time.Hour}} {
			if _, err := a.ManageMasterValve(human, "open"); err != nil {
				t.Fatal(err)
			}
			q.Duration = tc.mode
			rows, err := a.startCollaboration(human, q, tag)
			if err != nil || rows[0].Deadline == nil || rows[0].Deadline.Sub(rows[0].Started) != tc.duration {
				t.Fatal(rows, err)
			}
			old := a.CaptureMasterValve(agent)
			work, finish, err := a.guardCollaboration(old, ref, "terminal.exec")
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(tc.duration)
			synctest.Wait()
			if work.Err() == nil {
				t.Fatal("deadline left work live")
			}
			finish()
			if _, _, err := a.guardCollaboration(old, ref, "terminal.exec"); !errors.Is(err, ErrCollaborationRequired) {
				t.Fatal("expired request", err)
			}
			if _, err := a.ManageMasterValve(human, "close"); err != nil {
				t.Fatal(err)
			}
			if _, err := a.ManageMasterValve(human, "open"); err != nil {
				t.Fatal(err)
			}
			state, err := a.ManageCollaborations(human, config.ClientStore{}, CollaborationRequest{Action: "status", ID: rows[0].ID})
			if err != nil || state[0].State != "ended" {
				t.Fatal("reopened an expired approval", state, err)
			}
		}
	})
}

func TestCollaborationOnUnmappedTerminalEndsAtChannelClosure(t *testing.T) {
	a, _, _ := instanceFixture(t)
	human := transferOperator(t.Context())
	agent := controlTestWriter(t, a, "board")
	ref, _ := a.manager.Reference("board")
	if key := a.connectionFor(ref); key.Endpoint != "" {
		t.Fatal("fixture unexpectedly has a verified endpoint", key)
	}
	catalog := config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	saved, err := catalog.Create(human, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, closed := range []bool{true, false} {
		if err := a.publishChannelValve(human, saved, closed); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := a.guardCollaboration(a.CaptureMasterValve(agent), ref, "terminal.write"); !errors.Is(err, ErrCollaborationRequired) {
		t.Fatal("reopening admitted the original unmapped approval", err)
	}
	rows, err := a.ManageCollaborations(human, config.ClientStore{}, CollaborationRequest{Action: "list"})
	if err != nil || len(rows) != 1 || rows[0].State != "ended" {
		t.Fatal(rows, err)
	}
}
