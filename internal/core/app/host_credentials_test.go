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
		if err := a.SetTemporaryReader(transferOperator(t.Context()), "board", gen, agent.ID, config.CredentialGenerationTag(token)); err != nil {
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
