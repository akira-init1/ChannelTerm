package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	gossh "golang.org/x/crypto/ssh"
)

// TestSSHLoginAfterExecutorCrash uses the actual HTTP service, management CLI
// and Agent CLI. It kills only its own child and authenticates to a loopback peer.
func TestSSHLoginAfterExecutorCrash(t *testing.T) {
	binary := os.Getenv("CHANNELTERM_TEST_EXECUTOR_CLI")
	if binary == "" {
		t.Skip("set CHANNELTERM_TEST_EXECUTOR_CLI to the absolute path of a built ChannelTerm CLI")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	for _, env := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME", config.HostConfigDirectoryEnv, config.ChannelCatalogDirectoryEnv} {
		t.Setenv(env, t.TempDir())
	}
	t.Setenv("CHANNELTERM_HTTP_AUTH_TOKEN", "")
	t.Setenv("CHANNELTERM_TEST_EXECUTOR_CLI", "")
	ssh, peer := liveFilePeer(t, "publickey", 3)
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	agent, token, err := store.AddAgent("fixture", "automated fixture")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(store.Path), "http-host.json"))
	var identity struct {
		ID string `json:"host_id"`
	}
	if err != nil || json.Unmarshal(data, &identity) != nil || identity.ID == "" {
		t.Fatal("missing HTTP host identity", err)
	}
	catalog, err := config.DefaultChannelCatalog()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := catalog.Create(ctx, "fixture", "ssh", ssh.User+"@"+ssh.Host, ssh.Port)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.PinSSHHostKey(ctx, saved.ID, peer.hostFingerprint); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetVisibility(ctx, store, saved.ID, agent.ID, true); err != nil {
		t.Fatal(err)
	}
	pem, err := os.ReadFile(ssh.PrivateKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.ParsePrivateKey(pem)
	if err != nil {
		t.Fatal(err)
	}
	q := app.ChannelLoginPolicy{ChannelID: saved.ID, AgentID: agent.ID, ExecutorID: identity.ID, Generation: config.CredentialGenerationTag(token), Mode: "persistent",
		Login: &config.SSHLoginGrant{Endpoint: saved.Endpoint, Port: ssh.Port, HostKey: peer.hostFingerprint, ClientKey: gossh.FingerprintSHA256(signer.PublicKey()), PrivateKey: ssh.PrivateKeyPath, KnownHosts: ssh.KnownHostsPath}}
	listen := "127.0.0.1:0"
	start := func() (string, func()) {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, "mcp", "--transport", "http", "--listen", listen, "--executor-id", identity.ID, "--idle-session-timeout", "0s", "--idle-exit-timeout", "0s")
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stopped := false
		crash := func() {
			if !stopped {
				stopped = true
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(crash)
		ready := make(chan string, 1)
		go func() {
			defer close(ready)
			scanner := bufio.NewScanner(stderr)
			for scanner.Scan() {
				if endpoint, ok := strings.CutPrefix(scanner.Text(), "MCP Streamable HTTP listening on "); ok {
					ready <- endpoint
				}
			}
		}()
		select {
		case endpoint := <-ready:
			u, err := url.Parse(endpoint)
			if err != nil || u.Hostname() != "127.0.0.1" {
				t.Fatal("executor failed to publish its loopback endpoint", err)
			}
			listen = u.Host
			return endpoint, crash
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return "", nil
		}
	}
	endpoint, crash := start()
	call := func(credential, action, arg string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, binary, "channel", action, arg, "--endpoint", endpoint)
		cmd.Env = append(os.Environ(), "CHANNELTERM_HTTP_AUTH_TOKEN="+credential)
		return cmd.CombinedOutput()
	}
	policy := filepath.Join(t.TempDir(), "policy.json")
	publish := func() {
		t.Helper()
		b, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(policy, b, 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := call(operator, "set-login", policy); err != nil {
			t.Fatalf("publish: %v, %s", err, out)
		}
	}
	open := func(wantReuse bool) {
		t.Helper()
		out, err := call(token, "connect", saved.ID)
		var receipt struct {
			ID     string `json:"channel_id"`
			Reused *bool  `json:"reused"`
		}
		if err != nil || json.Unmarshal(out, &receipt) != nil || receipt.ID != saved.ID || receipt.Reused == nil || *receipt.Reused != wantReuse {
			t.Fatalf("connect: %v, %s", err, out)
		}
	}
	publish()
	// Capture ordinary configuration while the grant is live. The separate
	// authorization store must retain a later withdrawal across this restore.
	snapshot := make(map[string][]byte)
	for _, path := range []string{store.Path, filepath.Join(filepath.Dir(store.Path), "http-host.json"), catalog.Path, policy} {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		snapshot[path] = contents
	}
	open(false)
	<-peer.pty
	open(true)
	crash()
	endpoint, crash = start()
	if peer.authenticated.Load() != 1 {
		t.Fatal("restart initiated a login")
	}
	open(false)
	<-peer.pty
	q.Mode, q.Login = "manual", nil
	publish()
	crash()
	for path, contents := range snapshot {
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint, _ = start()
	if _, err := call(token, "connect", saved.ID); err == nil || peer.authenticated.Load() != 2 {
		t.Fatal("withdrawn permission survived a second crash", err)
	}
}
