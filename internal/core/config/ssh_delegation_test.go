package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersistentLoginRetirementSurvivesRegistryRestore(t *testing.T) {
	for _, action := range []string{"rotate", "revoke", "remove-agent", "remove-client"} {
		t.Run(action, func(t *testing.T) {
			store := ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
			agent, token, err := store.AddAgent("fixture", "automation")
			if err != nil {
				t.Fatal(err)
			}
			tag := CredentialGenerationTag(token)
			channel := "CH-" + strings.Repeat("1", 32)
			grant := SSHLoginGrant{Endpoint: "fixture@target.test", Port: 22, HostKey: "SHA256:" + strings.Repeat("A", 43),
				ClientKey: "SHA256:" + strings.Repeat("A", 43), PrivateKey: filepath.Join(t.TempDir(), "key"), KnownHosts: filepath.Join(t.TempDir(), "trust")}
			if err := store.SetLoginDelegation(t.Context(), agent.ID, tag, channel, &grant); err != nil {
				t.Fatal(err)
			}
			business := SSHBusinessPolicy{ExecutorID: "H-fixture", ChannelID: channel, AgentID: agent.ID, Generation: tag,
				Grant: &SSHBusinessGrant{Endpoint: grant.Endpoint, Port: grant.Port, HostKey: grant.HostKey, Read: true}}
			if err := store.SetBusinessDelegation(t.Context(), business); err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(store.Path)
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "rotate":
				var fresh string
				fresh, _, err = store.RotateAgent(agent.ID)
				if err == nil {
					if grants, readErr := store.LoginDelegations(t.Context(), agent.ID, CredentialGenerationTag(fresh)); readErr != nil || len(grants.Grants) != 0 || len(grants.Business) != 0 {
						t.Fatal("new issuance inherited the login", readErr)
					}
				}
			case "revoke":
				_, err = store.RevokeAgent(agent.ID)
			case "remove-agent":
				_, err = store.RemoveAgent(agent.ID)
			case "remove-client":
				err = store.Remove(agent.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(store.Path, original, 0600); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := store.Authenticate(token); err != nil || ok {
				t.Fatal("old registry restored retired authentication", err)
			}
			if _, err := store.LoginDelegations(t.Context(), agent.ID, tag); !errors.Is(err, ErrAgentNotFound) {
				t.Fatal("restored issuance admitted to protected authority", err)
			}
			if grants, err := store.readDelegations(tag); err != nil || len(grants.Grants) != 0 || len(grants.Business) != 0 {
				t.Fatal("old registry restored a retired login", err)
			}
		})
	}
}
