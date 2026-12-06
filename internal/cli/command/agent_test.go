package command

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	initmcp "github.com/akira-init1/ChannelTerm/internal/init/mcp"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAgentManagementCLIAndHTTPShareOnlyPublicIdentity(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	storeCredentials := app.NewHostCredentials(store)
	server := httptest.NewServer(requireClientToken(storeCredentials, guiapi.AgentHandler(storeCredentials)))
	defer server.Close()
	t.Setenv(httpAuthTokenEnvVar, operator)
	empty, err := manageAgent(t.Context(), server.URL, app.AgentRequest{Action: "list"})
	if err != nil || empty.Agents == nil || len(empty.Agents) != 0 {
		t.Fatalf("empty management list: %+v, %v", empty, err)
	}
	if _, err := manageAgent(t.Context(), server.URL, app.AgentRequest{Action: "list_permissions"}); err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("retired list operation: %v", err)
	}
	path := filepath.Join(t.TempDir(), "issued")
	var output bytes.Buffer
	if err := runAgent(t.Context(), []string{"add", "--endpoint", server.URL, "--name", "Private", "--credential-file", path}, nil, &output); err != nil {
		t.Fatal(err)
	}
	var issued app.AgentResult
	if json.Unmarshal(output.Bytes(), &issued) != nil || issued.Identity == nil || issued.Token != "" {
		t.Fatal("invalid public response")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(data))
	if len(token) != 64 || strings.Contains(output.String(), token) {
		t.Fatal("invalid delivery")
	}
	output.Reset()
	if err := runClients([]string{"grant-ref", issued.Identity.ID}, &output); err != nil || strings.TrimSpace(output.String()) != config.CredentialGenerationTag(token) {
		t.Fatal("incorrect credential issuance reference", err)
	}
	if _, ok, err := store.Authenticate(strings.TrimSpace(output.String())); err != nil || ok {
		t.Fatal("grant reference used as bearer", err)
	}
	output.Reset()
	if err := runAgent(t.Context(), []string{"info", issued.Identity.ID}, nil, &output); err != nil || !strings.Contains(output.String(), issued.Identity.ID) || strings.Contains(output.String(), token) {
		t.Fatal("local and remote identity view differ", err)
	}
	if err := runClients([]string{"grant", issued.Identity.ID}, &output); err != nil {
		t.Fatal(err)
	}
	grants, err := manageAgent(t.Context(), server.URL, app.AgentRequest{Action: "list"})
	if err != nil || grants.Agents == nil || len(grants.Agents) != 1 || !grants.Agents[0].WriteAllowed {
		t.Fatal("management snapshot did not reflect CLI grant", err)
	}
	if _, err := manageAgent(t.Context(), server.URL, app.AgentRequest{Action: "revoke_write", ID: issued.Identity.ID}); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := runClients([]string{"list"}, &output); err != nil {
		t.Fatal(err)
	}
	var listed []config.ClientIdentity
	if err := json.Unmarshal(output.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, registration := range listed {
		if registration.ID == issued.Identity.ID {
			found = true
			if registration.WriteAllowed {
				t.Fatal("CLI retained revoked write grant")
			}
		}
	}
	if !found {
		t.Fatal("revoking device access removed the identity")
	}
	t.Setenv(httpAuthTokenEnvVar, token)
	for _, write := range []bool{false, true} {
		if err := store.SetWriteAllowed(issued.Identity.ID, write); err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"list", "add", "rotate", "remove", "revoke", "grant_write", "revoke_write"} {
			if _, err := manageAgent(t.Context(), server.URL, app.AgentRequest{Action: action, ID: issued.Identity.ID}); err == nil || !strings.Contains(err.Error(), "403") {
				t.Fatal("agent accessed management", action, err)
			}
		}
	}
}

