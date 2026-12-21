package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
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

// TestProxyPinFailureDiagnostics keeps unrelated failures out of the upgrade path.
func TestProxyPinFailureDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		instance string
		want     string
	}{
		{"unauthorized", http.StatusUnauthorized, "", "401 Unauthorized"},
		{"wrong route", http.StatusNotFound, "", "could not be verified"},
		{"replaced", http.StatusConflict, "replacement", "Host changed"},
		{"unexpected instance", http.StatusOK, "replacement", "Host changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(instanceHeader) != "original" {
					t.Error("missing instance pin")
				}
				if tc.instance != "" {
					w.Header().Set(instanceHeader, tc.instance)
				}
				http.Error(w, "untrusted response", tc.status)
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _, err := connectPinnedMCP(ctx, srv.URL, "test-token", "original")
			if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, incompatibleHostError{}) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestSharedProxyLazyDiscoveryAndForwarding(t *testing.T) {
	testSharedProxy(t, false)
}

// TestSharedProxyRejectsLegacyHost checks startup and tool calls over MCP.
func TestSharedProxyRejectsLegacyHost(t *testing.T) {
	testSharedProxy(t, true)
}

func testSharedProxy(t *testing.T, legacy bool) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME", "CHANNELTERM_HOST_CONFIG_DIR"} {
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
		if tool.Name == "host_start" && (tool.InputSchema == nil || tool.OutputSchema == nil || tool.Annotations == nil || tool.Annotations.ReadOnlyHint) {
			t.Fatal("invalid local host_start metadata")
		}
		names[tool.Name] = true
	}
	for _, name := range []string{"host_start", "terminal_list_sessions", "terminal_open_ssh", "terminal_open_serial", "terminal_list_serial_profiles", "terminal_list_ssh_targets", "debug_start"} {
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
	// v0.5.0 answers authenticated host-info but does not pin MCP requests.
	var op http.Handler = localOperatorHandler(ctx, a, cert, token, record.Path, cancel, record, h)
	if !legacy {
		op = &hostOperator{Handler: op, record: record}
	}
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
	if legacy {
		for _, name := range []string{"host_start", "terminal_list_sessions", "terminal_list_serial_profiles"} {
			res, err := client.CallTool(ctx, &protocol.CallToolParams{Name: name})
			if err != nil || !res.IsError {
				t.Errorf("%s should report a tool error: %+v %v", name, res, err)
				continue
			}
			failure := res.StructuredContent.(map[string]any)["error"].(map[string]any)
			message, _ := failure["message"].(string)
			if failure["code"] != "host_incompatible" || failure["tool"] != name ||
				!strings.Contains(message, "upgrade") || !strings.Contains(message, "reload shared stdio") {
				t.Errorf("%s: %+v", name, failure)
			}
		}
		// Another process may have started a legacy Host while a user was
		// approving startup. The listener is already bound by this test.
		if err := runHostConfig([]string{"set", "listen", record.Address}, io.Discard); err != nil {
			t.Fatal(err)
		}
		if err := runHostConfig([]string{"set", "path", record.Path}, io.Discard); err != nil {
			t.Fatal(err)
		}
		proxy := &sharedProxy{endpoint: record.endpoint()}
		if err := proxy.StartApproved(ctx, proxy.endpoint); !errors.Is(err, incompatibleHostError{}) {
			t.Fatalf("legacy Host won launch race: %v", err)
		}
		return
	}
	res, err := client.CallTool(ctx, &protocol.CallToolParams{Name: "host_start"})
	if err != nil || res.IsError {
		t.Fatalf("existing Host needs no launch: %+v %v", res, err)
	}
	res, err = client.CallTool(ctx, &protocol.CallToolParams{Name: "terminal_list_sessions"})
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

// TestSharedProxyReplacementBeforeFirstTool switches the control and MCP
// identities together, keeping the same listener and stdio proxy throughout.
func TestSharedProxyReplacementBeforeFirstTool(t *testing.T) {
	isolateOverview(t)
	const token = "test-proxy-token"
	t.Setenv(httpAuthTokenEnvVar, token)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cert, err := localSSHTLS()
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	defer manager.Close()
	a, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}

	var writes atomic.Int32
	// Fail the first discovery and hold the second open while other calls run.
	var listAttempts atomic.Int32
	listing := make(chan struct{})
	release := make(chan struct{}, 1)
	upstream := protocol.NewServer(&protocol.Implementation{Name: "test", Version: "1"}, nil)
	schema := map[string]any{"type": "object"}
	upstream.AddTool(&protocol.Tool{Name: "terminal_write", InputSchema: schema}, func(context.Context, *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
		writes.Add(1)
		return &protocol.CallToolResult{}, nil
	})
	upstream.AddTool(&protocol.Tool{Name: "terminal_list_sessions", InputSchema: schema}, func(ctx context.Context, _ *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
		if listAttempts.Add(1) == 1 {
			return &protocol.CallToolResult{IsError: true}, nil
		}
		close(listing)
		select {
		case <-release:
			return &protocol.CallToolResult{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	mcp := protocol.NewStreamableHTTPHandler(func(*http.Request) *protocol.Server { return upstream }, &protocol.StreamableHTTPOptions{Stateless: true})
	var current atomic.Pointer[http.ServeMux]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current.Load().ServeHTTP(w, r)
	}))
	defer server.Close()
	defer close(release)
	startHost := func() {
		record := newHostRecord(server.Listener.Addr().String(), "/mcp")
		mux := http.NewServeMux()
		mux.Handle(sshControlPath, localOperatorHandler(ctx, a, cert, token, record.Path, cancel, record, nil))
		mux.Handle(record.Path, requireBearerToken(token, pinHostInstance(record.Instance, mcp)))
		current.Store(mux)
	}
	p := &sharedProxy{endpoint: server.URL + "/mcp"}
	checkStartup := func() {
		t.Helper()
		if _, running, err := p.CheckStartup(ctx); err != nil || !running {
			t.Fatalf("check startup: running=%v, err=%v", running, err)
		}
	}
	call := func(name string) (*protocol.CallToolResult, error) {
		return p.forward(ctx, &protocol.CallToolRequest{Params: &protocol.CallToolParamsRaw{Name: name}})
	}
	blockedWrite := func() {
		t.Helper()
		res, err := call("terminal_write")
		if err != nil || !res.IsError || writes.Load() != 0 {
			t.Fatalf("expected host_changed without dispatch, got %+v, %v, writes=%d", res, err, writes.Load())
		}
		content, _ := res.StructuredContent.(map[string]any)
		failure, _ := content["error"].(map[string]any)
		if failure["code"] != "host_changed" {
			t.Fatalf("expected host_changed, got %+v", res)
		}
	}

	startHost()
	checkStartup()
	startHost()
	blockedWrite()
	checkStartup()
	blockedWrite()
	if res, err := call("terminal_list_sessions"); err != nil || !res.IsError {
		t.Fatalf("expected failed discovery: %+v, %v", res, err)
	}
	blockedWrite()
	done := make(chan error, 1)
	go func() {
		res, err := call("terminal_list_sessions")
		if err == nil && res.IsError {
			err = errors.New("discovery failed")
		}
		done <- err
	}()
	select {
	case <-listing:
	case err := <-done:
		t.Fatalf("discovery returned early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkStartup()
	blockedWrite()
	release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if res, err := call("terminal_write"); err != nil || res.IsError || writes.Load() != 1 {
		t.Fatalf("write after discovery: %+v, %v, writes=%d", res, err, writes.Load())
	}
}

func TestOfflineProxyDoesNotStartFromOrdinaryTools(t *testing.T) {
	isolateOverview(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := runHostConfig([]string{"set", "listen", address}, io.Discard); err != nil {
		t.Fatal(err)
	}
	p := &sharedProxy{endpoint: configuredHostEndpoint(), instance: "previous"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, name := range []string{"terminal_list_sessions", "terminal_read", "terminal_open_serial", "terminal_write"} {
		req := &protocol.CallToolRequest{Params: &protocol.CallToolParamsRaw{Name: name}}
		result, err := p.forward(ctx, req)
		if err != nil || !result.IsError || !p.requireList {
			t.Fatalf("%s: %+v %v", name, result, err)
		}
		failure := result.StructuredContent.(map[string]any)["error"].(map[string]any)
		if failure["code"] != "host_offline" {
			t.Fatal(failure)
		}
	}
	endpoint, running, err := p.CheckStartup(ctx)
	if err != nil || running || endpoint != p.endpoint {
		t.Fatal(endpoint, running, err)
	}
	if err := runHostConfig([]string{"set", "path", "/changed"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := p.StartApproved(ctx, endpoint); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal("approval survived endpoint change", err)
	}
	if _, _, err := p.CheckStartup(ctx); err == nil {
		t.Fatal("custom endpoint accepted")
	}
	if _, err := inspectHost(ctx, p.endpoint); !hostConnectionRefused(err) {
		t.Fatal("offline endpoint changed", err)
	}
}
