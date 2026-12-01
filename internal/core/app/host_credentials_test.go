package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestRetirementFencesCopiedTerminalOutputAndPreservesOtherReaders(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	terminal := bufferedPolicyRead{newFakeConnectedSession("board"), make(chan struct{}), make(chan struct{})}
	if err := terminal.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	host := NewHostCredentials(store)
	register := func(name string) (string, context.Context, func()) {
		t.Helper()
		agent, token, err := store.AddAgent("test", name)
		if err != nil {
			t.Fatal(err)
		}
		ctx, finish, err := host.Authenticate(t.Context(), token)
		if err != nil || ctx == nil {
			t.Fatal("test authentication failed", err)
		}
		ref, _ := manager.Reference("board")
		gen, _ := manager.RegistrationIdentity("board", ref)
		if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), "board", gen, "read", agent.ID, config.CredentialGenerationTag(token)); err != nil {
			t.Fatal(err)
		}
		return agent.ID, ctx, finish
	}
	id, reader, finish := register("current")
	defer finish()
	_, other, releaseOther := register("other")
	defer releaseOther()
	wait, stop := context.WithTimeout(reader, 4*time.Second)
	defer stop()
	type result struct {
		chunk session.OutputChunk
		err   error
	}
	done := make(chan result, 1)
	go func() {
		var cursor session.OutputCursor
		chunk, err := a.ReadSession(wait, "board", &cursor, 100)
		done <- result{chunk, err}
	}()
	select {
	case <-terminal.started:
	case <-wait.Done():
		t.Fatal("read did not start")
	}
	unblock := sync.OnceFunc(func() { close(terminal.release) })
	defer unblock()
	retired, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "revoke", ID: id})
	if err != nil {
		t.Fatal(err)
	}
	q := AgentRequest{Action: "enforce_retirement", Generation: retired.RegistrationChange.RetiredGeneration}
	if _, err := host.ManageAgent(other, q); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("Agent enforced retirement", err)
	}
	if rows, err := a.VisibleSessions(other); err != nil || len(rows) != 1 || other.Err() != nil {
		t.Fatal("unrelated reader interrupted", err)
	}
	unblock()
	got := <-done
	if !errors.Is(got.err, ErrClientPermissionDenied) || len(got.chunk.Data) != 0 || got.chunk.Next != 0 {
		t.Fatal("retired observer received data", got.err)
	}
	if _, _, err := a.guardConnection(context.WithoutCancel(reader), a.connectionFor("board")); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("late worker used a retired request", err)
	}
	finish()
	r, err := host.ManageAgent(transferOperator(t.Context()), q)
	if err != nil || r.HostRetirement.PendingUses != 0 {
		t.Fatal("finished reader still pending", err)
	}
	if err := os.WriteFile(store.Path, []byte("bad snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err := host.ManageAgent(transferOperator(t.Context()), q); err == nil || r.HostRetirement != nil {
		t.Fatal("corrupt store acknowledged retirement")
	}
}

func TestCredentialAdmissionRacingRetirement(t *testing.T) {
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, token, err := store.AddAgent("test", "Racing reader")
	if err != nil {
		t.Fatal(err)
	}
	host := NewHostCredentials(store)
	start, published := make(chan struct{}), make(chan struct{})
	const readers = 24
	var work sync.WaitGroup
	for range readers {
		work.Go(func() {
			<-start
			accepted, release, err := host.Authenticate(t.Context(), token)
			if err != nil {
				t.Errorf("authenticate: %v", err)
				return
			}
			if accepted == nil {
				return
			}
			defer release()
			<-published
			if !errors.Is(CheckClientAccess(context.WithoutCancel(accepted), ClientRead), ErrClientPermissionDenied) {
				t.Error("old request admitted after retirement was published")
			}
		})
	}
	close(start)
	rotation, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "rotate", ID: agent.ID})
	close(published)
	work.Wait()
	if err != nil {
		t.Fatal(err)
	}
	replacement, finish, err := host.Authenticate(t.Context(), rotation.Token)
	if err != nil || replacement == nil {
		t.Fatal("rotation did not admit replacement", err)
	}
	defer finish()
	r, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "enforce_retirement", Generation: config.CredentialGenerationTag(token)})
	if err != nil || r.HostRetirement.PendingUses != 0 || CheckClientAccess(replacement, ClientRead) != nil {
		t.Fatal("old generation affected successor or left an admission", err)
	}
}

