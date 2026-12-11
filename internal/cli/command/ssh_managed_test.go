package command

import (
	"bytes"
	"context"
	"crypto/tls"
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
)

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
	if err = registry.Register(&terminal.SSHOpenTool{Application: application, Configure: func(c *sshtransport.Config) error { return configureSSHAuthentication(c, nil, io.Discard) }}); err != nil {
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
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(ctx, registry, listener, defaultMCPPath, "test-host-token", false, io.Discard, false, sshOperatorHandler(ctx, application, cert, "test-host-token", cancel))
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
	ctrl, opened, err := openSharedSSH(ctx, address, first, "first")
	if err != nil {
		t.Fatal(err)
	}
	ctrl.Close()
	if confirmed != 1 || passwords != 1 || opened.Info.Metadata.Reference != "SSH-1" {
		t.Fatalf("confirmations=%d passwords=%d ref=%s", confirmed, passwords, opened.Info.Metadata.Reference)
	}
	client, _, err := connectMCPClient(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	args := map[string]any{"host": second.Host, "user": second.User, "port": second.Port}
	var result struct {
		Ref    string `json:"session_ref"`
		Reused bool
	}
	// This Session was opened by a human with a password; the Host has no default key.
	firstArgs := map[string]any{"host": first.Host, "user": first.User, "port": first.Port}
	if err := callMCPTool(ctx, client, "terminal_open_ssh", firstArgs, &result); err != nil || !result.Reused || result.Ref != "SSH-1" {
		t.Fatalf("password session reuse: %+v %v", result, err)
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
	if bytes.Contains([]byte(output.String()), []byte("Shared Host:")) {
		t.Fatal("private session advertised for sharing")
	}
	if err := callMCPTool(ctx, client, "terminal_close", map[string]any{"session_id": opened.Info.ID}, nil); err != nil {
		t.Fatal(err)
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
	if c, _, err := openSharedSSH(ctx, address, first, "wrong"); err == nil {
		c.Close()
		t.Fatal("wrong bearer accepted")
	}
	for _, name := range []string{"XDG_CONFIG_HOME", "APPDATA", "HOME", "USERPROFILE"} {
		t.Setenv(name, t.TempDir())
	}
	if c, _, err := openSharedSSH(ctx, address, first, "wrong-key"); err == nil {
		c.Close()
		t.Fatal("foreign operator credential accepted")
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
