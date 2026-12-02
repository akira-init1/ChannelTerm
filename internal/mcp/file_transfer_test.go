package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
)

func TestFileTransferMCPTaskStatusSchemaAndExactRetry(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	policy := testProtocolFilePolicy("fixture", "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	root := t.TempDir()
	_, key := liveFixtureIdentity(t)
	trust := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(trust, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a := newManagedProfileTestApp(t, manager, config.FileTransfer{Root: root, SSH: map[string]config.FileTransferSSH{"fixture": {
		User: "fixture", Host: "127.0.0.1", PrivateKey: key, KnownHosts: trust,
	}}, ProfileGrants: map[string]config.ProfileFilePolicy{"fixture": policy}})
	defer a.CloseFileTransfers(context.Background())
	registry := tool.NewRegistry()
	all, err := terminal.NewTools(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range all {
		if err := registry.Register(item); err != nil {
			t.Fatal(err)
		}
	}
	client, closeClient := connectTestClient(t, registry)
	defer closeClient()
	args := map[string]any{"action": "start", "request_id": "same", "direction": "send", "transport": "sftp", "ssh_profile": "fixture", "sources": []string{"missing"}, "destination": "/out"}
	first := callTool(t, client, "file_transfer", args)
	if first.IsError {
		t.Fatal(resultText(t, first))
	}
	assertStructuredResultMatchesOutputSchema(t, "file_transfer", first)
	status := first.StructuredContent.(map[string]any)["status"].(map[string]any)
	id := status["transfer_id"].(string)
	again := callTool(t, client, "file_transfer", args)
	if again.IsError || again.StructuredContent.(map[string]any)["status"].(map[string]any)["transfer_id"] != id {
		t.Fatal("retry did not return same task")
	}
	final := callTool(t, client, "file_transfer", map[string]any{"action": "status", "transfer_id": id, "wait_ms": 1000})
	if final.IsError {
		t.Fatal(resultText(t, final))
	}
	assertStructuredResultMatchesOutputSchema(t, "file_transfer", final)
	status = final.StructuredContent.(map[string]any)["status"].(map[string]any)
	if status["state"] != "failed" || status["error"] == "" {
		t.Fatalf("missing-source result=%+v", status)
	}
	interrupted := callTool(t, client, "file_transfer", map[string]any{"action": "interrupt", "transfer_id": id})
	if interrupted.IsError {
		t.Fatal(resultText(t, interrupted))
	}
	public := interrupted.StructuredContent.(map[string]any)["transfer"].(map[string]any)
	if public["transfer_id"] != id || public["state"] != "failed" {
		t.Fatalf("late interruption changed task: %#v", public)
	}
	for _, key := range []string{"error", "resolved_path", "current_file", "ssh_profile"} {
		if _, ok := public[key]; ok {
			t.Fatalf("private %s exposed", key)
		}
	}

}

func testProtocolFilePolicy(user, pin string) config.ProfileFilePolicy {
	policy := config.ProfileFilePolicy{User: user, HostKey: pin}
	for _, protocol := range []string{"sftp", "scp"} {
		for _, direction := range []string{"send", "receive"} {
			policy.Allow = append(policy.Allow, config.FilePermission{ClientID: "CL-protocol-test", CredentialGeneration: config.CredentialGenerationTag("protocol-test-issuance"), Protocol: protocol, Direction: direction})
		}
	}
	return policy
}

func newManagedProfileTestApp(t *testing.T, manager *session.Manager, settings config.FileTransfer) *app.Application {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := config.Save(path, config.File{FileTransfer: settings}); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(app.Dependencies{Manager: manager, ConfigPath: path, FileTransfer: settings})
	if err != nil {
		t.Fatal(err)
	}
	operator := app.WithClientIdentity(t.Context(), session.ClientIdentity{Kind: "user", ID: "fixture-operator"})
	if err := a.ReloadFileTransferConfig(app.WithClientAccess(operator, app.ClientAccess{Manage: true})); err != nil {
		t.Fatal(err)
	}
	return a
}
