package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentCredentialLifecycleIsIndependent(t *testing.T) {
	store := ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	first, old, err := store.AddAgent("codex", "Codex Windows")
	if err != nil {
		t.Fatal(err)
	}
	second, other, err := store.AddAgent("codex", "Codex WSL")
	if err != nil || first.ID == second.ID || first.Type != second.Type || old == other || len(old) != 64 || first.CreatedAt == "" {
		t.Fatal("invalid independent registrations", err)
	}
	management, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	manager, ok, err := store.Authenticate(management)
	if err != nil || !ok {
		t.Fatal("management unavailable", err)
	}
	if _, err := store.RotateAgent(manager.ID); err != ErrAgentNotFound {
		t.Fatal("rotated management credential", err)
	}
	if err := store.RenameAgent(first.ID, "New name"); err != nil {
		t.Fatal(err)
	}
	current, err := store.RotateAgent(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	reopened := ClientStore{Path: store.Path}
	if ref, err := reopened.GrantReference(first.ID); err != nil || ref != CredentialGenerationTag(current) || ref == CredentialGenerationTag(old) {
		t.Fatal("grant reference did not follow credential rotation", err)
	}
	if _, ok, err := reopened.Authenticate(old); err != nil || ok {
		t.Fatal("accepted old credential", err)
	}
	if c, ok, err := reopened.Authenticate(current); err != nil || !ok || c.ID != first.ID || c.Name != "New name" {
		t.Fatal("identity changed on rotation", err)
	}
	if err := reopened.RevokeAgent(first.ID); err != nil {
		t.Fatal(err)
	}
	if ref, err := reopened.GrantReference(first.ID); err == nil || ref != "" {
		t.Fatal("revoked credential still had a grant reference")
	}
	if _, ok, err := store.Authenticate(current); err != nil || ok {
		t.Fatal("revoked credential accepted", err)
	}
	if c, ok, err := store.Authenticate(other); err != nil || !ok || c.ID != second.ID {
		t.Fatal("revocation affected another agent", err)
	}
	if err := store.RevokeAgent(second.ID); err != nil {
		t.Fatal(err)
	}
	agents, err := store.Agents()
	if err != nil || len(agents) != 2 || agents[0].Status != "revoked" || agents[1].Status != "revoked" {
		t.Fatal("revoked metadata missing", err)
	}
	if err := store.RemoveAgent(first.ID); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.Path)
	if err != nil || strings.Contains(string(data), current) || strings.Contains(string(data), other) {
		t.Fatal("plaintext stored", err)
	}
}