func credentialTestWriter(t *testing.T, a *Application, target string) (*HostCredentials, context.Context, func(), string) {
	t.Helper()
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, token, err := store.AddAgent("fixture", "Writer")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAllowed(agent.ID, true); err != nil {
		t.Fatal(err)
	}
	host := NewHostCredentials(store)
	ctx, finishRequest, err := host.Authenticate(t.Context(), token)
	if err != nil || ctx == nil {
		t.Fatal("authentication failed", err)
	}
	t.Cleanup(finishRequest)
	_, proof, err := a.RegisterClientInstance(ctx, InstanceRegistration{Name: "fixture", Entry: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = a.BindClientInstance(WithInstanceProof(ctx, proof), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	ctx = ExternalControl(ctx)
	grantFixtureWriter(t, a, ctx, target)
	idle, err := a.SessionControl(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginControl(ctx, target, controlProof(idle))
	if err != nil {
		t.Fatal(err)
	}
	return host, WithControlProof(ctx, controlProof(active)), finishRequest, agent.ID
}

func TestCredentialRetirementFencesStandaloneControl(t *testing.T) {
	for _, wrote := range []bool{false, true} {
		name := "unused"
		if wrote {
			name = "after partial line"
		}
		t.Run(name, func(t *testing.T) {
			a, s := newSerialTestApplication(t)
			host, writer, finish, id := credentialTestWriter(t, a, s.ID())
			p := writer.Value(controlProofKey{}).(ControlProof)
			if wrote {
				if _, err := a.WriteSession(writer, s.ID(), session.WriteRequest{Actor: session.ActorAgent, Data: []byte("partial")}); err != nil {
					t.Fatal(err)
				}
			}
			finish()
			change, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "rotate", ID: id})
			if err != nil {
				t.Fatal(err)
			}
			admin := WithLocalOperator(t.Context())
			if wrote {
				deadline := time.Now().Add(2 * time.Second)
				for {
					result, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "enforce_retirement", Generation: change.RegistrationChange.RetiredGeneration})
					if err != nil {
						t.Fatal(err)
					}
					if s.State() == session.StateClosed && result.HostRetirement.PendingUses == 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("retired standalone writer left a partial command on the registered stream")
					}
					time.Sleep(time.Millisecond)
				}
			} else {
				status, err := a.SessionControl(admin, s.ID())
				if err != nil || status.State != "idle" || status.Version == p.Version || status.AIPaused {
					t.Fatal("unused control still held after rotation", status.State, err)
				}
			}
			status, err := host.ManageAgent(transferOperator(t.Context()), AgentRequest{Action: "enforce_retirement", Generation: change.RegistrationChange.RetiredGeneration})
			if err != nil || status.HostRetirement.PendingUses != 0 {
				t.Fatal("completed control still counted after rotation", err)
			}
		})
	}
}