func TestCredentialChangeIdentifiesRetirementAcrossHostsSharingAStore(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(httpAuthTokenEnvVar, operator)
	storeCredentials := app.NewHostCredentials(store)
	first := httptest.NewServer(requireClientToken(storeCredentials, guiapi.AgentHandler(storeCredentials)))
	defer first.Close()
	secondStore := config.ClientStore{Path: store.Path}
	secondStoreCredentials := app.NewHostCredentials(secondStore)
	second := httptest.NewServer(requireClientToken(secondStoreCredentials, guiapi.AgentHandler(secondStoreCredentials)))
	defer second.Close()
	agent, original, err := store.AddAgent("private", "Retirement test")
	if err != nil {
		t.Fatal(err)
	}
	rotate := func(endpoint string) (string, *app.AgentRegistrationChange) {
		t.Helper()
		r, err := manageAgent(t.Context(), endpoint, app.AgentRequest{Action: "rotate", ID: agent.ID})
		if err != nil || r.Token == "" {
			t.Fatal("rotation failed", err)
		}
		return r.Token, r.RegistrationChange
	}
	check := func(change *app.AgentRegistrationChange, retired string) {
		t.Helper()
		if change == nil || change.AgentID != agent.ID || change.RetiredGeneration != retired {
			t.Fatal("registration update did not identify the expected retirement")
		}
	}
	replacement, rotated := rotate(first.URL)
	check(rotated, config.CredentialGenerationTag(original))
	var out bytes.Buffer
	err = runAgent(t.Context(), []string{"revoke", "--endpoint", second.URL, agent.ID}, nil, &out)
	var revoked app.AgentResult
	if err != nil || json.Unmarshal(out.Bytes(), &revoked) != nil || strings.Contains(out.String(), replacement) {
		t.Fatal("invalid public CLI retirement response", err)
	}
	check(revoked.RegistrationChange, config.CredentialGenerationTag(replacement))
	reissued, alreadyRevoked := rotate("")
	check(alreadyRevoked, "")
	removed, err := manageAgent(t.Context(), first.URL, app.AgentRequest{Action: "remove", ID: agent.ID})
	if err != nil {
		t.Fatal(err)
	}
	check(removed.RegistrationChange, config.CredentialGenerationTag(reissued))
}

func TestRotationPreservesPrivateDeliveryWhenRetirementCannotBeConfirmed(t *testing.T) {
	t.Setenv(httpAuthTokenEnvVar, "fixture-management")
	id := "CL-0123456789abcdef0123456789abcdef"
	secret := strings.Repeat("23", 32)
	for _, tc := range []struct {
		name   string
		change any
	}{
		{"missing", nil},
		{"malformed object", []string{"invalid"}},
		{"missing generation", map[string]string{"agent_id": id}},
		{"null generation", map[string]any{"agent_id": id, "retired_generation": nil}},
		{"other identity", &app.AgentRegistrationChange{AgentID: "CL-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{"bad reference", &app.AgentRegistrationChange{AgentID: id, RetiredGeneration: "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				result := map[string]any{"credential": secret}
				if tc.change != nil {
					result["registration_change"] = tc.change
				}
				_ = json.NewEncoder(w).Encode(result)
			}))
			defer host.Close()
			var output bytes.Buffer
			path := filepath.Join(t.TempDir(), "new-credential")
			err := runAgent(t.Context(), []string{"rotate", "--endpoint", host.URL, "--credential-file", path, id}, nil, &output)
			if err == nil || !strings.Contains(err.Error(), "new credential saved") || strings.Contains(err.Error(), secret) || output.Len() != 0 {
				t.Fatal("unconfirmed rotation did not report private delivery safely")
			}
			delivered, err := os.ReadFile(path)
			if err != nil || string(delivered) != secret+"\n" {
				t.Fatal("verified one-time credential lost", err)
			}
		})
	}
}

func TestUpgradeRejectsOldManagementCredentialAcrossHost(t *testing.T) {
	previous := strings.Repeat("ab", 32)
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	data := fmt.Sprintf(`{"version":1,"clients":[{"client_id":"CL-0123456789abcdef0123456789abcdef","name":"Old operator","kind":"user","sha256":"%x"}]}`, sha256.Sum256([]byte(previous)))
	if err := os.WriteFile(store.Path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.LocalClientTokenPath(), []byte(previous), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadOrCreateLocalClientToken(); err == nil {
		t.Fatal("old local management file was silently accepted or replaced")
	}
	if err := os.Remove(store.LocalClientTokenPath()); err != nil {
		t.Fatal(err)
	}
	current, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	_, agentToken, err := store.AddAgent("private", "Existing Agent")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"first start", "restart"} {
		t.Run(phase, func(t *testing.T) {
			verifyHostCredentialAudiences(t, config.ClientStore{Path: store.Path}, current, agentToken, previous)
		})
	}
	after, err := os.ReadFile(store.Path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("starting the Host or checking credentials changed the registrations", err)
	}
}

