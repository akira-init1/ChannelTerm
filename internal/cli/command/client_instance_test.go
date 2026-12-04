package command

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCLIRequiresHostPresenceAndSingleOperationControl(t *testing.T) {
	t.Setenv("CHANNELTERM_CLIENT_DELEGATION", "")
	for _, tc := range []struct {
		name              string
		presence, control bool
		property          string
	}{
		{"missing presence", false, true, "boolean"},
		{"missing control", true, false, ""},
		{"old control", true, true, ""},
		{"malformed control", true, true, "string"},
		{"paginated current host", true, true, "boolean"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := protocol.NewServer(&protocol.Implementation{Name: "fixture", Version: "test"}, &protocol.ServerOptions{PageSize: 1})
			var presenceCalls atomic.Int32
			if tc.presence {
				server.AddTool(&protocol.Tool{Name: "client_instance", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, _ *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
					presenceCalls.Add(1)
					return &protocol.CallToolResult{StructuredContent: map[string]any{
						"credential": app.InstanceProof{ID: "fixture-id", Secret: "fixture-secret"},
						"instance":   app.ClientInstance{Client: session.ClientIdentity{Kind: "user"}},
					}}, nil
				})
			}
			if tc.control {
				properties := map[string]any{}
				if tc.property != "" {
					properties["multi_call"] = map[string]any{"type": tc.property}
				}
				server.AddTool(&protocol.Tool{Name: "terminal_control", InputSchema: map[string]any{"type": "object", "properties": properties}}, func(_ context.Context, _ *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
					t.Error("capability discovery dispatched terminal control")
					return &protocol.CallToolResult{}, nil
				})
			}
			ctx := t.Context()
			st, ct := protocol.NewInMemoryTransports()
			s, err := server.Connect(ctx, st, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			client := protocol.NewClient(&protocol.Implementation{Name: "fixture-cli", Version: "test"}, nil)
			remote, err := client.Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer remote.Close()
			cli, err := newInstanceMCPClient(ctx, remote, "memory")
			if cli != nil {
				defer cli.Close()
			}
			want := tc.presence && tc.control && tc.property == "boolean"
			if (err == nil) != want || (cli != nil) != want {
				t.Fatalf("usable client = %t, error = %v, want usable = %t", cli != nil, err, want)
			}
			var wantCalls int32
			if want {
				wantCalls = 1
			}
			if got := presenceCalls.Load(); got != wantCalls {
				t.Fatalf("registration calls = %d, want %d", got, wantCalls)
			}
		})
	}
}

func TestCLIInstanceDelegationPreservesAgentAndRejectsForgery(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	identity, token, err := store.Register("Agent test", "agent")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetWriteAllowed(identity.ID, true); err != nil {
		t.Fatal(err)
	}
	grantTestSessionAccess(t, host.application, "board", identity.ID, token, "read", "write")
	server := httptest.NewServer(requireClientToken(app.NewHostCredentials(store), host.server.Config.Handler))
	defer server.Close()
	t.Setenv(httpAuthTokenEnvVar, token)
	ctx := context.Background()
	parent, _, err := connectMCPClient(ctx, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if parent.proof.ID == "" {
		t.Fatal("new Host did not register CLI")
	}
	var use struct {
		Use app.InstanceUse `json:"use"`
	}
	if err = callMCPTool(ctx, parent.ClientSession, "client_instance", map[string]any{"action": "use", "credential": parent.proof, "key": "parent-operation", "session_id": "board", "kind": "operation"}, &use); err != nil {
		t.Fatal(err)
	}
	var delegation struct {
		Token string `json:"delegation"`
	}
	if err = callMCPTool(ctx, parent.ClientSession, "client_instance", map[string]any{"action": "delegate", "credential": parent.proof, "use_id": use.Use.ID}, &delegation); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHANNELTERM_CLIENT_DELEGATION", delegation.Token)
	t.Setenv("CHANNELTERM_CLIENT_DELEGATION_ENDPOINT", server.URL)
	child, _, err := connectMCPClient(ctx, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if child.proof.ID == parent.proof.ID {
		t.Fatal("child reused parent instance")
	}
	if err = callMCPTool(ctx, child, "terminal_write", map[string]any{"session_id": "board", "actor": "user", "data": "test\n"}, nil); err != nil {
		t.Fatal(err)
	}
	forged := child.proof
	forged.Secret = "invalid"
	result, err := child.ClientSession.CallTool(ctx, &protocol.CallToolParams{Name: "terminal_write", Arguments: map[string]any{"session_id": "board", "data": "forged"}, Meta: protocol.Meta{"io.channelterm/instance": forged}})
	if err != nil || !result.IsError {
		t.Fatal("forged presence reached writer", err)
	}
	var activity struct {
		Events []struct {
			Client session.ClientIdentity `json:"client"`
			Actor  string                 `json:"actor"`
		} `json:"events"`
	}
	if err = callMCPTool(ctx, parent, "terminal_read_activity", map[string]any{"session_id": "board"}, &activity); err != nil {
		t.Fatal(err)
	}
	if len(activity.Events) != 1 {
		t.Fatalf("unexpected writes: %d", len(activity.Events))
	}
	c := activity.Events[0].Client
	if c.ID != identity.ID || c.Kind != "agent" || activity.Events[0].Actor != "agent" || c.InstanceID != child.proof.ID || c.ParentInstanceID != parent.proof.ID || c.OperationID != use.Use.ID || c.Entry != "mcp" || c.DeclaredEntry != "cli" {
		t.Fatalf("lost source: %+v", c)
	}
	var views struct {
		Instances []app.ClientInstance `json:"instances"`
	}
	if err = callMCPTool(ctx, parent, "client_instance", map[string]any{"action": "list"}, &views); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(views)
	for _, secret := range []string{token, parent.proof.Secret, child.proof.Secret, delegation.Token} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("secret in public instance list")
		}
	}
	if err = child.Close(); err != nil {
		t.Fatal(err)
	}
	if err = callMCPTool(ctx, parent, "terminal_write", map[string]any{"session_id": "board", "data": "still-open\n"}, nil); err != nil {
		t.Fatal("child close closed Session", err)
	}
}

