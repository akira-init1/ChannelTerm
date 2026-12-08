package command

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/interactive"
	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func TestAttachedPermissionsApplyOnlyToReviewedRootAndIssuance(t *testing.T) {
	dir, store, agent, row, ctx, endpoint := permissionFixture(t, nil)
	var out bytes.Buffer
	lines := []string{"f", "1s+", "1s-", "q"}
	prompts := 0
	c := matrixConsole{out: &out, prompt: func(context.Context, string) (string, error) {
		if len(lines) == 0 {
			return "", io.EOF
		}
		next := lines[0]
		lines = lines[1:]
		return next, nil
	}, confirm: func(ctx context.Context, prompt string) (bool, error) {
		prompts++
		if !strings.Contains(prompt, agent.ID) || !strings.Contains(prompt, row.Generation) {
			t.Fatal(prompt)
		}
		if prompts == 1 && !strings.Contains(prompt, dir) {
			t.Fatal("missing file root", prompt)
		}
		if prompts == 2 {
			_, _, err := store.RotateAgent(agent.ID)
			return true, err
		}
		return true, nil
	}}
	if err := (*attachInputDispatcher)(nil).permissionPage(ctx, c, endpoint, row, permissionScope{lifetime: "temporary"}); err != nil {
		t.Fatal(err)
	}
	if prompts != 2 || !strings.Contains(out.String(), "file.serial.send") || !strings.Contains(out.String(), "refresh and review") {
		t.Fatal(prompts, out.String())
	}
	result, err := requestBusinessGrants(ctx, endpoint, grantSubject(row, agent.ID))
	if err != nil || len(result.Temporary) != 0 {
		t.Fatal(result, err)
	}
}

