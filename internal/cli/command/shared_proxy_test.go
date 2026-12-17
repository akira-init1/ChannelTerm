package command

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestInitSharedStdio(t *testing.T) {
	a := &fakeInitAdapter{id: "codex", detected: true}
	err := runInitWithAdapters([]string{"--mcp", "--endpoint", "37999"}, strings.NewReader("3\n"), new(bytes.Buffer), []initmcp.Adapter{a}, func() (string, error) { t.Fatal("unexpected credential access"); return "", nil })
	if err != nil || a.installedEndpoint.Transport != initmcp.TransportStdio || !slices.Equal(a.installedEndpoint.Args, []string{"mcp", "--transport", "stdio", "--shared", "--endpoint", "http://127.0.0.1:37999/mcp"}) {
		t.Fatal(a.installedEndpoint, err)
	}
	for _, args := range [][]string{{"--shared", "--listen", "127.0.0.1:0"}, {"--shared", "--transport", "http"}, {"--shared", "--endpoint", "http://192.0.2.1:1234/mcp"}, {"--shared", "--stop"}} {
		if err := runMCP(context.Background(), args, io.Discard); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestProxyRejectsReplacementBeforeDispatch(t *testing.T) {
	req := httptest.NewRequest("POST", "/mcp", nil)
	req.Header.Set(instanceHeader, "old")
	rec := httptest.NewRecorder()
	pinHostInstance("new", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("stale call executed") })).ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatal(rec.Code)
	}
}

func TestSharedProxyLazyDiscoveryAndForwarding(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(key, home)
	}
	const token = "test-proxy-token"
	t.Setenv(httpAuthTokenEnvVar, token)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	record := newHostRecord(listener.Addr().String(), "/test")
	left, right := protocol.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- runSharedProxy(ctx, record.endpoint(), left) }()
	client, err := protocol.NewClient(&protocol.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, right, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	listed, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	for _, name := range []string{"terminal_list_sessions", "terminal_open_ssh", "terminal_open_serial", "terminal_list_serial_profiles", "terminal_list_ssh_targets", "debug_start"} {
		if !names[name] {
			t.Fatal("missing", name)
		}
	}
	// Only now start the upstream server. Tool discovery cannot rely on it.
	manager := session.NewManager()
	defer manager.Close()
	a, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := registryForApplication(a)
	if err != nil {
		t.Fatal(err)
	}
	if err = registerLocalTools(registry, a, record.endpoint()); err != nil {
		t.Fatal(err)
	}
	cert, err := localSSHTLS()
	if err != nil {
		t.Fatal(err)
	}
	h := newHostLifetime(a, config.Host{}, "manual")
	op := &hostOperator{Handler: localOperatorHandler(ctx, a, cert, token, record.Path, cancel, record, h), record: record}
	stopped := make(chan error, 1)
	go func() {
		stopped <- serveMCPHTTP(ctx, registry, listener, record.Path, token, false, io.Discard, false, op)
	}()
	defer func() {
		http.DefaultClient.CloseIdleConnections()
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	res, err := client.CallTool(ctx, &protocol.CallToolParams{Name: "terminal_list_sessions"})
	if err != nil || res.IsError || res.StructuredContent == nil {
		t.Fatalf("list: %+v %v", res, err)
	}
	res, err = client.CallTool(ctx, &protocol.CallToolParams{Name: "terminal_read", Arguments: map[string]string{"session_id": "absent"}})
	if err != nil || !res.IsError || res.StructuredContent == nil {
		t.Fatalf("error result lost: %+v %v", res, err)
	}
	client.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
