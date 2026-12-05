package command

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestAgentAccessUsesExactSelectors exercises the local CLI without a console.
func TestAgentAccessUsesExactSelectors(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	codex, token := addAccessTestAgent(t, store, "Codex")
	duplicate, _ := addAccessTestAgent(t, store, "Codex")
	other, _ := addAccessTestAgent(t, store, "Board agent")
	if _, err := store.RevokeAgent(duplicate.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "AGENT_NAME_OR_ID --write or --read-only"},
		{[]string{"Codex", "--write"}, "multiple Agents"},
		{[]string{"Code", "--write"}, "exact display name"},
		{[]string{"codex", "--write"}, "exact display name"},
		{[]string{codex.ID[:12], "--write"}, "full ID"},
		{[]string{codex.ID, "--write", "--read-only"}, "exactly one"},
		{[]string{codex.ID, "--write=false"}, "exactly one"},
		{[]string{codex.ID}, "exactly one"},
		{[]string{"--write"}, "exactly one"},
	} {
		args := append([]string{"agent", "access"}, tc.args...)
		if err := Run(t.Context(), args, strings.NewReader("yes\n"), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", args, err, tc.want)
		}
	}
	identity, ok, err := store.Authenticate(token)
	if err != nil || !ok || identity.WriteAllowed {
		t.Fatal("invalid selectors changed an Agent grant", err)
	}
	for _, args := range [][]string{
		{"agent", "access", codex.ID, "--write"},
		{"agent", "access", "--write", "Board agent"},
		{"agent", "access", "Board agent", "--read-only"},
	} {
		if err := Run(t.Context(), args, nil, io.Discard, io.Discard); err != nil {
			t.Fatal(args, err)
		}
	}
	var output bytes.Buffer
	if err := Run(t.Context(), []string{"agent", "list"}, nil, &output, io.Discard); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Agents []struct {
			config.AgentIdentity
			WriteAllowed *bool `json:"write_allowed"`
		}
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || len(result.Agents) != 3 || strings.Contains(output.String(), token) {
		t.Fatalf("invalid public Agent list: %v", err)
	}
	want := map[string]struct {
		write  bool
		status string
	}{
		codex.ID:     {true, "active"},
		duplicate.ID: {false, "revoked"},
		other.ID:     {false, "active"},
	}
	for _, row := range result.Agents {
		expected, ok := want[row.ID]
		if !ok || row.WriteAllowed == nil || *row.WriteAllowed != expected.write || row.Status != expected.status {
			t.Fatalf("unexpected Agent list row: %+v", row)
		}
		delete(want, row.ID)
	}
}

