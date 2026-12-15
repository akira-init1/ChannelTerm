package command

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/mcp/terminal"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSSHHelpUsesAssignedReference(t *testing.T) {
	var out bytes.Buffer
	if err := runSSH(context.Background(), []string{"--help"}, nil, &out, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "SSH-1") || !strings.Contains(out.String(), "attach") {
		t.Fatalf("help should direct users to the actual attach command: %s", out.String())
	}
	if !strings.Contains(out.String(), "--label") || strings.Contains(out.String(), "runs hostname") {
		t.Fatalf("outdated connection bar help: %s", out.String())
	}
}

func TestSharedSSHAttachCommandQuotesCustomHost(t *testing.T) {
	var out bytes.Buffer
	meta := session.SessionMetadata{Reference: "SSH-3", Endpoint: "root@board:22"}
	if err := printSharedSSH(&out, meta, "http://[::1]:37999/a&b", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Attach: channelterm attach SSH-3 --endpoint 'http://[::1]:37999/a&b'\n") {
		t.Fatal(out.String())
	}
}

func TestManagedSSHSharesOneHostAndKeepsPrivateShellInvisible(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(name, home)
	}
	t.Setenv(httpAuthTokenEnvVar, "test-host-token")
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	manager := session.NewManager()
	defer manager.Close()
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := newMCPRegistry(manager, newTestDeviceRegistry(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, port := range []string{"fixture-A", "fixture-B"} {
		board, err := session.New(port, newAttachTestTransport())
		if err != nil {
			t.Fatal(err)
		}
		if err = board.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if err = manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: port}); err != nil {
			t.Fatal(err)
		}
	}
	sshFixture := func(password bool) (sshtransport.Config, []string) {
		args, _ := sshCommandServerWithPassword(t, password)
		port, err := strconv.Atoi(args[2])
		if err != nil {
			t.Fatal(err)
		}
		return sshtransport.Config{User: "test-user", Host: "127.0.0.1", Port: port, PrivateKeyPath: args[4], KnownHostsPath: args[6]}, args
	}
	first, _ := sshFixture(true)
	first.Host = "localhost"
	second, _ := sshFixture(false)
	first.PrivateKeyPath = ""
	first.KnownHostsPath = filepath.Join(home, "known_hosts")
	confirmed, passwords := 0, 0
	first.ConfirmHostKey = func(_ context.Context, k sshtransport.HostKey) (bool, error) {
		confirmed++
		return k.Fingerprint != "", nil
	}
	first.Password = func(context.Context) ([]byte, error) { passwords++; return []byte("fixture-password"), nil }
	if err := Run(ctx, []string{"setup", "key", "--name", "fixture", "--import", second.PrivateKeyPath}, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, []string{"ssh", "key", "bind", "fixture", second.User + "@" + second.Host, "-p", strconv.Itoa(second.Port)}, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	trustPath, err := config.DefaultSSHKnownHostsPath()
	if err != nil {
		t.Fatal(err)
	}
	trust, err := os.ReadFile(second.KnownHostsPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trustPath, trust, 0600); err != nil {
		t.Fatal(err)
	}
	cert, err := localSSHTLS()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	endpoint := httpEndpoint(address, defaultMCPPath)
	hostURL, err := localSSHHostEndpoint(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if err = registry.Register(&terminal.SSHOpenTool{Application: application, HostEndpoint: endpoint, Configure: func(c *sshtransport.Config) error { return configureSSHAuthentication(c, nil, io.Discard) }}); err != nil {
		t.Fatal(err)
	}
	if err = registry.Register(&terminal.SerialProfilesTool{Application: application}); err != nil {
		t.Fatal(err)
	}
	if err = registry.Register(&terminal.SSHListTargetsTool{Application: application}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(ctx, registry, listener, defaultMCPPath, "test-host-token", false, io.Discard, false, sshOperatorHandler(ctx, application, cert, "test-host-token", defaultMCPPath, cancel))
	}()
	defer func() {
		// The CLI clients in this test share Go's default HTTP connection pool.
		// Release idle and speculative connections before stopping their Host.
		http.DefaultClient.CloseIdleConnections()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client, _, err := connectMCPClient(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var profiles struct {
		Profiles []map[string]any `json:"profiles"`
	}
	if err := callMCPTool(ctx, client, "terminal_list_serial_profiles", map[string]any{}, &profiles); err != nil || profiles.Profiles == nil {
		t.Fatalf("serial inventory: %v", err)
	}
	if err := callMCPTool(ctx, client, "terminal_list_serial_profiles", map[string]any{"config_path": "other"}, nil); err == nil {
		t.Fatal("accepted arbitrary config path")
	}
	firstArgs := map[string]any{"host": first.Host, "user": first.User, "port": first.Port}
	if err := callMCPTool(ctx, client, "terminal_open_ssh", firstArgs, nil); err == nil || !strings.Contains(err.Error(), "--endpoint "+hostURL.Port()) {
		t.Fatalf("wrong Host in handoff: %v", err)
	}
	var inventory struct {
		Targets []struct {
			User, Host string
			Port       int
			Key        string `json:"ssh_key"`
			ID         string `json:"session_id"`
		}
	}
	if err := callMCPTool(ctx, client, "terminal_list_ssh_targets", map[string]any{}, &inventory); err != nil || len(inventory.Targets) != 1 || inventory.Targets[0].Key != "fixture" || inventory.Targets[0].ID != "" || inventory.Targets[0].Port != second.Port {
		t.Fatalf("saved target: %+v %v", inventory, err)
	}
	if err := callMCPTool(ctx, client, "terminal_list_ssh_targets", map[string]any{"config_path": "other"}, nil); err == nil {
		t.Fatal("inventory accepted a config path")
	}
	configPath, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Update(configPath, func(file *config.File) error {
		file.SSH.Bindings["user@board:022"] = "wrong"
		file.SSH.Bindings["user@bad:22"] = "../private"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	partial, err := client.CallTool(ctx, &protocol.CallToolParams{Name: "terminal_list_ssh_targets", Arguments: map[string]any{}})
	if err != nil || !partial.IsError {
		t.Fatalf("expected incomplete inventory: %+v %v", partial, err)
	}
	data, err := json.Marshal(partial.StructuredContent)
	if err != nil || bytes.Contains(data, []byte("../private")) || !bytes.Contains(data, []byte("user@board:22")) {
		t.Fatalf("invalid binding diagnostic: %s %v", data, err)
	}
	var failure struct {
		Result struct {
			Targets []struct{ Port int }
		}
	}
	if err := json.Unmarshal(data, &failure); err != nil || len(failure.Result.Targets) != 1 || failure.Result.Targets[0].Port != second.Port {
		t.Fatalf("lost valid target: %s %v", data, err)
	}
	if err := config.Update(configPath, func(file *config.File) error {
		delete(file.SSH.Bindings, "user@board:022")
		delete(file.SSH.Bindings, "user@bad:22")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A refused custom endpoint must not start or fall back to the default Host.
	unused, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	unusedPort := strconv.Itoa(unused.Addr().(*net.TCPAddr).Port)
	unused.Close()
	if err := runSSH(ctx, []string{"test-user@board.invalid", "--endpoint", unusedPort}, nil, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "127.0.0.1:"+unusedPort) {
		t.Fatalf("missing Host: %v", err)
	}
	ctrl, opened, err := openSharedSSH(ctx, hostURL, first, "first")
	if err != nil {
		t.Fatal(err)
	}
	ownerIP := ctrl.pending.sshPeerIP
	ctrl.Close()
	if ownerIP != "127.0.0.1" {
		t.Fatalf("shared SSH peer = %q", ownerIP)
	}
	attached, err := newMCPAttachSession(ctx, endpoint, opened.Info.Metadata.Reference)
	if err != nil {
		t.Fatal(err)
	}
	info := attached.(*mcpAttachSession).connectionInfo(ctx, endpoint)
	info.peerIP = info.lookupPeer(ctx)
	fields := info.fields()
	if err := attached.Close(); err != nil {
		t.Fatal(err)
	}
	if fields.Label != "first" || fields.Reference != "SSH-1" || fields.Target != "test-user@127.0.0.1:"+strconv.Itoa(first.Port) {
		t.Fatalf("attached fields = %+v", fields)
	}
	if application.SSHPeerIP("SSH-1") != "" || localConnectionDetails(ctx, endpoint+"-other", opened.Info.ID, "ssh-peer").PeerIP != "" {
		t.Fatal("peer lookup accepted a reference or mismatched Host path")
	}
	if peer := localConnectionDetails(ctx, endpoint, opened.Info.ID, "ssh-peer"); peer.PeerIP != ownerIP || peer.Hostname != "" {
		t.Fatalf("peer-only lookup = %q, %q", peer.PeerIP, peer.Hostname)
	}
	if legacy := localConnectionDetails(ctx, endpoint, opened.Info.ID, "ssh-info"); legacy.Hostname != "imx6ull" || legacy.PeerIP != ownerIP {
		t.Fatal("legacy viewer lost connection details")
	}
	if confirmed != 1 || passwords != 1 || opened.Info.Metadata.Reference != "SSH-1" {
		t.Fatalf("confirmations=%d passwords=%d ref=%s", confirmed, passwords, opened.Info.Metadata.Reference)
	}
	args := map[string]any{"host": second.Host, "user": second.User, "port": second.Port}
	var result struct {
		ID     string `json:"session_id"`
		Ref    string `json:"session_ref"`
		Reused bool
	}
	// This Session was opened by a human with a password; the Host has no default key.
	if err := callMCPTool(ctx, client, "terminal_open_ssh", firstArgs, &result); err != nil || !result.Reused || result.Ref != "SSH-1" || result.ID != opened.Info.ID {
		t.Fatalf("password session reuse: %+v %v", result, err)
	}
	// Rejoin through the real CLI and read shell output through this Host's MCP endpoint.
	inputCLI, writerCLI := io.Pipe()
	defer writerCLI.Close()
	var joined lockedBuffer
	cliDone := make(chan error, 1)
	go func() {
		cliDone <- runSSH(ctx, []string{first.User + "@" + first.Host, "-p", strconv.Itoa(first.Port), "--endpoint", hostURL.Port()}, inputCLI, &joined, nil)
	}()
	waitSSHOutput(t, &joined, "test-shell$ ")
	if _, err := writerCLI.Write([]byte("\x1dq")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-cliDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if strings.Contains(joined.String(), "imx6ull") || !strings.Contains(joined.String(), "Shared Host: "+endpoint) || !strings.Contains(joined.String(), "Reused existing") ||
		!strings.Contains(joined.String(), "Attach: channelterm attach SSH-1 --endpoint "+endpoint+"\n") {
		t.Fatal(joined.String())
	}
	wrongPath := *hostURL
	wrongPath.Path = "/other"
	if c, _, err := openSharedSSH(ctx, &wrongPath, first, ""); err == nil {
		c.Close()
		t.Fatal("accepted wrong Host path")
	}
	missing := map[string]any{"host": "board.invalid", "user": "fixture", "port": 2222}
	if err := callMCPTool(ctx, client, "terminal_open_ssh", missing, nil); err == nil || !strings.Contains(err.Error(), "channelterm ssh fixture@board.invalid -p 2222") {
		t.Fatalf("missing local login guidance: %v", err)
	}
	if err := callMCPTool(ctx, client, "terminal_open_ssh", args, &result); err != nil || result.Ref != "SSH-2" {
		t.Fatalf("second SSH: %+v %v", result, err)
	}
	if err := callMCPTool(ctx, client, "terminal_open_ssh", args, &result); err != nil || !result.Reused {
		t.Fatalf("reuse: %+v %v", result, err)
	}
	var secondOutput lockedBuffer
	if err := runSSH(ctx, []string{second.User + "@" + second.Host, "-p", strconv.Itoa(second.Port), "--endpoint", endpoint}, strings.NewReader(""), &secondOutput, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(secondOutput.String(), "Attach: channelterm attach SSH-2 --endpoint "+endpoint+"\n") {
		t.Fatal(secondOutput.String())
	}
	args["password"] = "fixture-forbidden"
	if err := callMCPTool(ctx, client, "terminal_open_ssh", args, nil); err == nil {
		t.Fatal("accepted a password tool argument")
	}
	_, privateArgs := sshFixture(false)
	privateArgs = append(append([]string{}, privateArgs[:7]...), "--private", "--highlight=false")
	input, write := io.Pipe()
	defer write.Close()
	var output lockedBuffer
	privateDone := make(chan error, 1)
	go func() { privateDone <- runSSH(ctx, privateArgs, input, &output, nil) }()
	waitSSHOutput(t, &output, "test-shell$ ")
	sessions, err := listMCPSessions(ctx, endpoint)
	if err != nil || len(sessions) != 4 {
		t.Fatalf("shared list=%+v err=%v", sessions, err)
	}
	if err := callMCPTool(ctx, client, "terminal_list_ssh_targets", map[string]any{}, &inventory); err != nil || len(inventory.Targets) != 2 {
		t.Fatalf("private or duplicate target: %+v %v", inventory, err)
	}
	for _, target := range inventory.Targets {
		if target.Port == first.Port && (target.Key != config.DefaultSSHIdentity || target.ID != opened.Info.ID) {
			t.Fatalf("password-created session: %+v", target)
		}
		if target.Port == second.Port && (target.Key != "fixture" || target.ID != result.ID) {
			t.Fatalf("bound shared session: %+v", target)
		}
	}
	if _, err = write.Write([]byte("\x1dq")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-privateDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if strings.Contains(output.String(), "Shared Host:") || strings.Contains(output.String(), "channelterm attach") {
		t.Fatal("private session advertised for sharing")
	}
	if err := callMCPTool(ctx, client, "terminal_close", map[string]any{"session_id": opened.Info.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if application.SSHPeerIP(opened.Info.ID) != "" {
		t.Fatal("closed SSH Session still reported a peer")
	}
	if remaining, err := listMCPSessions(ctx, endpoint); err != nil || len(remaining) != 3 {
		t.Fatalf("remaining %+v, %v", remaining, err)
	}
	resp, err := http.Get("http://" + address + sshControlPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("plain setup response: %d", resp.StatusCode)
	}
	t.Setenv(httpAuthTokenEnvVar, "wrong-token")
	if c, _, err := openSharedSSH(ctx, hostURL, first, "wrong"); err == nil {
		c.Close()
		t.Fatal("wrong bearer accepted")
	}
	for _, name := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(name, t.TempDir())
	}
	if c, _, err := openSharedSSH(ctx, hostURL, first, "wrong-key"); err == nil {
		c.Close()
		t.Fatal("foreign operator credential accepted")
	}
}

// An older Host ignores MCPPath. A request to the wrong MCP route must fail
// before the operator receives an open, even when the board would accept login.
func TestSharedSSHValidatesMCPBeforeLogin(t *testing.T) {
	for _, tc := range []struct {
		name, mount, operatorPath, selected string
		wantSessions                        int
	}{
		{"legacy wrong path", "/lab", "/mcp", "/mcp", 0},
		{"escaped space", "/lab%20one", "/lab%20one", "/lab%20one", 1},
		{"encoded slash", "/lab%2Fone", "/lab%2Fone", "/lab/one", 0},
		{"operator mismatch", "/lab", "/other", "/lab", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			for _, name := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
				t.Setenv(name, home)
			}
			t.Setenv(httpAuthTokenEnvVar, "test-host-token")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			manager := session.NewManager()
			defer manager.Close()
			application, err := app.New(app.Dependencies{Manager: manager})
			if err != nil {
				t.Fatal(err)
			}
			registry, err := newMCPRegistry(manager, newTestDeviceRegistry(t))
			if err != nil {
				t.Fatal(err)
			}
			cert, err := localSSHTLS()
			if err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			// The legacy control endpoint accepts the default path even though
			// the actual MCP handler is mounted elsewhere.
			operator := sshOperatorHandler(ctx, application, cert, "test-host-token", tc.operatorPath, cancel)
			done := make(chan error, 1)
			go func() {
				done <- serveMCPHTTP(ctx, registry, listener, tc.mount, "test-host-token", false, io.Discard, false, operator)
			}()
			defer func() {
				http.DefaultClient.CloseIdleConnections()
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			}()
			args, _ := sshCommandServer(t)
			endpoint := httpEndpoint(listener.Addr().String(), tc.selected)
			args = append(args[:7], "--endpoint", endpoint)
			err = runSSH(ctx, args, strings.NewReader("\x1dq"), io.Discard, nil)
			sessions := application.ListSessions()
			if (err == nil) != (tc.wantSessions == 1) || len(sessions) != tc.wantSessions {
				t.Fatalf("want %d sessions, got %d, err=%v", tc.wantSessions, len(sessions), err)
			}
		})
	}
}

func TestSharedSSHCancelDuringMCPVerification(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(name, home)
	}
	t.Setenv(httpAuthTokenEnvVar, "test-host-token")
	host, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(host)
	defer cancel()
	manager := session.NewManager()
	defer manager.Close()
	application, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	cert, err := localSSHTLS()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	operatorDone := make(chan struct{})
	operator := sshOperatorHandler(host, application, cert, "test-host-token", "/mcp", stop)
	mux.HandleFunc(sshControlPath, func(w http.ResponseWriter, r *http.Request) {
		defer close(operatorDone)
		operator(w, r)
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-ctx.Done()
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	args, _ := sshCommandServer(t)
	args = append(args[:7], "--endpoint", server.URL+"/mcp")
	if err := runSSH(ctx, args, nil, io.Discard, nil); err == nil || ctx.Err() != context.Canceled {
		t.Fatalf("expected cancelled login, got %v", err)
	}
	select {
	case <-operatorDone:
	case <-time.After(2 * time.Second):
		t.Fatal("operator connection remained open after cancellation")
	}
	if got := application.ListSessions(); len(got) != 0 {
		t.Fatal("cancelled verification opened an SSH session")
	}
}

func TestSharedHostReportsOccupiedAddress(t *testing.T) {
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	address := other.Listener.Addr().String()
	conn, err := dialOperator(context.Background(), address, &tls.Config{MinVersion: tls.VersionTLS13})
	if err == nil {
		conn.Close()
		t.Fatal("accepted an unrelated HTTP server")
	}
	if !strings.Contains(err.Error(), address+" is in use") {
		t.Fatalf("missing occupied address in error: %v", err)
	}
}
