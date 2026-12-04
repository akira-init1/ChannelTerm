package command

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAgentActivityThroughHostAndCLI(t *testing.T) {
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	a, aToken, err := store.AddAgent("private", "Same Name")
	if err != nil {
		t.Fatal(err)
	}
	b, bToken, err := store.AddAgent("private", "Same Name")
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	t.Cleanup(func() { _ = manager.Close() })
	shared := newAttachTestTransport()
	makeSession := func(id string, transport *attachTestTransport) *session.Core {
		t.Helper()
		board, err := session.New(id, transport)
		if err != nil {
			t.Fatal(err)
		}
		if err := manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: id}); err != nil {
			t.Fatal(err)
		}
		return board
	}
	board := makeSession("shared-board", shared)
	catalog := config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	saved, err := catalog.Create(t.Context(), "shared", "serial", board.ID(), 0)
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := manager.Reference(board.ID())
	generation, _ := manager.RegistrationIdentity(board.ID(), ref)
	path := filepath.Join(t.TempDir(), "config.toml")
	rule := config.TerminalAccessRule{ChannelTarget: config.ChannelTarget{Endpoint: saved.Endpoint}, Read: map[string]string{
		a.ID: config.CredentialGenerationTag(aToken), b.ID: config.CredentialGenerationTag(bToken),
	}}
	if err := config.Save(path, config.File{TerminalAccess: map[string]config.TerminalAccessRule{saved.ID: rule}}); err != nil {
		t.Fatal(err)
	}
	makeSession("other-board", newAttachTestTransport())
	application, err := app.New(app.Dependencies{Manager: manager, Devices: newTestDeviceRegistry(t), Catalog: catalog, ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := application.ManageMasterValve(testManagementContext(t), "open"); err != nil {
		t.Fatal(err)
	}
	registry, err := newMCPRegistryForApplication(application)
	if err != nil {
		t.Fatal(err)
	}
	human := testManagementContext(t)
	if err := application.BindSavedChannel(human, saved.ID, board.ID(), generation); err != nil {
		t.Fatal(err)
	}
	if err := application.ReloadChannelTerminalAccess(human, saved.ID); err != nil {
		t.Fatal(err)
	}
	grantTestSessionAccess(t, application, "other-board", a.ID, aToken, "read")
	grantTestSessionAccess(t, application, "other-board", b.ID, bToken, "read")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(ctx, registry, listener, "/mcp", store, false, io.Discard, true, guiapi.NewHandler(application), application)
	}()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	base := "http://" + listener.Addr().String()
	connect := func(token string) *protocol.ClientSession {
		t.Helper()
		transport, err := newBearerTokenTransport(base+"/mcp", token)
		if err != nil {
			t.Fatal(err)
		}
		sdk := protocol.NewClient(&protocol.Implementation{Name: "activity-test", Version: "test"}, nil)
		s, err := sdk.Connect(ctx, &protocol.StreamableClientTransport{
			Endpoint: base + "/mcp", DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: transport},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	alpha, beta := connect(aToken), connect(bToken)
	client := &http.Client{Timeout: 2 * time.Second}
	activity := base + guiapi.AgentActivityPath
	query := func(suffix string) guiapi.AgentActivityReply {
		t.Helper()
		snapshot, err := queryAgentActivity(ctx, client, activity+suffix, operator)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	if _, err := queryAgentActivity(ctx, client, activity, aToken); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("Agent query should be forbidden: %v", err)
	}
	if _, err := queryAgentActivity(ctx, client, activity, "wrong-token"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("Unknown token should be unauthorized: %v", err)
	}
	if _, err := queryAgentActivity(ctx, client, activity+"?limit=201", operator); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("oversized query was accepted: %v", err)
	}
	call := func(s *protocol.ClientSession, name string, args map[string]any) *protocol.CallToolResult {
		t.Helper()
		result, err := s.CallTool(ctx, &protocol.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := call(alpha, "terminal_list_sessions", map[string]any{}); result.IsError {
		t.Fatal("list failed")
	}
	initial := query("")
	if len(initial.Agents) != 2 || len(initial.Recent) != 1 || len(initial.Uses) != 0 || initial.Recent[0].SessionID != "" ||
		initial.Recent[0].OperationDetails.Count == nil || *initial.Recent[0].OperationDetails.Count != 2 {
		t.Fatalf("global call was not recorded correctly: %+v", initial)
	}

	wait := func(waitCtx context.Context, s *protocol.ClientSession, name string, args map[string]any) <-chan error {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			result, err := s.CallTool(waitCtx, &protocol.CallToolParams{Name: name, Arguments: args})
			if err == nil && result.IsError {
				err = app.ErrSessionNotFound
			}
			done <- err
		}()
		return done
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sharedA := wait(ctx, alpha, "terminal_wait", map[string]any{"session_id": "shared-board", "cursor": 0, "max_bytes": 512, "timeout_ms": 10000})
	sharedB := wait(ctx, beta, "terminal_wait", map[string]any{"session_id": "shared-board", "cursor": 0, "timeout_ms": 10000})
	otherA := wait(cancelCtx, alpha, "terminal_wait", map[string]any{"session_id": "other-board", "cursor": 0, "timeout_ms": 10000})
	transfer := wait(ctx, beta, "terminal_wait_file_transfer", map[string]any{"session_id": "shared-board", "cursor": 0, "transfer_id": "fixture-transfer", "timeout_ms": 10000})
	poll := func(condition func(guiapi.AgentActivityReply) bool) guiapi.AgentActivityReply {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			state := query("")
			if condition(state) {
				return state
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("activity condition did not become visible")
		return guiapi.AgentActivityReply{}
	}
	poll(func(s guiapi.AgentActivityReply) bool {
		return len(s.Running) == 4 && len(s.Uses) == 3
	})
	if s := query("?channel_id=" + saved.ID + "&status=running"); len(s.Running) != 3 || len(s.Recent) != 0 || len(s.Uses) != 2 {
		t.Fatalf("combined filter returned wrong activity: %+v", s)
	}
	if s := query("?agent_id=" + b.ID); len(s.Running) != 2 || len(s.Uses) != 1 {
		t.Fatalf("same-type registrations were conflated: %+v", s)
	}
	board.PublishEvent(session.Event{Type: session.EventFileTransferProgress, Metadata: map[string]any{
		"transfer_id": "different-transfer", "transferred": int64(4999), "total": int64(5000),
	}})
	board.PublishEvent(session.Event{Type: session.EventFileTransferProgress, Metadata: map[string]any{
		"transfer_id": "fixture-transfer", "transferred": int64(35), "total": int64(100), "current_file": "secret-filename",
	}})
	poll(func(s guiapi.AgentActivityReply) bool {
		for _, row := range s.Running {
			if row.ToolName == "terminal_wait_file_transfer" && row.Progress.Bytes == 35 {
				return true
			}
		}
		return false
	})
	cancel()
	shared.emit([]byte("secret-terminal-payload"))
	board.PublishEvent(session.Event{Type: session.EventFileTransferCancelled, Metadata: map[string]any{
		"transfer_id": "fixture-transfer", "lease_released": true,
	}})
	for _, result := range []<-chan error{sharedA, sharedB, transfer} {
		if err := <-result; err != nil {
			t.Fatal(err)
		}
	}
	if err := <-otherA; err == nil {
		t.Fatal("caller should observe cancellation")
	}
	if r := call(beta, "terminal_wait", map[string]any{"session_id": "other-board", "cursor": 0, "timeout_ms": 20}); !r.IsError {
		t.Fatal("wait should time out")
	}
	if r := call(alpha, "terminal_read", map[string]any{"session_id": "missing-secret-target"}); !r.IsError {
		t.Fatal("missing Session should fail")
	}
	snapshot := poll(func(s guiapi.AgentActivityReply) bool { return len(s.Recent) == 7 && len(s.Running) == 0 })
	counts := map[app.AgentCallStatus]int{}
	for _, row := range snapshot.Recent {
		counts[row.Status]++
		if row.Status == app.AgentCallFailed && (row.SessionID != "" || row.ChannelID != "") {
			t.Fatalf("unresolved target was recorded: %+v", row)
		}
	}
	if counts[app.AgentCallCompleted] != 4 || counts[app.AgentCallFailed] != 1 || counts[app.AgentCallCancelled] != 1 || counts[app.AgentCallTimeout] != 1 {
		t.Fatalf("unexpected call outcomes: %v", counts)
	}
	t.Setenv(httpAuthTokenEnvVar, operator)
	var out bytes.Buffer
	if err := runAgent(ctx, []string{"activity", "--endpoint", base, "--agent", a.ID, "--session", "shared-board", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Bytes()) == 0 || !strings.Contains(out.String(), a.ID) || strings.Contains(out.String(), aToken) {
		t.Fatal("CLI snapshot missing the subject or exposing a credential")
	}
	var filtered guiapi.AgentActivityReply
	if err := json.Unmarshal(out.Bytes(), &filtered); err != nil || len(filtered.Recent) != 1 || filtered.Recent[0].AgentID != a.ID {
		t.Fatalf("CLI and Host filters disagreed: %+v (%v)", filtered, err)
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{operator, aToken, bToken, "secret-terminal-payload", "secret-filename", "missing-secret-target", "fixture-transfer"} {
		if bytes.Contains(payload, []byte(secret)) {
			t.Fatal("snapshot exposed data outside its allowlist")
		}
	}
}

func TestAgentActivityWatchStopsOnInterrupt(t *testing.T) {
	interrupts := make(chan os.Signal, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"observed_at":"2026-11-29T00:00:00Z","agents":[],"running":[],"recent":[],"uses":[]}`)
	})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	t.Setenv(httpAuthTokenEnvVar, "test-credential")
	out := activityInterruptWriter{interrupts: interrupts}
	if err := RunWithInterrupts(t.Context(), []string{"agent", "activity", "--endpoint", "http://" + listener.Addr().String(), "--watch", "--json"}, strings.NewReader(""), out, io.Discard, interrupts); err != nil {
		t.Fatalf("interrupted monitoring should exit cleanly: %v", err)
	}
}

func TestAgentActivityReadsExistingLocalCredentialOnly(t *testing.T) {
	directory := t.TempDir()
	t.Setenv(config.HostConfigDirectoryEnv, directory)
	t.Setenv(httpAuthTokenEnvVar, "")
	var output bytes.Buffer
	if err := runAgent(t.Context(), []string{"activity", "--json"}, nil, &output); err == nil {
		t.Fatal("missing local Host should report an error")
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("activity command bootstrapped a Host identity: %v (%v)", entries, err)
	}
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	want, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	got, err := config.ReadLocalManagementToken()
	if err != nil || got != want {
		t.Fatal("did not read the existing management credential", err)
	}
}

type activityInterruptWriter struct{ interrupts chan<- os.Signal }

func (w activityInterruptWriter) Write(p []byte) (int, error) {
	w.interrupts <- os.Interrupt
	return len(p), nil
}
