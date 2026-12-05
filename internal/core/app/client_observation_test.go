package app

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func waitObservationCleanup(t *testing.T, use InstanceUse) {
	t.Helper()
	select {
	case <-use.observation.done:
	case <-time.After(3 * time.Second):
		t.Fatal("guarded observation did not release its credential")
	}
}

func TestExplicitObservationsRequireContinuousReadPermission(t *testing.T) {
	a, base, now := idleFixture(t)
	base = grantFixtureRead(t, a, base, "other")
	_, proof := registerInstance(t, a, base)
	add := func(key, target, kind string) InstanceUse {
		t.Helper()
		use, err := a.SetClientUse(base, proof, key, target, kind)
		if err != nil {
			t.Fatal(err)
		}
		return use
	}
	for _, kind := range []string{"observe", "monitor"} {
		if _, err := a.SetClientUse(base, proof, kind, "board", kind); !errors.Is(err, ErrClientPermissionDenied) {
			t.Fatalf("unauthorized %s: %v", kind, err)
		}
	}
	other := add("other", "other", "observe")
	grantFixtureRead(t, a, base, "board")
	old := add("panel", "board", "monitor")
	if retry := add("panel", "board", "monitor"); retry.ID != old.ID {
		t.Fatal("retry created a second live use")
	}
	generation, _ := a.manager.RegistrationIdentity("board", old.reference)
	revoke := func() {
		t.Helper()
		if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), "board", generation, "read", ClientIdentityFromContext(base).ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	revoke()
	grantFixtureRead(t, a, base, "board")
	fresh := add("panel", "board", "monitor")
	if fresh.ID == old.ID || old.observation.valid() {
		t.Fatal("regrant revived an old monitor")
	}
	waitObservationCleanup(t, old)
	snapshot, err := a.RenewClientInstance(base, proof)
	if err != nil || len(snapshot.Uses) != 2 || !other.observation.valid() || !fresh.observation.valid() {
		t.Fatal("wrong uses after regrant", snapshot, err)
	}
	revoke()
	// Delegation metadata can exist independently of read permission. Neither
	// registering nor ending such a scope should extend the idle countdown.
	scope := add("workflow", "board", "operation")
	// Idle decisions must already exclude this use even if its cleanup
	// callback has not acquired the instance lock.
	a.leases.mu.Lock()
	a.instances.mu.Lock()
	reason := a.idleReasonLocked("board", fresh.reference, nil, *now)
	a.instances.mu.Unlock()
	a.leases.mu.Unlock()
	if reason != "idle" {
		t.Fatal("withdrawn monitor still counted", reason)
	}
	waitObservationCleanup(t, fresh)
	sweepIdle(t, a)
	*now = now.Add(a.idle.policy.SessionTimeout)
	if err := a.EndClientUse(base, proof, scope.ID); err != nil {
		t.Fatal(err)
	}
	add("next-workflow", "board", "operation")
	sweepIdle(t, a)
	if _, ok := a.manager.Get("board"); ok {
		t.Fatal("withdrawn monitor kept its Session open")
	}
	if _, ok := a.manager.Get("other"); !ok {
		t.Fatal("independent reader lost its Session")
	}
	if err := a.EndClientUse(base, proof, other.ID); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitObservationRetiresIndependentlyOfStartingRequest(t *testing.T) {
	a, independent, _ := instanceFixture(t)
	independent = grantFixtureRead(t, a, WithClientAccess(independent, ClientAccess{}), "board")
	_, otherProof := registerInstance(t, a, independent)
	other, err := a.SetClientUse(independent, otherProof, "peer", "board", "monitor")
	if err != nil {
		t.Fatal(err)
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	host := NewHostCredentials(store)
	agent, token, err := store.AddAgent("test", "reader")
	if err != nil {
		t.Fatal(err)
	}
	ctx, finish, err := host.Authenticate(t.Context(), token)
	if err != nil || ctx == nil {
		t.Fatal("fixture authentication", err)
	}
	ref, _ := a.manager.Reference("board")
	gen, _ := a.manager.RegistrationIdentity("board", ref)
	tag := credentialGeneration(ctx)
	if err := a.SetTemporaryTerminalAccess(transferOperator(t.Context()), "board", gen, "read", agent.ID, tag); err != nil {
		t.Fatal(err)
	}
	_, proof := registerInstance(t, a, ctx)
	view, err := a.SetClientUse(ctx, proof, "tab", ref, "observe")
	if err != nil {
		t.Fatal(err)
	}
	finish()
	if !view.observation.valid() {
		t.Fatal("finishing HTTP request cancelled independent observation")
	}
	if _, retired, err := store.RotateAgent(agent.ID); err != nil || retired != tag {
		t.Fatal(err)
	}
	status := host.retire(tag)
	if status.PendingUses != 1 || view.observation.valid() {
		t.Fatal("expected only the original observer at retirement", status)
	}
	waitObservationCleanup(t, view)
	if result := host.retire(tag); result.PendingUses != 0 {
		t.Fatal("retirement did not drain", result)
	}
	if !other.observation.valid() {
		t.Fatal("retiring one credential withdrew a different reader on the same board")
	}
	if err := a.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-other.observation.done:
	default:
		t.Fatal("Host shutdown returned before observation cleanup")
	}
}