func TestIndependentCLIClientsEndOnlyTheirOwnInstance(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	_, token, err := store.Register("Shared Agent credential", "agent")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(requireClientToken(app.NewHostCredentials(store), host.server.Config.Handler))
	defer server.Close()
	t.Setenv(httpAuthTokenEnvVar, token)
	t.Setenv("CHANNELTERM_CLIENT_DELEGATION", "")
	ctx := t.Context()
	first, _, err := connectMCPClient(ctx, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, _, err := connectMCPClient(ctx, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if first.proof.ID == second.proof.ID {
		t.Fatal("independent clients shared an instance")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	// Use the surviving transport for both renewals so a closed socket cannot
	// be mistaken for the Host rejecting the ended instance.
	renew := func(proof app.InstanceProof) (*protocol.CallToolResult, error) {
		return second.ClientSession.CallTool(ctx, &protocol.CallToolParams{
			Name: "client_instance", Arguments: map[string]any{"action": "renew", "credential": proof},
		})
	}
	rejected, err := renew(first.proof)
	if err != nil {
		t.Fatal(err)
	}
	var failure struct {
		Error struct{ Code string }
	}
	if err := decodeMCPContent("client_instance", rejected.StructuredContent, &failure); err != nil {
		t.Fatal(err)
	}
	if !rejected.IsError || failure.Error.Code != "instance_unavailable" {
		t.Fatalf("ended instance renewal: isError=%t code=%q", rejected.IsError, failure.Error.Code)
	}
	live, err := renew(second.proof)
	if err != nil {
		t.Fatal(err)
	}
	if live.IsError {
		t.Fatal("closing one client prevented its peer from renewing")
	}
}

func TestCLICommandSharesOneInstanceAcrossInternalConnections(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	scope := &cliInstances{clients: make(map[string]*instanceMCPClient)}
	defer scope.close()
	ctx := context.WithValue(context.Background(), cliInstancesKey{}, scope)
	first, _, err := connectMCPClient(ctx, host.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	second, _, err := connectMCPClient(ctx, host.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if first != second || first.proof.ID == "" {
		t.Fatal("internal connection created another process instance")
	}
	if err = callMCPTool(ctx, second, "terminal_session_attach", map[string]any{"session_id": "board"}, nil); err != nil {
		t.Fatal(err)
	}
	var views struct {
		Instances []app.ClientInstance `json:"instances"`
	}
	if err = callMCPTool(ctx, second, "client_instance", map[string]any{"action": "list"}, &views); err != nil {
		t.Fatal(err)
	}
	if len(views.Instances) != 1 || len(views.Instances[0].Uses) != 1 || views.Instances[0].Uses[0].Kind != "monitor" {
		t.Fatalf("missing explicit monitor: %+v", views)
	}
	if err = callMCPTool(ctx, second, "terminal_session_detach", map[string]any{"session_id": "board"}, nil); err != nil {
		t.Fatal(err)
	}
	if err = callMCPTool(ctx, second, "client_instance", map[string]any{"action": "list"}, &views); err != nil {
		t.Fatal(err)
	}
	if len(views.Instances[0].Uses) != 0 {
		t.Fatal("detach retained monitoring")
	}
}