// TestAgentAccessUpdatesLiveHostPermission exercises the same management route
// as the GUI and keeps one MCP client connected with its original credential.
func TestAgentAccessUpdatesLiveHostPermission(t *testing.T) {
	ctx := t.Context()
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	local, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	_, localToken := addAccessTestAgent(t, local, "Codex")
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, token := addAccessTestAgent(t, store, "Codex")
	_, otherToken := addAccessTestAgent(t, store, "Another agent")
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	host := newAttachTestHost(t)
	defer host.close()
	mux := http.NewServeMux()
	mux.Handle(guiapi.SessionAccessPath, guiapi.SessionAccessHandler(host.application, store))
	mux.Handle(guiapi.CollaborationPath, guiapi.CollaborationHandler(host.application, store))
	credentials := app.NewHostCredentials(store)
	mux.Handle(guiapi.AgentsPath, guiapi.AgentHandler(credentials))
	mux.Handle("/mcp", host.server.Config.Handler)
	server := httptest.NewServer(requireClientToken(credentials, mux))
	defer server.Close()
	endpoint := server.URL + "/mcp"

	transport, err := newBearerTokenTransport(endpoint, token)
	if err != nil {
		t.Fatal(err)
	}
	client := protocol.NewClient(&protocol.Implementation{Name: "agent-access-test", Version: "test"}, nil)
	connected, err := client.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: endpoint, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: transport}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := newInstanceMCPClient(ctx, connected, endpoint)
	if err != nil {
		connected.Close()
		t.Fatal(err)
	}
	defer peer.Close()
	checkWrite := func(wantDenied bool) {
		t.Helper()
		result, err := peer.CallTool(ctx, &protocol.CallToolParams{
			Name: "terminal_write", Arguments: map[string]any{"session_id": "board", "data": "test\n"},
		})
		// CLI proof acquisition conceals an ungranted registration before
		// the write is sent. A later admission can still deny the write.
		if wantDenied && err != nil && (strings.Contains(err.Error(), app.ErrSessionNotFound.Error()) || strings.Contains(err.Error(), app.ErrClientPermissionDenied.Error())) {
			return
		}
		if err != nil || result.IsError != wantDenied {
			t.Fatalf("terminal_write: want denied=%t, got %+v, %v", wantDenied, result, err)
		}
		if wantDenied {
			details, err := json.Marshal(result.StructuredContent)
			if err != nil || !bytes.Contains(details, []byte(`"code":"permission_denied"`)) {
				t.Fatalf("unexpected denial: %s (%v)", details, err)
			}
		}
	}
	access := func(mode string) error {
		return Run(ctx, []string{"agent", "access", "--endpoint", endpoint, "Codex", mode}, nil, io.Discard, io.Discard)
	}
	checkWrite(true)
	t.Setenv(httpAuthTokenEnvVar, token)
	if err := access("--write"); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatal("Agent credential reached management", err)
	}
	checkWrite(true)
	t.Setenv(httpAuthTokenEnvVar, operator)
	if err := access("--write"); err != nil {
		t.Fatal(err)
	}
	checkWrite(true) // A Host-wide ceiling alone cannot authorize this Session.
	generation := host.application.ListSessions()[0].Generation
	resourceAccess := func(action string) {
		t.Helper()
		args := []string{"agent", "session-access", "--endpoint", endpoint, "write", action, "board", generation, agent.ID}
		if action == "grant" {
			args = append(args, config.CredentialGenerationTag(token))
		}
		if err := Run(ctx, args, nil, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	resourceAccess("grant")
	approve := func() {
		t.Helper()
		checkWrite(true)
		if err := Run(ctx, []string{"collab", "start", "--endpoint", endpoint, "--agent", agent.ID, "--session", "board", "--registration", generation, "--effects", "terminal.write"}, nil, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	approve()
	checkWrite(false)
	resourceAccess("revoke")
	checkWrite(true)
	resourceAccess("grant")
	approve()
	checkWrite(false)
	snapshot, err := manageAgent(ctx, endpoint, app.AgentRequest{Action: "list"})
	if err != nil || snapshot.Agents == nil || len(snapshot.Agents) != 2 ||
		snapshot.Agents[0].ID != agent.ID || !snapshot.Agents[0].WriteAllowed || snapshot.Agents[1].WriteAllowed {
		t.Fatalf("GUI permission snapshot: %+v, %v", snapshot, err)
	}
	t.Setenv(httpAuthTokenEnvVar, token)
	if err := access("--read-only"); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatal("Write grant elevated to management", err)
	}
	t.Setenv(httpAuthTokenEnvVar, operator)
	if err := access("--read-only"); err != nil {
		t.Fatal(err)
	}
	checkWrite(true)
	if result, err := peer.CallTool(ctx, &protocol.CallToolParams{Name: "terminal_list_sessions"}); err != nil || result.IsError {
		t.Fatal("existing credential lost read access", err)
	}
	for _, unaffected := range []struct {
		store config.ClientStore
		token string
	}{{local, localToken}, {store, otherToken}} {
		identity, ok, err := unaffected.store.Authenticate(unaffected.token)
		if err != nil || !ok || identity.WriteAllowed {
			t.Fatal("access changed for an unrelated registration", err)
		}
	}
}

// TestAgentManagementRequiresCompleteList covers the list and write workflows
// against a Host that rejects or incompletely describes its permission snapshot.
func TestAgentManagementRequiresCompleteList(t *testing.T) {
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	agent, _ := addAccessTestAgent(t, store, "Codex")
	identity, err := json.Marshal(agent)
	if err != nil {
		t.Fatal(err)
	}
	row := strings.TrimSuffix(string(identity), "}") + `,"write_allowed":false}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"rejected", http.StatusBadRequest, ""},
		{"missing list", http.StatusOK, "{}"},
		{"null list", http.StatusOK, `{"agents":null}`},
		{"missing grant", http.StatusOK, `{"agents":[` + string(identity) + `]}`},
		{"null grant", http.StatusOK, `{"agents":[` + strings.Replace(row, "false}", "null}", 1) + `]}`},
		{"duplicate", http.StatusOK, `{"agents":[` + row + "," + row + `]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var q app.AgentRequest
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Action != "list" {
					t.Errorf("unexpected request: %q, %v", q.Action, err)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			t.Setenv(httpAuthTokenEnvVar, "test-management-credential")
			for i, args := range [][]string{{"agent", "list"}, {"agent", "access", "Codex", "--write"}} {
				var output bytes.Buffer
				if err := Run(t.Context(), append(args, "--endpoint", server.URL), nil, &output, io.Discard); err == nil || output.Len() != 0 || calls.Load() != int32(i+1) {
					t.Fatalf("calls=%d output=%q err=%v", calls.Load(), output.String(), err)
				}
			}
		})
	}
}

func addAccessTestAgent(t *testing.T, store config.ClientStore, name string) (config.AgentIdentity, string) {
	t.Helper()
	agent, token, err := store.AddAgent("codex", name)
	if err != nil {
		t.Fatal(err)
	}
	return agent, token
}
