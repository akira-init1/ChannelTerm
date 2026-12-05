package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

type retirementReadSession struct {
	session.Session
	entered chan struct{}
}

func (s retirementReadSession) ReadOutput(ctx context.Context, _ session.OutputCursor, _ int) (session.OutputChunk, error) {
	close(s.entered)
	<-ctx.Done()
	return session.OutputChunk{Data: []byte("buffered private data"), Next: 21}, nil
}

func TestRetirementInterruptsConnectedMCPWait(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	core, err := session.New("waiting", newAttachTestTransport())
	if err != nil {
		t.Fatal(err)
	}
	target := retirementReadSession{core, make(chan struct{})}
	if err := host.manager.Register(target); err != nil {
		t.Fatal(err)
	}
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	admin, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(httpAuthTokenEnvVar, admin)
	client, token, err := store.AddAgent("private", "Reader")
	if err != nil {
		t.Fatal(err)
	}
	grantTestSessionAccess(t, host.application, "waiting", client.ID, token, "read")
	authority := app.NewHostCredentials(store)
	mux := http.NewServeMux()
	mux.Handle(guiapi.AgentsPath, guiapi.AgentHandler(authority))
	mux.Handle("/mcp", host.server.Config.Handler)
	s := httptest.NewServer(requireClientToken(authority, mux))
	defer s.Close()
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	url := s.URL + "/mcp"
	tr, err := newBearerTokenTransport(url, token)
	if err != nil {
		t.Fatal(err)
	}
	api := protocol.NewClient(&protocol.Implementation{Name: "retirement-test", Version: "test"}, nil)
	peer, err := api.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: url, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: tr}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	type response struct {
		data string
		err  error
	}
	done := make(chan response, 1)
	go func() {
		var result map[string]any
		err := callMCPTool(ctx, peer, "terminal_wait", map[string]any{"session_id": "waiting", "cursor": 0, "timeout_ms": 30000}, &result)
		data, _ := result["data"].(string)
		done <- response{data, err}
	}()
	select {
	case <-target.entered:
	case r := <-done:
		t.Fatal("wait returned before admission", r.err)
	case <-ctx.Done():
		t.Fatal("terminal wait did not start")
	}
	if _, err := manageAgent(ctx, s.URL, app.AgentRequest{Action: "revoke", ID: client.ID}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err == nil || r.data != "" || ctx.Err() != nil {
			t.Fatal("retired MCP request delivered data or success")
		}
	case <-ctx.Done():
		t.Fatal("retired MCP wait did not return")
	}
}

