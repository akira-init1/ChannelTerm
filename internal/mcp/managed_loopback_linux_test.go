package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
	gossh "golang.org/x/crypto/ssh"
)

// TestManagedOpenSSHLoopback exercises the MCP and CLI against an explicitly
// supplied ephemeral loopback server running as the local test user. Both ends
// use separate temporary directories, so the verifier can read the actual files.
func TestManagedOpenSSHLoopback(t *testing.T) {
	fixture := os.Getenv("CHANNELTERM_TEST_MANAGED_LOOPBACK")
	if fixture == "" {
		t.Skip("requires isolated loopback SSH fixture")
	}
	var cfg struct {
		User, Host, Identity, Trust, CLI, Log string
		Port                                  int
		SCPOnly                               bool
	}
	b, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if !net.ParseIP(cfg.Host).IsLoopback() {
		t.Fatal("requires loopback fixture")
	}
	root, remote := t.TempDir(), t.TempDir()
	mgr := session.NewManager()
	defer mgr.Close()
	trust, err := os.ReadFile(cfg.Trust)
	if err != nil {
		t.Fatal(err)
	}
	_, _, key, _, _, err := gossh.ParseKnownHosts(trust)
	if err != nil {
		t.Fatal(err)
	}
	policy := testProtocolFilePolicy(cfg.User, gossh.FingerprintSHA256(key))
	a, err := app.New(app.Dependencies{Manager: mgr, FileTransfer: config.FileTransfer{Root: root, SSH: map[string]config.FileTransferSSH{"fixture": {User: cfg.User, Host: cfg.Host, Port: cfg.Port, PrivateKey: cfg.Identity, KnownHosts: cfg.Trust}}, ProfileGrants: map[string]config.ProfileFilePolicy{"fixture": policy}}})
	if err != nil {
		t.Fatal(err)
	}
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
	counts := func(t *testing.T) (int, int) {
		t.Helper()
		data, err := os.ReadFile(cfg.Log)
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		return strings.Count(s, "Accepted publickey for "), strings.Count(s, " request subsystem reply ")
	}
	sizes, rounds := []int{16 << 10}, 1
	if os.Getenv("CHANNELTERM_TEST_TRANSFER_BENCH") == "1" {
		sizes = []int{16 << 10, 1 << 20, 16 << 20, -1}
		rounds = 3
	}
	protocols := []string{"scp", "sftp"}
	if cfg.SCPOnly {
		protocols = []string{"scp"}
	}
	for _, proto := range protocols {
		for _, size := range sizes {
			for round := 0; round < rounds; round++ {
				name := fmt.Sprintf("%s-%d-%d", proto, size, round)
				t.Run(name, func(t *testing.T) {
					src := filepath.Join(root, name)
					var names []string
					total := size
					if size < 0 {
						if err := os.Mkdir(src, 0700); err != nil {
							t.Fatal(err)
						}
						for i := 0; i < 12; i++ {
							names = append(names, fmt.Sprintf("f %02d", i))
						}
						total = 12 * 512
					} else {
						names = []string{""}
					}
					expected := map[string][32]byte{}
					for _, n := range names {
						payload := make([]byte, total/len(names))
						if _, err := rand.Read(payload); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(src, n), payload, 0600); err != nil {
							t.Fatal(err)
						}
						expected[n] = sha256.Sum256(payload)
					}
					check := func(path string) {
						t.Helper()
						for _, n := range names {
							b, err := os.ReadFile(filepath.Join(path, n))
							if err != nil || sha256.Sum256(b) != expected[n] || len(b) != total/len(names) {
								t.Fatalf("independent verification failed: %v", err)
							}
						}
					}
					onBoard := filepath.Join(remote, "-target's $literal "+name)
					for _, direction := range []string{"send", "receive"} {
						source, dest, actual := name, onBoard, onBoard
						if direction == "receive" {
							source, dest = onBoard, "received-"+name
							actual = filepath.Join(root, dest)
						}
						before, subs := counts(t)
						start := time.Now()
						res := callTool(t, client, "file_transfer", map[string]any{"action": "start", "request_id": name + direction, "direction": direction, "transport": proto, "ssh_profile": "fixture", "mode": "files", "sources": []string{source}, "destination": dest})
						if res.IsError {
							t.Fatal(resultText(t, res))
						}
						status := res.StructuredContent.(map[string]any)["status"].(map[string]any)
						calls := 1
						for {
							res = callTool(t, client, "file_transfer", map[string]any{"action": "status", "transfer_id": status["transfer_id"], "wait_ms": 10000})
							calls++
							if res.IsError {
								t.Fatal(resultText(t, res))
							}
							status = res.StructuredContent.(map[string]any)["status"].(map[string]any)
							if status["state"] == "completed" {
								break
							}
							if status["state"] != "running" || time.Since(start) > time.Minute {
								t.Fatalf("state=%v error=%v", status["state"], status["error"])
							}
						}
						elapsed := time.Since(start)
						after, subAfter := counts(t)
						wantSubsystems := 0
						if proto == "sftp" {
							wantSubsystems = 1
						}
						if after-before != 1 {
							t.Fatalf("observed %d authentications for one managed task", after-before)
						}
						if subAfter-subs != wantSubsystems {
							t.Fatalf("observed %d subsystem requests, want %d", subAfter-subs, wantSubsystems)
						}
						check(actual)
						if size > 0 && status["sha256"] != fmt.Sprintf("%x", expected[""]) {
							t.Fatal("reported digest differs")
						}
						t.Logf("MEASURE proto=%s dir=%s size=%d files=%d round=%d ms=%.3f KiBs=%.1f auth=%d sftp=%d calls=%d hash=%v", proto, direction, total, len(names), round, float64(elapsed)/float64(time.Millisecond), float64(total)/1024/elapsed.Seconds(), after-before, subAfter-subs, calls, status["sha256"])
					}
					if size != 16<<10 || round != 0 {
						return
					}
					remoteCLI := filepath.Join(remote, "cli-"+name)
					for _, op := range []string{"put", "get"} {
						from, to := src, remoteCLI
						if op == "get" {
							from, to = remoteCLI, filepath.Join(root, "cli-get-"+name)
						}
						args := []string{proto, cfg.User + "@" + cfg.Host, op, from, to, "--port", strconv.Itoa(cfg.Port), "--identity", cfg.Identity, "--known-hosts", cfg.Trust, "--verify", "sha256"}
						out, err := exec.CommandContext(t.Context(), cfg.CLI, args...).CombinedOutput()
						if err != nil || !bytes.Contains(out, []byte("completed")) {
							t.Fatalf("CLI %s %s: exit=%v output=%s", proto, op, err, out)
						}
						check(to)
						t.Logf("CLI %s %s PASS bytes=%d sha256=%x", proto, op, total, expected[""])
					}
				})
			}
		}
	}
}