func verifyHostCredentialAudiences(t *testing.T, store config.ClientStore, current, agent, previous string) {
	t.Helper()
	manager := session.NewManager()
	defer manager.Close()
	board, err := session.New("identity-test-board", newAttachTestTransport())
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(board); err != nil {
		t.Fatal(err)
	}
	registry, err := newMCPRegistry(manager, newTestDeviceRegistry(t))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		desktop := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
		done <- serveMCPHTTP(ctx, registry, listener, "/custom-mcp", store, false, io.Discard, true, desktop, nil)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	base := "http://" + listener.Addr().String()
	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	// Initialize MCP as an operator, then try the retired credentials on that very
	// connection. The stateless Host must authenticate every subsequent request.
	for i, tc := range []struct {
		path, scheme, key string
		want              int
	}{
		{"/operator/custom-mcp", "ChannelTerm-Operator", current, 200},
		{"/custom-mcp", "Bearer", current, 403},
		{"/custom-mcp", "ChannelTerm-Operator", current, 401},
		{"/operator/custom-mcp", "Bearer", current, 401},
		{"/operator/custom-mcp", "ChannelTerm-Operator", agent, 403},
		{guiapi.AgentsPath, "Bearer", agent, 403},
		{"/custom-mcp", "Bearer", previous, 401},
		{"/operator/custom-mcp", "ChannelTerm-Operator", previous, 401},
		{"/operator/custom-mcp", "ChannelTerm-Operator", "ctm_" + previous, 401},
		{guiapi.ReleasePath, "Bearer", previous, 401},
		{guiapi.AgentsPath, "Bearer", previous, 401},
	} {
		reused := false
		trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}
		body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"terminal_list_sessions","arguments":{}}}`
		if i == 0 {
			body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"upgrade-test","version":"1"}}}`
		}
		r, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, base+tc.path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", tc.scheme+" "+tc.key)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := io.ReadAll(response.Body)
		response.Body.Close()
		if i == 0 && !bytes.Contains(reply, []byte(`"protocolVersion"`)) {
			t.Fatal("operator initialization failed", response.StatusCode)
		}
		if err != nil || (i > 0 && !reused) || response.StatusCode != tc.want {
			t.Fatalf("case %d %s: HTTP %d, want %d; reused=%t err=%v", i, tc.path, response.StatusCode, tc.want, reused, err)
		}
	}
	// Exercise the normal CLI with both a fresh operator login and an Agent token
	// issued before startup. The requested MCP address stays the configured one.
	for _, key := range []string{current, agent} {
		t.Setenv(httpAuthTokenEnvVar, key)
		c, _, err := connectMCPClient(ctx, base+"/custom-mcp")
		if err != nil {
			t.Fatal(err)
		}
		var sessions json.RawMessage
		err = callMCPTool(ctx, c, "terminal_list_sessions", map[string]any{}, &sessions)
		c.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if retained, ok := manager.Get(board.ID()); !ok || retained != board || board.State() != session.StateOpen {
		t.Fatal("authentication or disconnect disturbed the live board Session")
	}
}

func TestOperatorTransportDoesNotForwardCredentialToAgentPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/operator/mcp" {
			t.Error("operator client followed redirect to Agent endpoint")
			return
		}
		http.Redirect(w, r, "/mcp", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	transport, err := newTerminalHTTPTransport(server.URL+"/mcp", "ctm_fixture")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: transport}
	response, err := client.Get(transport.origin.String())
	if response != nil {
		response.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "refuse to redirect management authentication") {
		t.Fatal("expected the operator redirect to be rejected", err)
	}
}