func TestRetirementInterruptsSingleControlWriteOnOriginalRegistration(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	writer := newBlockingWriteSession("board")
	if err := writer.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	held := &idleBlockingClose{Session: writer, started: make(chan struct{}), release: make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(held.release) })
	defer unblock()
	if err := manager.Register(held); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	host, ctx, finish, id := credentialTestWriter(t, a, writer.ID())
	initial := ctx.Value(controlProofKey{}).(ControlProof)
	idle, err := a.EndControl(ctx, writer.ID(), initial)
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.BeginOperationControl(ctx, writer.ID(), controlProof(idle))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := a.WriteSession(WithControlProof(ctx, controlProof(active)), writer.ID(), session.WriteRequest{Actor: session.ActorAgent, Data: []byte("partial")})
		finish()
		done <- err
	}()
	select {
	case <-writer.writeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("single-operation write was never admitted")
	}
	admin := transferOperator(t.Context())
	change, err := host.ManageAgent(admin, AgentRequest{Action: "revoke", ID: id})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-held.started:
	case <-time.After(3 * time.Second):
		t.Fatal("scope retirement waited for the blocked write")
	}
	query := AgentRequest{Action: "enforce_retirement", Generation: change.RegistrationChange.RetiredGeneration}
	pending, err := host.ManageAgent(admin, query)
	if err != nil || pending.HostRetirement.PendingUses != 2 {
		t.Fatal("expected the blocked request and its original control scope", err)
	}
	next := newFakeConnectedSession(writer.ID())
	if err := next.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(next); err != nil {
		t.Fatal(err)
	}
	operator := WithLocalOperator(t.Context())
	fresh, err := a.SessionControl(operator, next.ID())
	if err != nil || fresh.State != "idle" || fresh.Version == active.Version {
		t.Fatal("new registration inherited retired control", err)
	}
	unblock()
	select {
	case err := <-done:
		if !errors.Is(err, session.ErrNotOpen) {
			t.Fatalf("interrupted write returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked write survived physical close")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		result, err := host.ManageAgent(admin, query)
		if err != nil {
			t.Fatal(err)
		}
		if result.HostRetirement.PendingUses == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("original scope survived physical cleanup")
		}
		time.Sleep(time.Millisecond)
	}
	after, err := a.SessionControl(operator, next.ID())
	if err != nil || after.Version != fresh.Version || next.State() != session.StateOpen {
		t.Fatal("old closer changed replacement control", err)
	}
}

func TestCompletedControlDoesNotRetainItsCredential(t *testing.T) {
	for _, mode := range []string{"end", "single write"} {
		t.Run(mode, func(t *testing.T) {
			a, s := newSerialTestApplication(t)
			host, ctx, finish, id := credentialTestWriter(t, a, s.ID())
			active := ctx.Value(controlProofKey{}).(ControlProof)
			idle, err := a.EndControl(ctx, s.ID(), active)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "single write" {
				scope, err := a.BeginOperationControl(ctx, s.ID(), controlProof(idle))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := a.WriteSession(WithControlProof(ctx, controlProof(scope)), s.ID(), session.WriteRequest{Actor: session.ActorAgent, Data: []byte("input")}); err != nil {
					t.Fatal(err)
				}
			}
			finish()
			admin := transferOperator(t.Context())
			before, err := a.SessionControl(admin, s.ID())
			if err != nil || before.State != "idle" {
				t.Fatal("completed scope still active", err)
			}
			change, err := host.ManageAgent(admin, AgentRequest{Action: "revoke", ID: id})
			if err != nil {
				t.Fatal(err)
			}
			retired, err := host.ManageAgent(admin, AgentRequest{Action: "enforce_retirement", Generation: change.RegistrationChange.RetiredGeneration})
			if err != nil || retired.HostRetirement.PendingUses != 0 {
				t.Fatal("completed scope retained the credential", err)
			}
			after, err := a.SessionControl(admin, s.ID())
			if err != nil || after.Version != before.Version || s.State() != session.StateOpen {
				t.Fatal("retirement changed a completed scope", err)
			}
		})
	}
}

func TestExpiredControlHonorsAlreadyPublishedRetirement(t *testing.T) {
	a, s := newSerialTestApplication(t)
	host, writer, finish, _ := credentialTestWriter(t, a, s.ID())
	proof := writer.Value(controlProofKey{}).(ControlProof)
	ref, _ := a.manager.Reference(s.ID())
	finish()
	a.leases.mu.Lock()
	r := a.leases.controls.entries[ref]
	r.view.ExpiresAt = time.Now().Add(-time.Second)
	// Model publication under the credential lock before either callback gets
	// the control lock. The expiry callback wins the race to run.
	host.mu.Lock()
	r.credential.retired = true
	host.mu.Unlock()
	a.leases.mu.Unlock()
	a.expireControl(r, proof.Version, proof.OperationID)
	fresh, err := a.SessionControl(WithLocalOperator(t.Context()), s.ID())
	if err != nil || fresh.State != "idle" || fresh.AIPaused || fresh.Version == proof.Version {
		t.Fatal("TTL closed an untouched retired scope", err)
	}
}
