package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	gossh "golang.org/x/crypto/ssh"
)

// This opt-in fixture alone needs privilege to assign two non-root identities.
// Host, operator CLI and all MCP calls run as their respective unprivileged UID.
const reviewOperatorUID = 61001
const reviewAgentUID = 61002

type reviewProbe struct {
	Token, Endpoint, Channel, Tool string
	Args                           map[string]any
	Allowed                        bool
	TokenPath, GrantPath, Socket   string
	PID                            int
}

func TestSSHReadRestrictedClient(t *testing.T) {
	if os.Getenv("CHANNELTERM_TEST_REVIEW_CHILD") != "1" {
		t.Skip("restricted subprocess helper")
	}
	if os.Geteuid() != reviewAgentUID {
		t.Fatal("unexpected Agent uid")
	}
	var p reviewProbe
	if err := json.NewDecoder(os.Stdin).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if p.PID != 0 {
		// Perform these probes outside the jail to verify actual DAC, not just
		// a missing pathname. Opening for write never changes the grant file.
		for _, path := range []string{p.TokenPath, p.GrantPath} {
			flags := os.O_RDONLY
			if path == p.GrantPath {
				flags = os.O_WRONLY
			}
			f, err := os.OpenFile(path, flags, 0)
			if f != nil {
				f.Close()
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Fatal("private file access", err)
			}
		}
		conn, err := net.Dial("unix", p.Socket)
		if conn != nil {
			conn.Close()
		}
		if !errors.Is(err, os.ErrPermission) || syscall.Kill(p.PID, 0) != syscall.EPERM {
			t.Fatal("operator socket or process accessible", err)
		}
		return
	}
	if _, err := os.Stat("/mnt/c"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected host mount")
	}
	if p.Tool == "http-denied" {
		req, err := http.NewRequest("POST", strings.TrimSuffix(p.Endpoint, "/mcp")+guiapi.SSHReadReviewPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+p.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatal("operator route on TCP", resp.Status)
		}
		return
	}
	client := newBusinessAgent(t, t.Context(), p.Endpoint, p.Token, p.Channel)
	defer client.close()
	response := client.tool(p.Tool, p.Args, p.Allowed)
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("RESULT %s\n", data)
}

