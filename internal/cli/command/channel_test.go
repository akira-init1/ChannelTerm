package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestChannelBindingRequiresHumanAndExactLiveRegistration(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	ctx := t.Context()
	catalog, err := config.DefaultChannelCatalog()
	if err != nil {
		t.Fatal(err)
	}
	resource, err := catalog.Create(ctx, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	agent, token, err := store.AddAgent("observer", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetVisibility(ctx, store, resource.ID, agent.ID, true); err != nil {
		t.Fatal(err)
	}
	m := session.NewManager()
	defer m.Close()
	open := func() string {
		stream, err := newAttachTestTransport().Connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		core, err := session.New("fixture-session", stream)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.RegisterWithMetadata(core, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
			t.Fatal(err)
		}
		ref, _ := m.Reference(core.ID())
		generation, _ := m.RegistrationIdentity(core.ID(), ref)
		return generation
	}
	first := open()
	a, err := app.New(app.Dependencies{Manager: m, Catalog: catalog, LoginClients: store})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := newMCPRegistryForApplication(a)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hostCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- serveMCPHTTP(hostCtx, registry, listener, "/custom", store, false, io.Discard, true, guiapi.NewHandler(a), a)
	}()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	bind := func(id, ref string) error {
		return runChannel(ctx, []string{"bind", id, "fixture-session", ref, "--endpoint", "http://" + listener.Addr().String() + "/custom"}, nil, io.Discard)
	}
	reader := app.WithCredentialGeneration(app.WithClientAccess(app.WithClientIdentity(ctx, session.ClientIdentity{ID: agent.ID, Kind: "agent"}), app.ClientAccess{}), config.CredentialGenerationTag(token))
	check := func(want string) {
		t.Helper()
		rows, err := a.DiscoverChannels(reader)
		if err != nil || len(rows) != 1 || rows[0].State != want || len(rows[0].Permissions) != 1 || rows[0].Permissions[0] != "channel.discover" {
			t.Fatalf("discovery: %+v, %v", rows, err)
		}
	}
	t.Setenv(httpAuthTokenEnvVar, token)
	if bind(resource.ID, first) == nil {
		t.Fatal("agent could bind a Session")
	}
	check("unbound")
	t.Setenv(httpAuthTokenEnvVar, operator)
	t.Run("Current Connection names a separate registration without borrowing grants", func(t *testing.T) {
		stream, err := newAttachTestTransport().Connect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		core, err := session.New("naming-fixture", stream)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.RegisterWithMetadata(core, session.SessionMetadata{Transport: "serial", Endpoint: "fixture-2"}); err != nil {
			t.Fatal(err)
		}
		ref, _ := m.Reference(core.ID())
		generation, _ := m.RegistrationIdentity(core.ID(), ref)
		auth := context.WithValue(ctx, localHTTPTokenKey{}, operator)
		view, err := newMCPAttachSession(auth, "http://"+listener.Addr().String()+"/custom", ref)
		if err != nil {
			t.Fatal(err)
		}
		defer view.Close()
		d := attachInputDispatcher{ctx: ctx, terminal: view}
		var out bytes.Buffer
		inputs := []string{"n", "", "n", "Esc", "n=bench", "n=cancelled", "n", "new board", "n=quick rename"}
		answers := []string{"n", "", "y"}
		originalID := ""
		c := matrixConsole{out: &out, prompt: func(_ context.Context, prompt string) (string, error) {
			if len(inputs) == 0 {
				return "", io.EOF
			}
			line := inputs[0]
			inputs = inputs[1:]
			if line == "Esc" {
				return "", terminalinput.ErrPromptEscape
			}
			if line == "n=quick rename" {
				_, originalID = m.RegistrationIdentity(core.ID(), ref)
				if originalID == "" || originalID == resource.ID {
					t.Fatal("unexpected binding before rename", originalID)
				}
			}
			return line, nil
		}, freshLine: func(_ context.Context, prompt string) (string, error) {
			if len(answers) == 0 {
				t.Fatal("unexpected confirmation", prompt)
			}
			answer := answers[0]
			answers = answers[1:]
			if answer == "y" && !strings.Contains(prompt, "Rename") || answer != "y" && !strings.Contains(prompt, "[Y/n]") {
				t.Fatal(prompt)
			}
			return answer, nil
		}}
		if err := d.informationPage(c); err != nil {
			t.Fatal(err)
		}
		for _, part := range []string{"> (n)", "Channel ID", "Profile ID", "Registration", "name already exists", "Create and bind Channel", "Channel created and bound", "Channel renamed: new board -> quick rename."} {
			if !strings.Contains(out.String(), part) {
				t.Fatal(part, out.String())
			}
		}
		gen, id := m.RegistrationIdentity(core.ID(), ref)
		saved, err := catalog.ByID(id)
		if err != nil || len(inputs)+len(answers) != 0 || gen != generation || id != originalID || saved.Name != "quick rename" {
			t.Fatal(gen, id, saved, err)
		}
		if rows, err := catalog.List(); err != nil || len(rows) != 2 {
			t.Fatal("unexpected catalog after cancellation, collision or rename", rows, err)
		}
		check("unbound")
	})
	t.Run("operator inspects offline valve scope without opening the Host", func(t *testing.T) {
		endpoint := "http://" + listener.Addr().String() + "/custom"
		args := []string{"status", "--channel", resource.ID, "--endpoint", endpoint}
		var out bytes.Buffer
		if err := runValve(ctx, args, &out); err != nil {
			t.Fatal(err)
		}
		var scope app.ChannelValveStatus
		if err := json.Unmarshal(out.Bytes(), &scope); err != nil || scope.ChannelID != resource.ID || scope.Scope != "channel" || !scope.Open || scope.MasterOpen || scope.ManualOnly {
			t.Fatalf("unexpected valve snapshot %s (%v)", out.Bytes(), err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+listener.Addr().String()+guiapi.ValvePath+"?channel_id="+resource.ID, bytes.NewBufferString(`{"action":"open"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+operator)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Host accepted scoped mutation with HTTP %d", resp.StatusCode)
		}
		for _, selector := range []any{nil, "", resource.ID} {
			resp, err := channelManagementRequest(ctx, endpoint, guiapi.ValvePath, map[string]any{"action": "open", "channel_id": selector})
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatal("Host accepted a scoped open", resp.StatusCode)
			}
		}
		if status, err := a.ManageMasterValve(testManagementContext(t), "status"); err != nil || status.Open {
			t.Fatal("invalid target opened the Host", status, err)
		}
		for _, action := range []string{"close", "status", "open"} {
			args[0] = action
			out.Reset()
			if err := runValve(ctx, args, &out); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(out.Bytes(), &scope); err != nil || scope.Open != (action == "open") || scope.MasterOpen || scope.ChannelID != resource.ID {
				t.Fatal("scoped action returned wrong state", action, scope, err)
			}
		}
		t.Setenv(httpAuthTokenEnvVar, token)
		if err := runValve(ctx, args, io.Discard); err == nil {
			t.Fatal("Agent inspected human-only valve state")
		}
	})
	wrong, err := catalog.Create(ctx, "other", "serial", "different-port", 0)
	if err != nil || bind(wrong.ID, first) == nil || bind(resource.ID, "stale") == nil {
		t.Fatal("endpoint or registration mismatch accepted", err)
	}
	if err := bind(resource.ID, first); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Rename(ctx, resource.ID, "renamed", ""); err != nil {
		t.Fatal(err)
	}
	check("connected")
	if _, err := a.CloseSession(app.WithLocalOperator(ctx), "fixture-session"); err != nil {
		t.Fatal(err)
	}
	second := open()
	check("unbound")
	if bind(resource.ID, first) == nil || first == second {
		t.Fatal("stale confirmation affected successor")
	}
	if err := bind(resource.ID, second); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Remove(ctx, resource.ID); err != nil {
		t.Fatal(err)
	}
	replacement, err := catalog.Create(ctx, "replacement", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Rename(ctx, replacement.ID, "renamed", resource.ID); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetVisibility(ctx, store, replacement.ID, agent.ID, true); err != nil {
		t.Fatal(err)
	}
	check("unbound")
	if bind(replacement.ID, second) == nil {
		t.Fatal("moved an existing live registration to a replacement resource")
	}
}

func TestChannelCatalogDiscoveryThroughAuthenticatedHost(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	ctx := context.Background()
	cli := func(args ...string) []byte {
		t.Helper()
		var out bytes.Buffer
		if err := Run(ctx, append([]string{"channel"}, args...), nil, &out, &out); err != nil {
			t.Fatal(args, err)
		}
		return out.Bytes()
	}
	var saved config.SavedChannel
	if err := json.Unmarshal(cli("create", "lab", "ssh", "operator@192.0.2.7"), &saved); err != nil {
		t.Fatal(err)
	}
	cli("create", "private", "serial", "COM8")
	const pin = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	cli("pin-ssh", saved.ID, pin)
	if err := json.Unmarshal(cli("info", "lab"), &saved); err != nil || saved.SSHHostKey != pin {
		t.Fatal("local operator cannot inspect the configured pin", err)
	}
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	agent, token, err := store.AddAgent("private", "observer")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := config.DefaultChannelCatalog()
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	defer manager.Close()
	application, err := app.New(app.Dependencies{Manager: manager, Catalog: catalog})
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
	handler, err := mcp.NewStreamableHTTPHandler(registry, "test")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(requireClientToken(app.NewHostCredentials(store), handler))
	defer server.Close()
	connect := func(token string) *protocol.ClientSession {
		t.Helper()
		transport, err := newBearerTokenTransport(server.URL, token)
		if err != nil {
			t.Fatal(err)
		}
		client := protocol.NewClient(&protocol.Implementation{Name: "test", Version: "test"}, nil)
		connected, err := client.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: server.URL, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: transport}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connected.Close() })
		return connected
	}
	client := connect(token)
	list := func(want string) {
		t.Helper()
		result, err := client.CallTool(ctx, &protocol.CallToolParams{Name: "channel_list", Arguments: map[string]any{}})
		if err != nil || result.IsError {
			t.Fatalf("list: %v %v", result, err)
		}
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Channels []app.ChannelInfo `json:"channels"`
		}
		if err := json.Unmarshal(raw, &view); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("192.0.2.7")) || bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte(pin)) {
			t.Fatalf("private metadata leaked: %s", raw)
		}
		if want == "" {
			if view.Channels == nil || len(view.Channels) != 0 {
				t.Fatalf("unexpected visible resources: %s", raw)
			}
			return
		}
		if len(view.Channels) != 1 || view.Channels[0].Name != want || view.Channels[0].ID != saved.ID || view.Channels[0].State != "unbound" || len(view.Channels[0].Permissions) != 1 || view.Channels[0].Permissions[0] != "channel.discover" {
			t.Fatalf("bad projection: %s", raw)
		}
		if !slices.Equal(view.Channels[0].Capabilities, []string{"terminal.read", "terminal.write", "terminal.exec", "file.scp.receive", "file.scp.send", "file.sftp.receive", "file.sftp.send"}) {
			t.Fatalf("unbound SSH backend capabilities: %v", view.Channels[0].Capabilities)
		}
	}
	info := func(name string, denied bool) {
		t.Helper()
		result, err := client.CallTool(ctx, &protocol.CallToolParams{Name: "channel_info", Arguments: map[string]any{"channel": name}})
		if err != nil || result.IsError != denied {
			t.Fatalf("info %q: %v %v", name, result, err)
		}
	}
	list("")
	info("lab", true)
	cli("show-to", saved.ID, agent.ID)
	list("lab")
	tagged := app.WithCredentialGeneration(ctx, config.CredentialGenerationTag(token))
	actor := session.ClientIdentity{ID: agent.ID, Kind: "agent"}
	if _, err := application.DiscoverChannels(app.WithClientIdentity(tagged, actor)); !errors.Is(err, app.ErrControlRequired) {
		t.Fatal("credential generation without an authenticated read grant", err)
	}
	actor.ParentInstanceID = "parent"
	delegated := app.WithClientAccess(app.WithClientIdentity(tagged, actor), app.ClientAccess{})
	if rows, err := application.DiscoverChannels(delegated); err != nil || len(rows) != 0 {
		t.Fatal("delegation exposed catalog rows", rows, err)
	}
	info("lab", false)
	info("private", true)
	cli("rename", saved.ID, "bench")
	list("bench")
	info("lab", true)
	cli("hide-from", saved.ID, agent.ID)
	list("")
	cli("show-to", saved.ID, agent.ID)
	rotated, _, err := store.RotateAgent(agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	client = connect(rotated)
	list("")
	cli("show-to", saved.ID, agent.ID)
	list("bench")
	cli("remove", saved.ID)
	var replacement config.SavedChannel
	if err := json.Unmarshal(cli("create", "new-board", "serial", "COM9"), &replacement); err != nil {
		t.Fatal(err)
	}
	if err := runChannel(ctx, []string{"rename", replacement.ID, "bench"}, nil, io.Discard); err == nil {
		t.Fatal("ordinary CLI rename reused the old nickname")
	}
	cli("rename", replacement.ID, "bench", "--previous-owner", saved.ID)
	list("")
}
