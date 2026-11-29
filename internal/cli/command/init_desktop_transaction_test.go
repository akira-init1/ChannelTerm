package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
)

func TestDesktopRepairUsesOnlySelectedIdentityReference(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	t.Setenv("PATH", t.TempDir())
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	agent, token, err := store.AddAgent("codex", "Test identity")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "config.toml")
	original := "[mcp_servers.channelterm]\nurl='old'\n[mcp_servers.other]\nurl='preserve'\n"
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	q := desktopInitRequest{Action: "preview", Product: "codex", Endpoint: "http://127.0.0.1:19991/mcp", Target: initmcp.RepairTarget{Scope: "user"}}
	invoke := func() desktopInitReply {
		var out bytes.Buffer
		data, _ := json.Marshal(q)
		if err := runDesktopInit(t.Context(), nil, bytes.NewReader(data), &out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), token) {
			t.Fatal("credential leaked")
		}
		var r desktopInitReply
		if json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatal("invalid reply")
		}
		return r
	}
	for _, action := range []string{"apply", "recover", "verify", "discover"} {
		q.Action = action
		q.FileFallback = true
		if invoke().OK {
			t.Fatalf("accepted old operation %s", action)
		}
	}
	q.Action = "preview"
	r := invoke()
	if !r.OK {
		t.Fatal(r.Code)
	}
	q.AgentID = agent.ID
	r = invoke()
	if !r.OK {
		t.Fatal(r.Code)
	}
	plan := r.Value.(map[string]any)["plan"].(map[string]any)
	if plan["legacy"] != true || plan["existing"] != false {
		t.Fatal("legacy collision not isolated")
	}
	q.Action = "apply"
	q.Fingerprint = plan["fingerprint"].(string)
	q.FileFallback = false
	if invoke().OK {
		t.Fatal("applied without confirmation")
	}
	q.FileFallback = true
	if r = invoke(); !r.OK {
		t.Fatal(r.Code)
	}
	data, _ := os.ReadFile(file)
	cfg := initmcp.ConfigurationFor(q.Endpoint, agent.ID)
	for _, item := range []string{"channelterm", "preserve", "old", cfg.Name, cfg.Variable} {
		if !strings.Contains(string(data), item) {
			t.Fatal("missing configuration field", item)
		}
	}
	if strings.Contains(string(data), token) {
		t.Fatal("credential persisted")
	}
	if r = invoke(); r.OK || r.Code != "configuration_changed" {
		t.Fatal("stale review accepted")
	}
	q.Action = "preview"
	q.Fingerprint = invoke().Value.(map[string]any)["plan"].(map[string]any)["fingerprint"].(string)
	q.Action = "apply"
	if r = invoke(); !r.OK || r.Value.(map[string]any)["state"] != "preserved" {
		t.Fatal("existing registration changed")
	}
	after, _ := os.ReadFile(store.Path)
	if !bytes.Equal(before, after) {
		t.Fatal("repair mutated credential store")
	}
}

func TestDesktopRepairRecoveryBoundToFileHostAndIdentity(t *testing.T) {
	for _, phase := range []string{"unused", "before", "after", "external", "legacy", "foreign-host", "foreign-agent", "foreign-file"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "target")
			c := desktopRepairCoordinator{journal: filepath.Join(root, "repair.json")}
			id := "CL-" + strings.Repeat("a", 32)
			endpoint := "http://127.0.0.1:1234/mcp"
			before, _ := initmcp.RepairFingerprint(file)
			if phase == "unused" {
				r, err := c.recover(t.Context(), file, endpoint, id)
				if err != nil || r.State != "none" {
					t.Fatal(r, err)
				}
				entries, _ := os.ReadDir(root)
				if len(entries) != 0 {
					t.Fatal("unused recovery mutated profile")
				}
				return
			}
			if err := os.WriteFile(file, []byte("published"), 0600); err != nil {
				t.Fatal(err)
			}
			after, _ := initmcp.RepairFingerprint(file)
			record := desktopRepairJournal{2, file, before, after, endpoint, id}
			switch phase {
			case "legacy":
				record.Version = 1
			case "foreign-host":
				record.Endpoint += "x"
			case "foreign-agent":
				record.AgentID += "x"
			case "foreign-file":
				record.Path += "x"
			case "before":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			case "external":
				if err := os.WriteFile(file, []byte("user edit"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeDesktopRepairJournal(c.journal, record); err != nil {
				t.Fatal(err)
			}
			fingerprint, _ := initmcp.RepairFingerprint(file)
			r, err := c.recover(t.Context(), file, endpoint, id)
			if phase == "after" || phase == "before" {
				want := "recovered_applied"
				if phase == "before" {
					want = "rolled_back"
				}
				if err != nil || r.State != want {
					t.Fatal(r, err)
				}
				if _, err := os.Stat(c.journal); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("journal not reconciled")
				}
			} else if err == nil || r.State != "recovery_required" {
				t.Fatal("unsafe recovery", r, err)
			} else if _, err := os.Stat(c.journal); err != nil {
				t.Fatal("lost recovery record")
			}
			actual, _ := initmcp.RepairFingerprint(file)
			if actual != fingerprint {
				t.Fatal("recovery rewrote target")
			}
		})
	}
}