func TestIsolatedSSHReadApproval(t *testing.T) {
	if os.Getenv("CHANNELTERM_TEST_ISOLATED_APPROVAL") != "1" {
		t.Skip("requires isolated Linux UID fixture and static CLI/test binaries")
	}
	if os.Geteuid() != 0 {
		t.Fatal("the test supervisor requires disposable UID/chroot privileges")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	top, err := os.MkdirTemp("/tmp", "ct-review-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(top) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Chmod(top, 0711))
	private, jail := filepath.Join(top, "operator"), filepath.Join(top, "agent")
	auth, catalogDir := filepath.Join(private, "host"), filepath.Join(private, "catalog")
	for _, dir := range []string{private, auth, catalogDir, jail} {
		must(os.Mkdir(dir, 0700))
	}
	must(os.Chmod(jail, 0755))
	copyFile := func(src, dst string, mode os.FileMode) {
		t.Helper()
		data, err := os.ReadFile(src)
		must(err)
		must(os.WriteFile(dst, data, mode))
	}
	bin := filepath.Join(top, "cterm")
	copyFile(os.Getenv("CHANNELTERM_TEST_EXECUTOR_CLI"), bin, 0755)
	probeBin := filepath.Join(jail, "probe")
	exe, err := os.Executable()
	must(err)
	copyFile(exe, probeBin, 0755)
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + private, "XDG_CONFIG_HOME=" + private, config.HostConfigDirectoryEnv + "=" + auth, config.ChannelCatalogDirectoryEnv + "=" + catalogDir}
	for _, entry := range env {
		k, v, _ := strings.Cut(entry, "=")
		t.Setenv(k, v)
	}
	t.Setenv("CHANNELTERM_HTTP_AUTH_TOKEN", "")
	ssh, peer := liveFilePeerWithShell(t, "publickey", 2, nil, func(ch gossh.Channel) {
		_, _ = io.WriteString(ch, "isolated-read-marker\r\n")
		_, _ = io.Copy(io.Discard, ch)
	})
	keyPath, trustPath := filepath.Join(private, "key"), filepath.Join(private, "trust")
	copyFile(ssh.PrivateKeyPath, keyPath, 0600)
	copyFile(ssh.KnownHostsPath, trustPath, 0600)
	key, err := os.ReadFile(keyPath)
	must(err)
	signer, err := gossh.ParsePrivateKey(key)
	must(err)
	store, err := config.DefaultClientStore()
	must(err)
	operator, err := store.LoadOrCreateLocalClientToken()
	must(err)
	catalog, err := config.DefaultChannelCatalog()
	must(err)
	row, err := catalog.Create(ctx, "scope from Host", "ssh", ssh.User+"@"+ssh.Host, ssh.Port)
	must(err)
	must(catalog.PinSSHHostKey(ctx, row.ID, peer.hostFingerprint))
	executor := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(store.Path), "http-clients-"), ".json")
	newAgent := func(name string) (string, string) {
		t.Helper()
		id, tok, err := store.AddAgent("fixture", name)
		must(err)
		must(catalog.SetVisibility(ctx, store, row.ID, id.ID, true))
		must(store.SetLoginDelegation(ctx, id.ID, config.CredentialGenerationTag(tok), row.ID, &config.SSHLoginGrant{Endpoint: row.Endpoint, Port: ssh.Port, HostKey: peer.hostFingerprint, ClientKey: gossh.FingerprintSHA256(signer.PublicKey()), PrivateKey: keyPath, KnownHosts: trustPath}))
		return id.ID, tok
	}
	idA, tokenA := newAgent("requester A")
	idB, tokenB := newAgent("requester B")
	must(filepath.WalkDir(private, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chown(path, reviewOperatorUID, reviewOperatorUID)
	}))
	trusted := func(command string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, command, args...)
		cmd.Dir = private
		cmd.Env = env
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: reviewOperatorUID, Gid: reviewOperatorUID}}
		return cmd
	}
	var endpoint string
	var pid int
	startHost := func() func() {
		t.Helper()
		cmd := trusted(bin, "mcp", "--transport", "http", "--listen", "127.0.0.1:0", "--executor-id", executor, "--ssh-read-review", "--idle-session-timeout", "0s", "--idle-exit-timeout", "0s")
		stderr, err := cmd.StderrPipe()
		must(err)
		must(cmd.Start())
		pid = cmd.Process.Pid
		stop := func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(stop)
		reader := bufio.NewReader(stderr)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("Host startup failed: %s %v", line, err)
			}
			if url, ok := strings.CutPrefix(strings.TrimSpace(line), "MCP Streamable HTTP listening on "); ok {
				endpoint = url
				break
			}
			t.Log(strings.TrimSpace(line))
		}
		go io.Copy(io.Discard, reader)
		valve := trusted(bin, "valve", "open", "--endpoint", endpoint)
		valve.Env = append(valve.Env, "CHANNELTERM_HTTP_AUTH_TOKEN="+operator)
		out, err := valve.CombinedOutput()
		if err != nil {
			t.Fatal("fixture valve", string(out), err)
		}
		return stop
	}
	stop := startHost()
	probe := func(p reviewProbe) map[string]any {
		t.Helper()
		p.Endpoint, p.Channel = endpoint, row.ID
		command := probeBin
		attr := &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: reviewAgentUID, Gid: reviewAgentUID}}
		if p.PID == 0 {
			command = "/probe"
			attr.Chroot = jail
		}
		cmd := exec.CommandContext(ctx, command, "-test.run=^TestSSHReadRestrictedClient$")
		cmd.Dir = "/"
		cmd.Env = []string{"CHANNELTERM_TEST_REVIEW_CHILD=1"}
		cmd.SysProcAttr = attr
		data, err := json.Marshal(p)
		must(err)
		cmd.Stdin = bytes.NewReader(data)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("restricted %s: %v %s", p.Tool, err, out)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if raw, ok := strings.CutPrefix(line, "RESULT "); ok {
				var res map[string]any
				must(json.Unmarshal([]byte(raw), &res))
				return res
			}
		}
		return nil
	}
	socket := filepath.Join(auth, "ssh-read-review.sock")
	authority, err := store.SSHAuthorityDirectory()
	must(err)
	grants, err := filepath.Glob(filepath.Join(authority, "*.login-*.json"))
	must(err)
	if len(grants) != 2 {
		t.Fatal("expected two isolated issuance stores")
	}
	probe(reviewProbe{PID: pid, TokenPath: store.LocalClientTokenPath(), GrantPath: grants[0], Socket: socket})
	probe(reviewProbe{Token: tokenA, Tool: "http-denied"})
	call := func(token, name string, args map[string]any, allowed bool) map[string]any {
		t.Helper()
		return probe(reviewProbe{Token: token, Tool: name, Args: args, Allowed: allowed})
	}
	selected := map[string]any{"channel_id": row.ID}
	create := map[string]any{"action": "create", "channel_id": row.ID, "operation": "terminal.read"}
	status := func(token, id string) map[string]any {
		return call(token, "authorization_request", map[string]any{"action": "status", "request_id": id}, true)["request"].(map[string]any)
	}
	request := func(token string) string {
		return call(token, "authorization_request", create, true)["request"].(map[string]any)["request_id"].(string)
	}
	call(tokenA, "channel_connect", selected, true)
	<-peer.pty
	call(tokenA, "terminal_read", selected, false)
	a, b := request(tokenA), request(tokenB)
	// Reach the socket from the test supervisor to exercise the second
	// authentication boundary independently of filesystem access control.
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	local := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	post := func(token string, body map[string]any, want int) {
		t.Helper()
		data, err := json.Marshal(body)
		must(err)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost"+guiapi.SSHReadReviewPath, bytes.NewReader(data))
		must(err)
		req.Header.Set("Authorization", "ChannelTerm-Operator "+token)
		resp, err := local.Do(req)
		must(err)
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("review returned HTTP %d; want %d", resp.StatusCode, want)
		}
	}
	post(tokenA, map[string]any{"action": "approve", "agent_id": idA, "request_id": a}, http.StatusForbidden)
	altered := map[string]any{"action": "approve", "agent_id": idA, "request_id": a, "version": 1, "credential_generation": config.CredentialGenerationTag(tokenA), "operation": "terminal.write"}
	post(operator, altered, http.StatusBadRequest)
	delete(altered, "operation")
	altered["channel_id"] = row.ID
	post(operator, altered, http.StatusBadRequest)
	delete(altered, "channel_id")
	altered["version"] = 7
	post(operator, altered, http.StatusConflict)
	if s := status(tokenA, a); s["state"] != "pending" || s["permission_saved"] != false {
		t.Fatal("tampering changed scope or decision", s)
	}
	call(tokenB, "authorization_request", map[string]any{"action": "status", "request_id": a}, false)
	review := func(action, agent, id string) func(string) error {
		t.Helper()
		// util-linux script gives the real CLI a terminal owned by the operator.
		// Only send a decision after reading and checking the Host's review.
		cmd := trusted("/usr/bin/script", "-qefc", `exec "$REVIEW_CLI" review "$ACTION" "$AGENT" "$REQUEST"`, "/dev/null")
		cmd.Env = append(cmd.Env, "REVIEW_CLI="+bin, "ACTION="+action, "AGENT="+agent, "REQUEST="+id)
		in, err := cmd.StdinPipe()
		must(err)
		out, err := cmd.StdoutPipe()
		must(err)
		must(cmd.Start())
		reader := bufio.NewReader(out)
		var display strings.Builder
		for !strings.HasSuffix(display.String(), "this request: ") {
			c, err := reader.ReadByte()
			if err != nil || display.Len() > 8192 {
				t.Fatalf("missing decision prompt: %q, %v", display.String(), err)
			}
			display.WriteByte(c)
		}
		for _, want := range []string{executor, agent, id, row.Name, row.ID, row.Endpoint, peer.hostFingerprint, "terminal.read", "Always allow reading", "Pending review deadline"} {
			if !strings.Contains(display.String(), want) {
				t.Fatalf("authoritative review missing %q", want)
			}
		}
		return func(answer string) error {
			_, err := fmt.Fprintln(in, answer)
			if err != nil {
				return err
			}
			_, _ = io.Copy(io.Discard, reader)
			_ = in.Close()
			return cmd.Wait()
		}
	}
	inspect, err := trusted(bin, "review", "inspect", idA, a).CombinedOutput()
	must(err)
	if !strings.Contains(string(inspect), peer.hostFingerprint) {
		t.Fatal("inspect missing pinned identity")
	}
	piped := trusted(bin, "review", "approve", idA, a)
	piped.Stdin = strings.NewReader("always allow read\n")
	if out, err := piped.CombinedOutput(); err == nil || !strings.Contains(string(out), "same trusted operator terminal") {
		t.Fatal("piped approval reached the decision path", err)
	}
	yes, no := review("approve", idA, a), review("deny", idA, a)
	must(yes("always allow read"))
	if err := no("deny"); err == nil {
		t.Fatal("opposing decision replaced approval")
	}
	if s := status(tokenA, a); s["permission_saved"] != true || s["access"] != "verified_connect_required" {
		t.Fatal(s)
	}
	call(tokenA, "channel_connect", selected, true)
	read := func() {
		t.Helper()
		data, _ := json.Marshal(call(tokenA, "terminal_read", selected, true))
		if !bytes.Contains(data, []byte("isolated-read-marker")) {
			t.Fatal("missing SSH output", string(data))
		}
	}
	read()
	call(tokenB, "terminal_read", selected, false)
	stop()
	stop = startHost()
	if s := status(tokenB, b); s["state"] != "stale" {
		t.Fatal("pending survived", s)
	}
	if s := status(tokenA, a); s["state"] != "approved" || s["access"] != "verified_connect_required" {
		t.Fatal("restart restored live access", s)
	}
	call(tokenA, "channel_connect", selected, true)
	<-peer.pty
	read()
	must(review("revoke", idA, a)("revoke"))
	call(tokenA, "terminal_read", selected, false)
	priorID := a
	snapshot, err := store.LoginDelegations(ctx, idA, config.CredentialGenerationTag(tokenA))
	must(err)
	record := snapshot.ReadRequests[a]
	if record == nil || record.Operation != "terminal.read" || record.Lifetime != "until_revoked" || len(record.Events) != 4 || snapshot.Business[row.ID].Grant != nil {
		t.Fatal("revocation and audit were not saved together")
	}
	for i, action := range []string{"created", "approved_and_saved", "activation_admitted", "revoked"} {
		event := record.Events[i]
		if event.Action != action || event.At.IsZero() || event.Actor == "" {
			t.Fatal("missing audit evidence", action)
		}
	}
	if s := status(tokenA, a); s["permission_saved"] != false || s["state"] != "revoked" {
		t.Fatal("revoke", s)
	}
	b = request(tokenB)
	must(review("deny", idB, b)("deny"))
	if request(tokenB) != b || status(tokenB, b)["state"] != "denied" {
		t.Fatal("denial cooldown")
	}
	a = request(tokenA)
	delayed := review("approve", idA, a)
	nextPath := filepath.Join(private, "new-issuance")
	rotate := trusted(bin, "agent", "rotate", "--credential-file", nextPath, idA)
	out, err := rotate.CombinedOutput()
	if err != nil {
		t.Fatal("rotate", string(out), err)
	}
	if err := delayed("always allow read"); err == nil {
		t.Fatal("retired issuance approved")
	}
	next, err := os.ReadFile(nextPath)
	must(err)
	call(strings.TrimSpace(string(next)), "authorization_request", map[string]any{"action": "status", "request_id": a}, false)
	archives, err := filepath.Glob(filepath.Join(authority, "*.audit"))
	must(err)
	if len(archives) != 1 {
		t.Fatal("missing retired issuance archive")
	}
	archive, err := os.ReadFile(archives[0])
	must(err)
	var records map[string]config.SSHReadRequest
	must(json.Unmarshal(archive, &records))
	if records[priorID].State != "revoked" || records[a].State != "stale" || bytes.Contains(archive, []byte(tokenA)) || bytes.Contains(archive, []byte(keyPath)) {
		t.Fatal("invalid retired issuance audit")
	}
	stop()
}