func permissionFixture(t *testing.T, wrap func(http.Handler) http.Handler) (string, config.ClientStore, config.AgentIdentity, mcpListedSession, context.Context, string) {
	t.Helper()
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	dir := t.TempDir()
	store := config.ClientStore{Path: filepath.Join(dir, "clients.json")}
	token, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	agent, _, err := store.AddAgent("fixture", "test agent")
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	t.Cleanup(func() { manager.Close() })
	terminal, err := session.New("board", newAttachTestTransport())
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.RegisterWithMetadata(terminal, session.SessionMetadata{Endpoint: "fixture", Transport: "serial"}); err != nil {
		t.Fatal(err)
	}
	item := manager.ListInfo()[0]
	application, err := app.New(app.Dependencies{Manager: manager, LoginClients: store, FileTransfer: config.FileTransfer{Root: dir}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	creds := app.NewHostCredentials(store)
	mux.Handle(guiapi.AgentsPath, guiapi.AgentHandler(creds))
	mux.Handle("/", guiapi.NewHandler(application))
	handler := requireClientToken(creds, mux)
	if wrap != nil {
		handler = wrap(handler)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	ctx := context.WithValue(t.Context(), attachedManagementKey{}, &attachedManagement{endpoint: server.URL, token: token})
	row := mcpListedSession{ID: item.ID, Reference: item.Metadata.Reference, Transport: "serial", Generation: item.Generation}
	return dir, store, agent, row, ctx, server.URL
}

func TestBulkPermissionsStopAtConflictingAgentAndReloadWithoutReplay(t *testing.T) {
	var writes, readsAfterStop atomic.Int32
	var interfere func(app.BusinessGrantRequest)
	wrap := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == guiapi.BusinessGrantsPath {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				var q app.BusinessGrantRequest
				if err := json.Unmarshal(body, &q); err != nil {
					t.Error(err)
				}
				if q.Operation == app.ReviewedTerminalOperation {
					if writes.Add(1) == 2 {
						interfere(q)
					}
				} else if writes.Load() == 2 && q.Action == "inspect" {
					if readsAfterStop.Add(1) == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
	_, store, _, row, ctx, endpoint := permissionFixture(t, wrap)
	for _, name := range []string{"second", "third"} {
		if _, _, err := store.AddAgent("fixture", name); err != nil {
			t.Fatal(err)
		}
	}
	conflicts := make(chan string, 1)
	interfere = func(q app.BusinessGrantRequest) {
		conflicts <- q.AgentID
		q.Operation = "terminal.write"
		q.ReviewedTerminal = nil
		q.ReviewedAgentRevision = ""
		if _, err := requestBusinessGrants(ctx, endpoint, q); err != nil {
			t.Error(err)
		}
	}
	var out bytes.Buffer
	lines := []string{"all+", "r", "q"}
	c := matrixConsole{out: &out, prompt: func(context.Context, string) (string, error) {
		if len(lines) == 0 {
			return "", io.EOF
		}
		v := lines[0]
		lines = lines[1:]
		return v, nil
	}, freshLine: func(context.Context, string) (string, error) {
		if _, _, err := store.AddAgent("fixture", "added after review"); err != nil {
			t.Fatal(err)
		}
		return "", nil
	}}
	if err := (*attachInputDispatcher)(nil).permissionPage(ctx, c, endpoint, row, permissionScope{lifetime: "temporary"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Channel: Unbound", "Affected agents: 3", "Changed permissions: 15", "Succeeded: 5 | Failed: 5 | Unconfirmed: 0 | Not executed: 5", "List may be stale."} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(want, out.String())
		}
	}
	if writes.Load() != 2 || readsAfterStop.Load() < 5 {
		t.Fatal(writes.Load(), readsAfterStop.Load())
	}
	agents, err := store.AgentPermissions()
	if err != nil {
		t.Fatal(err)
	}
	conflicted := <-conflicts
	full := 0
	for _, agent := range agents {
		v, err := requestBusinessGrants(ctx, endpoint, grantSubject(row, agent.ID))
		if err != nil {
			t.Fatal(err)
		}
		if v.BlockedBy != "master_valve_closed" || len(v.Effective) != 0 || len(v.Persistent) != 0 {
			t.Fatal(v)
		}
		switch {
		case agent.ID == conflicted:
			if !slices.Equal(v.Temporary, []string{"terminal.write"}) {
				t.Fatal(v)
			}
		case len(v.Temporary) == 5 && agent.Name != "added after review":
			full++
		case len(v.Temporary) != 0:
			t.Fatal(v)
		}
	}
	if full != 1 {
		t.Fatal(full)
	}
}

func TestReviewedTerminalGrantRejectsUnrelatedOperationsAndStaleIdentity(t *testing.T) {
	_, store, agent, row, ctx, endpoint := permissionFixture(t, nil)
	view, err := requestBusinessGrants(ctx, endpoint, grantSubject(row, agent.ID))
	if err != nil {
		t.Fatal(err)
	}
	agents, err := store.AgentPermissions()
	if err != nil {
		t.Fatal(err)
	}
	base := grantSubject(row, agent.ID)
	base.Action, base.Operation, base.Lifetime = "grant", app.ReviewedTerminalOperation, "temporary"
	base.Generation, base.ExecutorID, base.ReviewedAgentRevision = view.Generation, view.ExecutorID, agents[0].Revision
	base.ReviewedTerminal = map[string]bool{"terminal.read": false, "terminal.exec": false}
	for _, mutate := range []func(*app.BusinessGrantRequest){
		func(q *app.BusinessGrantRequest) { q.ReviewedTerminal = map[string]bool{"file.serial.send": false} },
		func(q *app.BusinessGrantRequest) { q.ReviewedTerminal = nil },
		func(q *app.BusinessGrantRequest) { q.Lifetime = "persistent" },
		func(q *app.BusinessGrantRequest) { q.Registration = "changed" },
		func(q *app.BusinessGrantRequest) { q.ReviewedAgentRevision = "changed" },
		func(q *app.BusinessGrantRequest) { q.Generation = "changed" },
		func(q *app.BusinessGrantRequest) {
			q.ReviewedTerminal = map[string]bool{"terminal.read": false, "terminal.exec": true}
		},
	} {
		q := base
		mutate(&q)
		if _, err := requestBusinessGrants(ctx, endpoint, q); err == nil {
			t.Fatal("accepted invalid review", q)
		}
	}
	v, err := requestBusinessGrants(ctx, endpoint, grantSubject(row, agent.ID))
	if err != nil || len(v.Temporary) > 0 {
		t.Fatal(v, err)
	}
	v, err = requestBusinessGrants(ctx, endpoint, base)
	if err != nil || !slices.Equal(v.Temporary, []string{"terminal.read", "terminal.exec"}) || v.BlockedBy != "master_valve_closed" {
		t.Fatal(v, err)
	}
	if _, err = requestBusinessGrants(ctx, endpoint, base); err == nil {
		t.Fatal("accepted a replay")
	}
}

func TestGrantSummaryKeepsDifferentStatesAndActiveApprovals(t *testing.T) {
	p := interactive.Page{Fields: []interactive.Field{{Label: "Agent"}, {Label: "Effective"}, {Label: "Collaboration"}}, Rows: []interactive.Row{
		{ID: "one", Cells: []string{"one", "Blocked by Master Valve (entire Host)", "Active"}},
		{ID: "two", Cells: []string{"two", "None", "Active"}},
	}}
	summarizeGrantColumns(&p)
	if len(p.Fields) != 3 || p.Summary != "" {
		t.Fatal(p)
	}
	p.Rows[0].Cells[1] = "None"
	summarizeGrantColumns(&p)
	if len(p.Fields) != 2 || p.Summary != "Effective: None" || p.Rows[1].Cells[1] != "Active" {
		t.Fatal(p)
	}
}