func TestRotationReleasesStandaloneControlAcrossMCPRequests(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(httpAuthTokenEnvVar, operator)
	agent, token, err := store.AddAgent("fixture", "Writer")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetWriteAllowed(agent.ID, true); err != nil {
		t.Fatal(err)
	}
	grantTestSessionAccess(t, host.application, "board", agent.ID, token, "read", "write")
	creds := app.NewHostCredentials(store)
	mux := http.NewServeMux()
	mux.Handle(guiapi.AgentsPath, guiapi.AgentHandler(creds))
	mux.Handle("/mcp", host.server.Config.Handler)
	srv := httptest.NewServer(requireClientToken(creds, mux))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	url := srv.URL + "/mcp"
	tr, err := newBearerTokenTransport(url, token)
	if err != nil {
		t.Fatal(err)
	}
	api := protocol.NewClient(&protocol.Implementation{Name: "control-test", Version: "test"}, nil)
	remote, err := api.Connect(ctx, &protocol.StreamableClientTransport{Endpoint: url, DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: tr}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := newInstanceMCPClient(ctx, remote, url)
	if err != nil {
		remote.Close()
		t.Fatal(err)
	}
	defer peer.Close()
	var reply struct{ Control app.ControlStatus }
	request := map[string]any{"session_id": "board", "action": "status"}
	if err := callMCPTool(ctx, peer, "terminal_control", request, &reply); err != nil {
		t.Fatal(err)
	}
	request["action"], request["version"], request["multi_call"] = "begin", reply.Control.Version, true
	if err := callMCPTool(ctx, peer, "terminal_control", request, &reply); err != nil {
		t.Fatal(err)
	}
	old := reply.Control
	if old.State != "active" || old.OperationID == "" {
		t.Fatal("begin returned no active scope")
	}
	request = map[string]any{"session_id": "board", "action": "renew", "version": old.Version, "operation_id": old.OperationID}
	if err := callMCPTool(ctx, peer, "terminal_control", request, &reply); err != nil {
		t.Fatal("scope did not survive its originating HTTP request", err)
	}
	if _, err := manageAgent(ctx, srv.URL, app.AgentRequest{Action: "rotate", ID: agent.ID}); err != nil {
		t.Fatal(err)
	}
	if err := callMCPTool(ctx, peer, "terminal_control", request, &reply); err == nil {
		t.Fatal("retired Agent renewed its original scope")
	}
	fresh, err := host.application.SessionControl(app.WithLocalOperator(ctx), "board")
	if err != nil || fresh.State != "idle" || fresh.Version == old.Version || fresh.AIPaused {
		t.Fatal("unused scope still excludes other clients", err)
	}
}

func TestHostsEnforceOneRetiredGenerationIndependently(t *testing.T) {
	store := config.ClientStore{Path: filepath.Join(t.TempDir(), "clients.json")}
	operator, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(httpAuthTokenEnvVar, operator)
	agent, original, err := store.AddAgent("test", "Observer")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	type host struct {
		url      string
		admitted context.Context
		release  chan struct{}
		done     chan int
	}
	start := func() host {
		t.Helper()
		creds := app.NewHostCredentials(store)
		mux := http.NewServeMux()
		entered := make(chan context.Context, 1)
		release, done := make(chan struct{}), make(chan int, 1)
		mux.Handle(guiapi.AgentsPath, guiapi.AgentHandler(creds))
		mux.HandleFunc("/hold", func(w http.ResponseWriter, r *http.Request) {
			entered <- r.Context()
			select {
			case <-ctx.Done():
			case <-release:
			}
			if app.CheckClientAccess(r.Context(), app.ClientRead) != nil {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
		s := httptest.NewServer(requireClientToken(creds, mux))
		t.Cleanup(s.Close)
		go func() {
			r, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/hold", nil)
			r.Header.Set("Authorization", "Bearer "+original)
			resp, err := s.Client().Do(r)
			if err != nil {
				done <- 0
				return
			}
			_ = resp.Body.Close()
			done <- resp.StatusCode
		}()
		select {
		case admitted := <-entered:
			return host{s.URL, admitted, release, done}
		case <-ctx.Done():
			t.Fatal("request did not enter")
		}
		return host{}
	}
	a, b := start(), start()
	tag := config.CredentialGenerationTag(original)
	enforce := func(url string) (*app.HostRetirement, error) {
		var out bytes.Buffer
		err := runAgent(ctx, []string{"enforce-retirement", "--endpoint", url, tag}, nil, &out)
		if err != nil {
			return nil, err
		}
		var r app.AgentResult
		if json.Unmarshal(out.Bytes(), &r) != nil || r.HostRetirement == nil || r.HostRetirement.Generation != tag {
			t.Fatal("invalid local acknowledgment")
		}
		return r.HostRetirement, nil
	}
	if _, err := enforce(a.url); err == nil || !strings.Contains(err.Error(), "HTTP 409") {
		t.Fatal("expected a conflict for a current credential", err)
	}
	next, err := manageAgent(ctx, a.url, app.AgentRequest{Action: "rotate", ID: agent.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(context.Cause(a.admitted), app.ErrClientPermissionDenied) || b.admitted.Err() != nil {
		t.Fatal("wrong scope after rotation")
	}
	if _, ok, err := store.Authenticate(original); err != nil || ok {
		t.Fatal("retired token authenticated", err)
	}
	first, err := enforce(a.url)
	if err != nil || first.PendingUses != 1 {
		t.Fatal("first Host lost its outstanding request", err)
	}
	second, err := enforce(b.url)
	if err != nil || second.PendingUses != 1 || first.HostInstance == second.HostInstance || !errors.Is(context.Cause(b.admitted), app.ErrClientPermissionDenied) {
		t.Fatal("second Host did not confirm its own fence", err)
	}
	for _, h := range []host{a, b} {
		close(h.release)
		select {
		case code := <-h.done:
			if code != http.StatusForbidden {
				t.Fatalf("stale response status %d", code)
			}
		case <-ctx.Done():
			t.Fatal("cancelled request did not finish")
		}
		status, err := enforce(h.url)
		if err != nil || status.PendingUses != 0 {
			t.Fatal("pending uses did not drain", err)
		}
	}
	if client, ok, err := store.Authenticate(next.Token); err != nil || !ok || client.ID != agent.ID {
		t.Fatal("enforcement retired the replacement", err)
	}
}

func TestEnforcementRequiresSpecificRuntimeEvidence(t *testing.T) {
	t.Setenv(httpAuthTokenEnvVar, "fixture-management")
	tag := config.CredentialGenerationTag("retired fixture")
	for _, field := range []string{"host_instance", "credential_generation", "pending_uses", "negative count", "wrong issuance", "invalid instance"} {
		t.Run(field, func(t *testing.T) {
			receipt := map[string]any{"host_instance": strings.Repeat("A", 26), "credential_generation": tag, "pending_uses": 0}
			switch field {
			case "negative count":
				receipt["pending_uses"] = -1
			case "wrong issuance":
				receipt["credential_generation"] = config.CredentialGenerationTag("other")
			case "invalid instance":
				receipt["host_instance"] = strings.Repeat("A", 26) + "\u0000"
			default:
				delete(receipt, field)
			}
			host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{"host_retirement": receipt})
			}))
			defer host.Close()
			result, err := manageAgent(t.Context(), host.URL, app.AgentRequest{Action: "enforce_retirement", Generation: tag})
			if err == nil || result.HostRetirement != nil {
				t.Fatal("accepted incomplete or mismatched runtime evidence")
			}
		})
	}
}
