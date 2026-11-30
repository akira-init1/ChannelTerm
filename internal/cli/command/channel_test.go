package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/mcp"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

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
	registry, err := newMCPRegistryForApplication(application)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := mcp.NewStreamableHTTPHandler(registry, "test")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(requireClientToken(store, handler))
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
		if bytes.Contains(raw, []byte("192.0.2.7")) || bytes.Contains(raw, []byte("private")) {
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
	tagged := app.WithChannelCredential(ctx, config.ChannelDiscoveryTag(token))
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
	rotated, err := store.RotateAgent(agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	client = connect(rotated)
	list("")
	cli("show-to", saved.ID, agent.ID)
	list("bench")
	cli("remove", saved.ID)
	cli("create", "bench", "serial", "COM9")
	list("")
}
