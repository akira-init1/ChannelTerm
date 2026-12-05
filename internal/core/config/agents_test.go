package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoringOrdinaryRegistrationsCannotAuthenticateRetiredAgent(t *testing.T) {
	store := ClientStore{Path: filepath.Join(t.TempDir(), "auth", "clients.json")}
	agent, token, err := store.AddAgent("fixture", "bench")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RotateAgent(agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Authenticate(token); err != nil || ok {
		t.Fatal("restored retired credential", ok, err)
	}
}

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
	if _, retired, err := store.RotateAgent(manager.ID); err != ErrAgentNotFound || retired != "" {
		t.Fatal("rotated management credential", err)
	}
	if err := store.RenameAgent(first.ID, "New name"); err != nil {
		t.Fatal(err)
	}
	current, retired, err := store.RotateAgent(first.ID)
	if err != nil || retired != CredentialGenerationTag(old) {
		t.Fatal("rotation did not identify the original issuance", err)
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
	if retired, err := reopened.RevokeAgent(first.ID); err != nil || retired != CredentialGenerationTag(current) {
		t.Fatal("revocation did not identify the replacement issuance", err)
	}
	if retired, err := reopened.RevokeAgent(first.ID); err != nil || retired != "" {
		t.Fatal("repeated revocation reported another retirement", err)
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
	if _, err := store.RevokeAgent(second.ID); err != nil {
		t.Fatal(err)
	}
	agents, err := store.Agents()
	if err != nil || len(agents) != 2 || agents[0].Status != "revoked" || agents[1].Status != "revoked" {
		t.Fatal("revoked metadata missing", err)
	}
	if retired, err := store.RemoveAgent(first.ID); err != nil || retired != "" {
		t.Fatal("removal of revoked identity reported a retirement", err)
	}
	data, err := os.ReadFile(store.Path)
	if err != nil || strings.Contains(string(data), current) || strings.Contains(string(data), other) {
		t.Fatal("plaintext stored", err)
	}
}

func TestConcurrentRotationsReportEveryRetiredIssuanceExactlyOnce(t *testing.T) {
	store := ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, original, err := store.AddAgent("private", "Shared registration")
	if err != nil {
		t.Fatal(err)
	}
	type rotation struct {
		token, retired string
		err            error
	}
	const count = 6
	start := make(chan struct{})
	results := make(chan rotation, count)
	for range count {
		go func() {
			<-start
			another := ClientStore{Path: store.Path}
			token, retired, err := another.RotateAgent(agent.ID)
			results <- rotation{token, retired, err}
		}()
	}
	close(start)
	issued := map[string]bool{CredentialGenerationTag(original): true}
	retirements := make(map[string]bool)
	for range count {
		r := <-results
		if r.err != nil || !ValidCredentialGeneration(r.retired) || retirements[r.retired] {
			t.Fatal("missing or duplicate retirement", r.err)
		}
		retirements[r.retired] = true
		issued[CredentialGenerationTag(r.token)] = true
	}
	last, err := store.GrantReference(agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := store.RemoveAgent(agent.ID)
	if err != nil || deleted != last || retirements[last] {
		t.Fatal("deletion did not retire the sole surviving issuance", err)
	}
	retirements[deleted] = true
	for generation := range issued {
		if !retirements[generation] {
			t.Fatal("issued credential missing from retirement history")
		}
	}
	if retired, err := store.RemoveAgent(agent.ID); err != ErrAgentNotFound || retired != "" {
		t.Fatal("failed removal reported a retirement", err)
	}
}
