package command

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFileInterruptedCLIObservesAndAcknowledgesOneLocalRecord(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	s, err := config.DefaultTransferInterruptions()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "FT-AAAAAAAAAAAAAAAAAAAAAAAAAA"
	if err := os.WriteFile(filepath.Join(s.Directory, id+".pending"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	call := func(args ...string) error {
		out.Reset()
		return Run(t.Context(), append([]string{"file", "interrupted"}, args...), nil, &out, io.Discard)
	}
	if err := call(); err != nil || !strings.Contains(out.String(), id) || !strings.Contains(out.String(), "unknown") {
		t.Fatal(out.String(), err)
	}
	if err := call("acknowledge", "../other"); err == nil {
		t.Fatal("accepted invalid record selector")
	}
	if err := call("acknowledge", id); err != nil {
		t.Fatal(err)
	}
	if err := call(); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatal(out.String(), err)
	}
}

func TestFileReloadThroughHostPreservesConnectedMCPSessions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	manager := session.NewManager()
	defer manager.Close()
	for _, kind := range []string{"serial", "ssh"} {
		board, err := session.New("live-"+kind, newAttachTestTransport())
		if err != nil {
			t.Fatal(err)
		}
		if err := manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: kind, Endpoint: kind}); err != nil {
			t.Fatal(err)
		}
	}
	a, err := app.New(app.Dependencies{Manager: manager, ConfigPath: path, Devices: newTestDeviceRegistry(t)})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := newMCPRegistryForApplication(a)
	if err != nil {
		t.Fatal(err)
	}
	store := config.ClientStore{Path: filepath.Join(dir, "clients.json")}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	identity, agent, err := store.AddAgent("private", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAllowed(identity.ID, true); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(ctx, registry, listener, "/custom", store, false, io.Discard, true, guiapi.NewHandler(a), a)
	}()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	endpoint := "http://" + listener.Addr().String() + "/custom"
	transport, err := newBearerTokenTransport(endpoint, agent)
	if err != nil {
		t.Fatal(err)
	}
	client := protocol.NewClient(&protocol.Implementation{Name: "reload-test", Version: "test"}, nil)
	peer, err := client.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: transport}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	list := func() []mcpListedSession {
		t.Helper()
		var result struct {
			Sessions []mcpListedSession `json:"sessions"`
		}
		if err := callMCPTool(ctx, peer, "terminal_list_sessions", map[string]any{}, &result); err != nil {
			t.Fatal(err)
		}
		return result.Sessions
	}
	before := list()
	if len(before) != 2 {
		t.Fatalf("expected two live Sessions: %+v", before)
	}
	if err := config.Save(path, config.File{FileTransfer: config.FileTransfer{Root: t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	reload := func(token string) error {
		t.Helper()
		t.Setenv(httpAuthTokenEnvVar, token)
		return Run(ctx, []string{"file", "reload", "--endpoint", endpoint}, nil, io.Discard, io.Discard)
	}
	if err := reload(agent); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("write-enabled Agent reload: %v", err)
	}
	if err := reload("invalid-token"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("unauthenticated reload: %v", err)
	}
	if err := reload(operator); err != nil {
		t.Fatal(err)
	}
	if after := list(); !reflect.DeepEqual(before, after) {
		t.Fatalf("Session registrations changed: before %+v after %+v", before, after)
	}
	if err := config.Save(path, config.File{FileTransfer: config.FileTransfer{Root: "relative"}}); err != nil {
		t.Fatal(err)
	}
	if err := reload(operator); err == nil || !strings.Contains(err.Error(), "validate") {
		t.Fatalf("invalid candidate: %v", err)
	}
}

func TestFileReloadRejectsClientSuppliedConfiguration(t *testing.T) {
	handler := guiapi.NewHandler(nil) // these requests must be rejected before dispatch
	for _, tc := range []struct {
		method, query, body, origin string
		status                      int
	}{
		{"GET", "", "", "", 405},
		{"POST", "?config=other.toml", "", "", 400},
		{"POST", "", `{"file_transfer":{"root":"/"}}`, "", 400},
		{"POST", "", "", "https://example.invalid", 403},
	} {
		req := httptest.NewRequest(tc.method, guiapi.FileTransferReloadPath+tc.query, bytes.NewBufferString(tc.body))
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%+v: HTTP %d", tc, w.Code)
		}
	}
	w := httptest.NewRecorder()
	guiapi.NewSSHHostHandler(nil).ServeHTTP(w, httptest.NewRequest("POST", guiapi.FileTransferReloadPath, nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreground SSH Host exposed reload: HTTP %d", w.Code)
	}
}
