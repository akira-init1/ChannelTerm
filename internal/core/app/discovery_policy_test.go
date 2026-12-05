package app

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestDiscoveryPolicyRejectsChangedSubjectAndConcurrentGrant(t *testing.T) {
	dir := t.TempDir()
	store := config.ClientStore{Path: filepath.Join(dir, "clients.json")}
	catalog := config.ChannelCatalog{Path: filepath.Join(dir, "channels.json")}
	a := &Application{catalog: catalog, logins: channelLogins{clients: store}}
	agent, token, err := store.AddAgent("test", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := catalog.Create(t.Context(), "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := transferOperator(t.Context())
	q := DiscoveryPolicyRequest{Channel: saved, AgentID: agent.ID, Generation: config.CredentialGenerationTag(token)}
	if _, err := a.ManageDiscoveryPolicy(t.Context(), q); err == nil {
		t.Fatal("anonymous catalog inspection")
	}
	if state, err := a.ManageDiscoveryPolicy(ctx, q); err != nil || state {
		t.Fatal(state, err)
	}
	q.Previous, q.Visible = new(false), new(true)
	if state, err := a.ManageDiscoveryPolicy(ctx, q); err != nil || !state {
		t.Fatal(state, err)
	}
	if _, err := a.ManageDiscoveryPolicy(ctx, q); !errors.Is(err, config.ErrRevisionConflict) {
		t.Fatal("accepted stale review", err)
	}
	if _, _, err := store.RotateAgent(agent.ID); err != nil {
		t.Fatal(err)
	}
	q.Previous, q.Visible = new(true), new(false)
	if _, err := a.ManageDiscoveryPolicy(ctx, q); err == nil {
		t.Fatal("accepted retired issuance")
	}
}
