package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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
	for _, env := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE", config.HostConfigDirectoryEnv, config.ChannelCatalogDirectoryEnv} {
		t.Setenv(env, t.TempDir())
	}
	t.Setenv("CHANNELTERM_HTTP_AUTH_TOKEN", "")
	t.Setenv("CHANNELTERM_TEST_EXECUTOR_CLI", "")
	shellDir := t.TempDir()
	ssh, peer := liveFilePeerWithShell(t, "publickey", 3, nil, businessTestShell(t, shellDir))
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
	if err := store.SetWriteAllowed(agent.ID, true); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	defaultsPath, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.EnsureDefaults(ctx, defaultsPath); err != nil {
		t.Fatal(err)
	}
	policyPath, err := config.HostPolicyPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Save(policyPath, config.File{FileTransfer: config.FileTransfer{Root: root}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "source"), fixtureBody, 0600); err != nil {
		t.Fatal(err)
	}
	business := config.SSHBusinessPolicy{ChannelID: saved.ID, AgentID: agent.ID, Generation: q.Generation, ExecutorID: identity.ID,
		Grant: &config.SSHBusinessGrant{Endpoint: saved.Endpoint, Port: ssh.Port, HostKey: peer.hostFingerprint, Root: root, Read: true, Write: true, Exec: true, SFTPSend: true}}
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
		ready := make(chan string, 1)
		done := make(chan struct{})
		var log strings.Builder
		var waitErr, scanErr error
		go func() {
			defer close(done)
			scanner := bufio.NewScanner(stderr)
			for scanner.Scan() {
				log.WriteString(scanner.Text())
				log.WriteByte('\n')
				if endpoint, ok := strings.CutPrefix(scanner.Text(), "MCP Streamable HTTP listening on "); ok {
					select {
					case ready <- endpoint:
					default:
					}
				}
			}
			scanErr = scanner.Err()
			_ = stderr.Close()
			waitErr = cmd.Wait()
		}()
		crash := func() {
			_ = cmd.Process.Kill()
			<-done
		}
		t.Cleanup(crash)
		select {
		case endpoint := <-ready:
			u, err := url.Parse(endpoint)
			if err != nil || u.Hostname() != "127.0.0.1" {
				crash()
				t.Fatalf("invalid executor endpoint %q: %v; exit=%v; stderr:\n%s", endpoint, err, waitErr, &log)
			}
			listen = u.Host
			return endpoint, crash
		case <-done:
		case <-ctx.Done():
			crash()
		}
		t.Fatalf("executor failed to publish its loopback endpoint: exit=%v, context=%v, stderr read=%v\nstderr:\n%s", waitErr, ctx.Err(), scanErr, &log)
		return "", nil
	}
	endpoint, crash := start()
	call := func(credential, action, arg string) ([]byte, error) {
		args := []string{action, arg, "--endpoint", endpoint}
		if action != "grants" {
			args = append([]string{"channel"}, args...)
		}
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env = append(os.Environ(), "CHANNELTERM_HTTP_AUTH_TOKEN="+credential)
		return cmd.CombinedOutput()
	}
	manage := func(edit app.BusinessGrantRequest) app.BusinessGrantView {
		t.Helper()
		edit.AgentID, edit.ChannelID = agent.ID, saved.ID
		data, err := json.Marshal(edit)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "grants.json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		out, err := call(operator, "grants", path)
		var view app.BusinessGrantView
		if err != nil || json.Unmarshal(out, &view) != nil || view.Generation != q.Generation {
			t.Fatal("management CLI", err, string(out))
		}
		return view
	}
	operate := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, binary, append(args, "--endpoint", endpoint)...)
		cmd.Env = append(os.Environ(), "CHANNELTERM_HTTP_AUTH_TOKEN="+operator)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("operator %s: %v %s", args[0], err, out)
		}
	}
	approve := func(effects string) {
		t.Helper()
		state := manage(app.BusinessGrantRequest{Action: "inspect"})
		operate("collab", "start", "--channel", saved.ID, "--agent", agent.ID, "--registration", state.Registration, "--effects", effects)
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
	businessPath := filepath.Join(t.TempDir(), "business.json")
	setBusiness := func() {
		t.Helper()
		data, err := json.Marshal(business)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(businessPath, data, 0600); err != nil {
			t.Fatal(err)
		}
		if out, err := call(operator, "set-business", businessPath); err != nil {
			t.Fatalf("publish business: %v, %s", err, out)
		}
	}
	setBusiness()
	if _, err := call(token, "set-business", businessPath); err == nil {
		t.Fatal("Agent published business authority")
	}
	// Capture ordinary configuration while the grant is live. The separate
	// authorization store must retain a later withdrawal across this restore.
	snapshot := make(map[string][]byte)
	for _, path := range []string{store.Path, filepath.Join(filepath.Dir(store.Path), "http-host.json"), catalog.Path, policy, businessPath, defaultsPath, policyPath} {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		snapshot[path] = contents
	}
	operate("valve", "open")
	open(false)
	<-peer.pty
	open(true)
	first := newBusinessAgent(t, ctx, endpoint, token, saved.ID)
	// Use a second issuance to exercise the Agent-facing request contract
	// without changing the crash fixture's existing operating permissions.
	reader, readerToken, err := store.AddAgent("fixture", "read requester")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetVisibility(ctx, store, saved.ID, reader.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := store.SetLoginDelegation(ctx, reader.ID, config.CredentialGenerationTag(readerToken), saved.ID, q.Login); err != nil {
		t.Fatal(err)
	}
	requester := newBusinessAgent(t, ctx, endpoint, readerToken, saved.ID)
	denial := callTool(t, requester.session, "terminal_read", map[string]any{"channel_id": saved.ID})
	detail, _ := denial.StructuredContent.(map[string]any)["error"].(map[string]any)
	if !denial.IsError || detail["requestable"] != true || detail["required_operation"] != "terminal.read" {
		t.Fatal("missing SSH read diagnosis", detail)
	}
	create := map[string]any{"action": "create", "channel_id": saved.ID, "operation": "terminal.read"}
	request := requester.tool("authorization_request", create, true)["request"].(map[string]any)
	query := map[string]any{"action": "status", "request_id": request["request_id"]}
	if request["state"] != "pending" || request["permission_saved"] != false || request["access"] != "not_granted" {
		t.Fatal("unexpected request receipt", request)
	}
	first.tool("authorization_request", query, false)
	requester.close()
	approve("terminal.exec,terminal.write")
	before := first.exercise("before")
	oldVersion := first.tool("terminal_control", map[string]any{"action": "status", "channel_id": saved.ID}, true)["proof"].(map[string]any)["version"]
	interrupted := first.blockTransfer("crash", peer)
	first.close()
	crash()
	channelsBeforeRestart := peer.channels.Load()
	endpoint, crash = start()
	if peer.authenticated.Load() != 1 {
		t.Fatal("restart initiated a login")
	}
	operate("valve", "open")
	restartedRequester := newBusinessAgent(t, ctx, endpoint, readerToken, saved.ID)
	if r := restartedRequester.tool("authorization_request", query, true)["request"].(map[string]any); r["state"] != "stale" || r["permission_saved"] != false {
		t.Fatal("pending approval survived Host crash", r)
	}
	restartedRequester.close()
	open(false)
	<-peer.pty
	after := newBusinessAgent(t, ctx, endpoint, token, saved.ID)
	currentVersion := after.tool("terminal_control", map[string]any{"action": "status", "channel_id": saved.ID}, true)["proof"].(map[string]any)["version"]
	begin := func(version any) map[string]any {
		t.Helper()
		r := callTool(t, after.session, "terminal_control", map[string]any{"action": "begin", "channel_id": saved.ID, "version": version})
		if !r.IsError {
			t.Fatal("unexpected control admission")
		}
		return r.StructuredContent.(map[string]any)["error"].(map[string]any)
	}
	if d := begin(currentVersion); d["code"] != "permission_denied" || d["reason"] != "collaboration_required" || d["requestable"] != false {
		t.Fatal("old collaboration survived restart or diagnosis was lost", d)
	}
	approve("terminal.exec,terminal.write")
	if d := begin(oldVersion); d["code"] != "control_stale" || d["retry_allowed"] != false || d["requestable"] == true {
		t.Fatal("old control generation accepted or misclassified", d)
	}
	if next := after.exercise("after"); next == before {
		t.Fatal("registration generation reused after crash")
	}
	checkInterruptedBusinessTask(t, ctx, interrupted)
	running := after.blockTransfer("revoke", peer)
	state := manage(app.BusinessGrantRequest{Action: "inspect"})
	edit := app.BusinessGrantRequest{Action: "grant", ExecutorID: state.ExecutorID, Generation: state.Generation, Lifetime: "temporary", Operation: "file.sftp.send", Registration: state.Registration, Root: root, Target: &state.Channel}
	manage(edit)
	edit.Action, edit.Lifetime, edit.Registration, edit.Root, edit.Target = "revoke", "all", "", "", nil
	state = manage(edit)
	if slices.Contains(state.Persistent, edit.Operation) || slices.Contains(state.Temporary, edit.Operation) || slices.Contains(state.Effective, edit.Operation) {
		t.Fatal("file scope survived complete operation revocation", state)
	}
	business.Grant.SFTPSend, business.Grant.Root = false, ""
	status := after.status(running)
	if status.State != "cancelled" || status.StopReason != "permission_revoked" {
		t.Fatal("file withdrawal", status)
	}
	after.transfer("withdrawn", "sftp", "send", false)
	after.tool("terminal_read", map[string]any{"channel_id": saved.ID}, true)
	business.Grant.Read, business.Grant.Write = false, false
	setBusiness()
	after.tool("terminal_read", map[string]any{"channel_id": saved.ID}, false)
	after.tool("terminal_write", map[string]any{"channel_id": saved.ID, "data": "x", "actor": "agent"}, false)
	after.tool("terminal_control", map[string]any{"action": "status", "channel_id": saved.ID}, true)
	if runtime.GOOS == "linux" {
		cmd := after.tool("terminal_exec", map[string]any{"channel_id": saved.ID, "command": "printf command-only", "timeout_ms": 5000}, true)
		if cmd["exit_code"] != float64(0) {
			t.Fatal(cmd)
		}
	}
	business.Grant = nil
	edit.Operation = "all"
	if state = manage(edit); len(state.Persistent)+len(state.Temporary)+len(state.Effective) != 0 {
		t.Fatal("resource revocation", state)
	}
	after.tool("terminal_read", map[string]any{"channel_id": saved.ID}, false)
	tempExec := app.BusinessGrantRequest{Action: "grant", ExecutorID: state.ExecutorID, Generation: state.Generation, Lifetime: "temporary", Operation: "terminal.exec", Registration: state.Registration, Target: &state.Channel}
	state = manage(tempExec)
	approve("terminal.exec")
	if !slices.Contains(state.Effective, tempExec.Operation) {
		t.Fatal("temporary command grant missing", state)
	}
	after.tool("terminal_control", map[string]any{"action": "status", "channel_id": saved.ID}, true)
	if runtime.GOOS == "linux" {
		cmd := after.tool("terminal_exec", map[string]any{"channel_id": saved.ID, "command": "printf temporary-command", "timeout_ms": 5000}, true)
		if cmd["exit_code"] != float64(0) {
			t.Fatal(cmd)
		}
	}
	after.tool("terminal_read", map[string]any{"channel_id": saved.ID}, false)
	manage(edit)
	after.close()
	login := q.Login
	q.Mode, q.Login = "manual", nil
	publish()
	crash()
	// The second Host opened one new PTY and one completed SFTP channel.
	// The peer held the revoked transfer before accepting its channel.
	if opened := peer.channels.Load() - channelsBeforeRestart; opened != 2 {
		t.Fatalf("second Host opened %d SSH channels, want only the new PTY and explicit SFTP send", opened)
	}
	if runtime.GOOS == "linux" {
		runs, err := os.ReadFile(filepath.Join(shellDir, "command-runs"))
		if err != nil || string(runs) != "before\nafter\n" {
			t.Fatalf("expected one execution of each explicit command: %q, %v", runs, err)
		}
	}
	for path, contents := range snapshot {
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	endpoint, _ = start()
	operate("valve", "open")
	if _, err := call(token, "connect", saved.ID); err == nil || peer.authenticated.Load() != 2 {
		t.Fatal("withdrawn permission survived a second crash", err)
	}
	// Re-approve only login after restoring ordinary files. Neither the
	// protected business revocation nor credential retirement can be rolled back.
	q.Mode, q.Login = "persistent", login
	publish()
	open(false)
	<-peer.pty
	last := newBusinessAgent(t, ctx, endpoint, token, saved.ID)
	defer last.close()
	read := map[string]any{"channel_id": saved.ID}
	readDenial := func(code string, requestable bool) {
		t.Helper()
		r := callTool(t, last.session, "terminal_read", read)
		if !r.IsError {
			t.Fatal("expected a read denial")
		}
		d := r.StructuredContent.(map[string]any)["error"].(map[string]any)
		if d["code"] != code || (d["requestable"] == true) != requestable {
			t.Fatal("incorrect read denial", d)
		}
	}
	readDenial("permission_denied", true)
	operate("valve", "close", "--channel", saved.ID)
	readDenial("permission_denied", false)
	operate("valve", "open", "--channel", saved.ID)
	operate("valve", "close")
	readDenial("valve_closed", false)
	operate("valve", "open")
	last.transfer("restored", "sftp", "send", false)
	business.Grant = &config.SSHBusinessGrant{Endpoint: saved.Endpoint, Port: ssh.Port, HostKey: peer.hostFingerprint, Read: true}
	setBusiness()
	open(true)
	last.tool("terminal_read", map[string]any{"channel_id": saved.ID}, true)
	rows := last.tool("terminal_list_sessions", map[string]any{}, true)["sessions"].([]any)
	if len(rows) != 1 {
		t.Fatal("expected one readable registration", len(rows))
	}
	sessionID := rows[0].(map[string]any)["session_id"].(string)
	if _, _, err := store.RotateAgent(agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, snapshot[store.Path], 0600); err != nil {
		t.Fatal(err)
	}
	// Retirement is now enforced at HTTP authentication, including after an
	// ordinary registry restore. Both selectors must fail before MCP dispatch.
	for _, selector := range []map[string]any{{"channel_id": saved.ID}, {"session_id": sessionID}} {
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "terminal_read", "arguments": selector}})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatal("retired bearer reached MCP", selector, resp.StatusCode)
		}
		if err != nil || bytes.Contains(data, []byte(saved.ID)) || bytes.Contains(data, []byte(sessionID)) || bytes.Contains(data, []byte(saved.Endpoint)) || bytes.Contains(data, []byte("requestable")) {
			t.Fatal("retired bearer received an unreadable response or protected details", err)
		}
	}
}