// TestAgentRegistrationCLIHelper runs only as a disposable official-CLI stand-in.
func TestAgentRegistrationCLIHelper(t *testing.T) {
	path := os.Getenv("CHANNELTERM_TEST_REGISTRATION_PATH")
	if path == "" {
		return
	}
	i := 0
	for i < len(os.Args) && os.Args[i] != "--" {
		i++
	}
	args := os.Args[i+1:]
	if os.Getenv(httpAuthTokenEnvVar) != "" || len(args) < 1 {
		os.Exit(2)
	}
	if log := os.Getenv("CHANNELTERM_TEST_REGISTRATION_LOG"); log != "" {
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(1)
		}
		fmt.Fprintln(f, args[0])
		if f.Close() != nil {
			os.Exit(1)
		}
	}
	switch args[0] {
	case "version":
		fmt.Print("fixture 1.2.3")
	case "help":
		fmt.Print("--url --bearer-token-env-var")
	case "status":
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			fmt.Print("[]")
		} else if err != nil {
			os.Exit(1)
		} else {
			_, _ = os.Stdout.Write(data)
		}
	case "add", "remove":
		if os.Getenv("CHANNELTERM_TEST_REGISTRATION_FAIL") != "" {
			os.Exit(1)
		}
		if os.Getenv("CHANNELTERM_TEST_REGISTRATION_SKIP_WRITE") == "1" {
			os.Exit(0)
		}
		var rows []map[string]string
		existing, err := os.ReadFile(path)
		if err == nil && json.Unmarshal(existing, &rows) != nil || err != nil && !os.IsNotExist(err) {
			os.Exit(1)
		}
		next := make([]map[string]string, 0, len(rows)+1)
		for _, row := range rows {
			if row["name"] != args[1] {
				next = append(next, row)
			}
		}
		if args[0] == "add" {
			next = append(next, map[string]string{"name": args[1], "url": args[2], "variable": args[3]})
		}
		data, err := json.Marshal(next)
		if err != nil || os.WriteFile(path, data, 0600) != nil {
			os.Exit(1)
		}
	default:
		os.Exit(1)
	}
	os.Exit(0)
}

