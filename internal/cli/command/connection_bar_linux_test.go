//go:build linux

package command

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// Keep the listener IPv4-only while dialing a hostname so the displayed
// address must come from the successful connection.
func sshHostnameArgs(t *testing.T) []string {
	t.Helper()
	args, _ := sshCommandServer(t)
	args[0] = "test-user@localhost"
	trusted, err := os.ReadFile(args[6])
	if err != nil {
		t.Fatal(err)
	}
	record := strings.ReplaceAll(string(trusted), "127.0.0.1", "localhost")
	if err := os.WriteFile(args[6], []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	return args
}

func TestSSHConnectionBarPTY(t *testing.T) {
	t.Setenv(httpAuthTokenEnvVar, "test-ssh-process-token")
	args := sshHostnameArgs(t)
	args = append(args, "--label", "lab board")
	owner := startSSHPTYProcess(t, append([]string{"ssh"}, args...))
	bar := "test-user@127.0.0.1:" + args[2]
	owner.wait(0, " lab board ")
	owner.wait(0, " SSH-1")
	owner.wait(0, "Ctrl+] Menu")
	owner.wait(0, bar)
	owner.wait(0, "\x1b[1;34r\x1b[35;1H\x1b[0m\x1b[2K\x1b[36;1H")
	owner.wait(0, "test-shell$ ")
	start := len(owner.output.String())
	owner.resize(132, 43)
	owner.wait(start, "\x1b[1;41r\x1b[42;1H\x1b[0m\x1b[2K\x1b[43;1H")
	owner.wait(start, bar)
	if strings.Contains(owner.output.String(), "imx6ull") {
		t.Fatal("SSH footer displayed the server hostname")
	}
	owner.write("\x1dq")
	owner.waitExit(true)
	owner.wait(start, "\x1b[r\x1b[43;1H\x1b[2K")
}

func TestPrivateSSHConnectionBarPTY(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	args := sshHostnameArgs(t)
	// Drop the dedicated Host option and keep this connection local.
	privateArgs := append([]string{"ssh"}, args[:7]...)
	private := startSSHPTYProcess(t, append(privateArgs, "--private"))
	private.wait(0, " SSH-1 ")
	private.wait(0, "test-user@127.0.0.1:"+args[2]+" | private")
	private.wait(0, "test-shell$ ")
	private.write("\x1dq")
	private.waitExit(true)
	private.wait(0, "\x1b[r\x1b[36;1H\x1b[2K")
}

func TestSerialConnectionBarPTY(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	master, slave := newTestPTYPair(t)
	t.Setenv("TERM", "dumb")
	if connectionTerminal(slave) != nil || sshContentRows(slave, 80, 24) != 24 {
		t.Fatal("dumb terminal reserved a row")
	}
	port := slave.Name()
	label := port + " | 9600"
	private := startSSHPTYProcess(t, []string{"serial", "--port", port, "--baud", "9600"})
	private.wait(0, " SER-1 ")
	private.wait(0, label+" | private")
	private.write("\x1dq")
	private.waitExit(true)
	private.wait(0, "\x1b[r\x1b[36;1H\x1b[2K")

	path := filepath.Join(t.TempDir(), "host.toml")
	if err := config.StoreSerialProfile(path, "imx6ull", config.SerialProfile{Port: port, BaudRate: 9600}); err != nil {
		t.Fatal(err)
	}
	local, err := config.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.StoreSerialProfile(local, "imx6ull", config.SerialProfile{Port: "/dev/not-this-port"}); err != nil {
		t.Fatal(err)
	}
	named := startSSHPTYProcess(t, []string{"serial", "imx6ull", "--config", path, "--private"})
	named.wait(0, " imx6ull ")
	named.wait(0, " SER-1")
	named.wait(0, label+" | private")
	named.write("\x1dq")
	named.waitExit(true)
	// Open the PTY via the normal Host tools. A second open with another
	// rate must leave both the device and the displayed settings unchanged.
	const token = "test-local-serial-token"
	t.Setenv(httpAuthTokenEnvVar, token)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	manager := session.NewManager()
	defer manager.Close()
	application, err := app.New(app.Dependencies{Manager: manager, Devices: newTestDeviceRegistry(t)})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := registryForApplication(application)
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
	endpoint := httpEndpoint(listener.Addr().String(), defaultMCPPath)
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(ctx, registry, listener, defaultMCPPath, token, false, io.Discard, false, sshOperatorHandler(ctx, application, cert, token, defaultMCPPath, cancel))
	}()
	defer func() {
		// Release idle and speculative MCP connections before waiting for
		// graceful shutdown, as in the shared SSH integration tests.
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
	first := startSSHPTYProcess(t, []string{"serial", "imx6ull", "--config", path, "--endpoint", endpoint, "--label", "Linux Debug"})
	first.wait(0, " Linux Debug ")
	first.wait(0, " SER-1")
	first.wait(0, label)
	first.write("\x1dq")
	first.waitExit(true)
	var opened mcpListedSession
	for _, rate := range []int{9600, 115200} {
		if err := callMCPTool(ctx, client, "terminal_open_serial", map[string]any{"port": port, "baud": rate}, &opened); err != nil {
			t.Fatal(err)
		}
	}
	if opened.Reference != "SER-1" {
		t.Fatalf("reference = %q", opened.Reference)
	}
	if localSerialBaud(ctx, endpoint, opened.Reference) != 0 || localSerialBaud(ctx, endpoint+"-other", opened.ID) != 0 {
		t.Fatal("display lookup accepted a short reference or mismatched Host path")
	}
	shared := startSSHPTYProcess(t, []string{"attach", opened.Reference, "--endpoint", endpoint})
	shared.wait(0, " Linux Debug ")
	shared.wait(0, " SER-1")
	shared.wait(0, label)
	if _, err := io.WriteString(master, strings.Repeat("line\r\n", 50)+"last-line\r\n"); err != nil {
		t.Fatal(err)
	}
	shared.wait(0, "last-line")
	start := len(shared.output.String())
	shared.write("\x1dn=console\r")
	shared.wait(start, "console")
	shared.write("s")
	shared.wait(start, "Save this connection?")
	shared.write("y")
	shared.wait(start, "Saved")
	shared.write("\x1b")
	shared.wait(start, " console ")
	if got := application.ListSessions(); len(got) != 1 || got[0].Metadata.Label != "console" {
		t.Fatal("rename did not reach Host")
	}
	saved, err := config.Load(local)
	if err != nil || saved.Serial.Profiles["console"].BaudRate != 9600 || saved.Serial.Profiles["console"].Port != port {
		t.Fatalf("saved requested instead of live settings: %+v, %v", saved.Serial, err)
	}
	checkSharedBaudMenu(t, ctx, application, endpoint, opened, slave, shared, local)
	shared.write("\x1dq")
	shared.waitExit(true)
	shared.wait(0, "\x1b[r\x1b[36;1H\x1b[2K")
	if _, err := application.CloseSession(opened.ID); err != nil {
		t.Fatal(err)
	}
	if localSerialBaud(ctx, endpoint, opened.ID) != 0 {
		t.Fatal("closed Session still reported a rate")
	}
}
