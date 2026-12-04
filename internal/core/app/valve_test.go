package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestMasterValveFencesOriginalWorkAndPreservesHumanAccess(t *testing.T) {
	a := &Application{}
	agent := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "fixture", Kind: "agent"}), ClientAccess{Write: true})
	human := transferOperator(t.Context())
	if _, err := a.ManageMasterValve(agent, "open"); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal(err)
	}
	beforeOpen := a.CaptureMasterValve(agent)
	for _, ctx := range []context.Context{agent, WithStdioObserver(t.Context())} {
		if _, _, err := a.GuardMasterValve(ctx); !errors.Is(err, ErrValveClosed) {
			t.Fatalf("initial admission: %v", err)
		}
	}
	manage := func(action string, want bool) {
		t.Helper()
		state, err := a.ManageMasterValve(human, action)
		if err != nil || state.Open != want {
			t.Fatalf("%s: %+v %v", action, state, err)
		}
	}
	manage("open", true)
	if _, _, err := a.GuardMasterValve(beforeOpen); !errors.Is(err, ErrValveClosed) {
		t.Fatalf("late arrival: %v", err)
	}
	original, release, err := a.GuardMasterValve(agent)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	manage("open", true)
	if err := CheckClientAccess(original, ClientWrite); err != nil {
		t.Fatal(err)
	}
	manage("close", false)
	manage("open", true)
	if err := CheckClientAccess(original, ClientRead); !errors.Is(err, ErrValveClosed) {
		t.Fatalf("revived read: %v", err)
	}
	select {
	case <-original.Done():
	case <-time.After(time.Second):
		t.Fatal("old operation not cancelled")
	}
	manage("close", false)
	if _, done, err := a.GuardMasterValve(human); err != nil {
		t.Fatal(err)
	} else {
		done()
	}
	other := &Application{}
	if state, _ := other.ManageMasterValve(human, "status"); state.Open {
		t.Fatal("successor inherited open state")
	}
}

func TestMasterValveCancelsRetainedWorkerAfterRequestEnds(t *testing.T) {
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	_, token, err := store.AddAgent("test", "worker fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHostCredentials(store)
	ctx, endRequest, err := h.Authenticate(t.Context(), token)
	if err != nil || ctx == nil {
		t.Fatal("authentication failed", err)
	}
	a := &Application{}
	human := transferOperator(t.Context())
	if _, err := a.ManageMasterValve(human, "open"); err != nil {
		t.Fatal(err)
	}
	ctx, finish, err := a.GuardMasterValve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	worker, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	use, err := requestCredentialUse(ctx).retain(cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer use.finish()
	finish()
	endRequest()
	if worker.Err() != nil || use.accessDenied() {
		t.Fatal("request end cancelled the retained worker")
	}
	if _, err := a.ManageMasterValve(human, "close"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ManageMasterValve(human, "open"); err != nil {
		t.Fatal(err)
	}
	if !use.accessDenied() {
		t.Fatal("old worker regained access")
	}
	select {
	case <-worker.Done():
		if !errors.Is(context.Cause(worker), ErrValveClosed) {
			t.Fatal(context.Cause(worker))
		}
	case <-time.After(time.Second):
		t.Fatal("missing worker cancellation")
	}
}