func TestAutomaticAgentRegistrationVerifiesAndRollsBack(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv(config.HostConfigDirectoryEnv, dir)
	t.Setenv(httpAuthTokenEnvVar, "fixture-management-credential")
	path := filepath.Join(dir, "cli.json")
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_PATH", path)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := initmcp.Product{ID: "codex", Name: "Codex", Commands: map[string][]string{
		"status":         {"-test.run=^TestAgentRegistrationCLIHelper$", "--", "status"},
		"registerBearer": {"-test.run=^TestAgentRegistrationCLIHelper$", "--", "add", "{{name}}", "{{url}}", "{{token_env}}"},
	}}
	p.ReplaceInPlace = true
	p.Commands["remove"] = []string{"-test.run=^TestAgentRegistrationCLIHelper$", "--", "remove", "{{name}}"}
	p.Status.NameField = "name"
	p.Status.Match = map[string]any{"url": "{{url}}", "variable": "{{token_env}}"}
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	run := func() error {
		agents, err := store.AgentPermissions()
		if err != nil {
			return err
		}
		return installHTTPProduct(t.Context(), io.Discard, "", binary, p, agents, nil)
	}
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_FAIL", "1")
	if err := run(); err == nil {
		t.Fatal("failed CLI operation reported success")
	}
	agents, err := store.Agents()
	if err != nil || len(agents) != 0 {
		t.Fatal("failed setup left a credential", err)
	}
	t.Setenv("CHANNELTERM_TEST_REGISTRATION_FAIL", "")
	if err := run(); err != nil {
		t.Fatal(err)
	}
	agents, err = store.Agents()
	if err != nil || len(agents) != 1 {
		t.Fatal("missing registered identity", err)
	}
	before, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(store.Path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("repeat setup changed credentials", err)
	}
	cfg := initmcp.ConfigurationFor(agentEndpoint(""), agents[0].ID)
	name := cfg.Name
	if err := os.WriteFile(path, []byte(`[{"name":"`+name+`","url":"different"},{"name":"other","url":"untouched"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("conflicting registration accepted")
	}
	state, err := p.Registration(t.Context(), binary, cfg)
	if err != nil || state.State != "conflict" || state.Fingerprint == "" {
		t.Fatal("missing reviewable conflict", err)
	}
	if err := p.ChangeRegistration(t.Context(), binary, cfg, "replace-cli", "obsolete"); err == nil {
		t.Fatal("replacement accepted stale review")
	}
	if err := p.ChangeRegistration(t.Context(), binary, cfg, "replace-cli", state.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if err := p.ChangeRegistration(t.Context(), binary, cfg, "remove-cli", ""); err != nil {
		t.Fatal(err)
	}
	remaining, err := os.ReadFile(path)
	if err != nil || string(remaining) != `[{"name":"other","url":"untouched"}]` {
		t.Fatal("unrelated registration changed", err)
	}
}

func TestTwoAgentIdentitiesShareHTTPHostAndIsolateRevocation(t *testing.T) {
	ctx := t.Context()
	host := newAttachTestHost(t)
	defer host.close()
	other, err := session.New("second", newAttachTestTransport())
	if err != nil {
		t.Fatal(err)
	}
	if err := host.manager.Register(other); err != nil {
		t.Fatal(err)
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "agents.json")}
	server := httptest.NewServer(requireClientToken(app.NewHostCredentials(store), host.server.Config.Handler))
	defer server.Close()
	var peers [2]*instanceMCPClient
	var ids [2]string
	for i := range peers {
		id, token, err := store.AddAgent("codex", fmt.Sprintf("Codex %d", i))
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id.ID
		grantTestSessionAccess(t, host.application, "board", id.ID, token, "read", "write")
		if i == 1 {
			grantTestSessionAccess(t, host.application, "second", id.ID, token, "write")
		}
		if err := store.SetWriteAllowed(id.ID, true); err != nil {
			t.Fatal(err)
		}
		transport, err := newBearerTokenTransport(server.URL, token)
		if err != nil {
			t.Fatal(err)
		}
		client := protocol.NewClient(&protocol.Implementation{Name: "same-client", Version: "test"}, nil)
		connected, err := client.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: server.URL, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: transport}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		peers[i], err = newInstanceMCPClient(ctx, connected, server.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer peers[i].Close()
	}
	if err := callMCPTool(ctx, peers[1].ClientSession, "client_instance", map[string]any{"action": "renew", "credential": peers[0].proof}, nil); err == nil {
		t.Fatal("another agent could renew the first agent's instance")
	}
	call := func(ctx context.Context, i int, tool, target string) (*protocol.CallToolResult, error) {
		args := map[string]any{"session_id": target}
		if tool == "terminal_write" {
			args["data"] = fmt.Sprintf("agent-%d\n", i)
		}
		return peers[i].CallTool(ctx, &protocol.CallToolParams{Name: tool, Arguments: args})
	}
	together := func(names, targets [2]string, contention bool) {
		t.Helper()
		var group sync.WaitGroup
		start := make(chan struct{})
		var accepted [2]bool
		for i := range peers {
			group.Go(func() {
				<-start
				r, err := call(ctx, i, names[i], targets[i])
				if err == nil && r != nil && !r.IsError {
					accepted[i] = true
					return
				}
				failure := fmt.Sprint(err, r)
				if !contention || (!strings.Contains(failure, app.ErrControlBusy.Error()) && !strings.Contains(failure, app.ErrControlStale.Error())) {
					t.Errorf("unexpected %s result: %s", names[i], failure)
				}
			})
		}
		close(start)
		group.Wait()
		if !accepted[0] && !accepted[1] {
			t.Fatal("neither request made progress")
		}
	}
	both := [2]string{"board", "board"}
	writes := [2]string{"terminal_write", "terminal_write"}
	reads := [2]string{"terminal_read_activity", "terminal_read_activity"}
	together(writes, [2]string{"board", "second"}, false)
	together(reads, both, false)
	together([2]string{"terminal_read_activity", "terminal_write"}, both, false)
	together(writes, both, true)
	r, err := call(ctx, 0, "terminal_read_activity", "board")
	if err != nil || r.IsError {
		t.Fatal("cannot verify provenance", err)
	}
	data, err := json.Marshal(r.StructuredContent)
	if err != nil || !bytes.Contains(data, []byte(ids[0])) || !bytes.Contains(data, []byte(ids[1])) {
		t.Fatal("missing identity attribution", err)
	}
	if _, err := store.RevokeAgent(ids[0]); err != nil {
		t.Fatal(err)
	}
	if result, err := call(ctx, 0, "terminal_read_activity", "board"); err == nil && !result.IsError {
		t.Fatal("existing connection retained revoked access")
	}
	if result, err := call(ctx, 1, "terminal_read_activity", "board"); err != nil || result.IsError {
		t.Fatal("independent agent lost access", err)
	}
}
