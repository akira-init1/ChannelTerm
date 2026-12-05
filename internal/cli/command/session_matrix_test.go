package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func TestSessionListSelectsReviewedRegistrationAndConfirmsRelease(t *testing.T) {
	host := newAttachTestHost(t)
	defer host.close()
	handler := guiapi.NewHandler(host.application)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == guiapi.ReleasePath {
			handler.ServeHTTP(w, r.WithContext(testManagementContext(t)))
			return
		}
		host.server.Config.Handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	endpoint := server.URL + "/mcp"
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"session", "list", "--json", "--endpoint", endpoint}, strings.NewReader("q\n"), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var inv struct{ Sessions []mcpListedSession }
	if err := json.Unmarshal(out.Bytes(), &inv); err != nil || len(inv.Sessions) != 1 {
		t.Fatalf("snapshot: %s err=%v", &out, err)
	}
	row := inv.Sessions[0]
	load := func() ([]mcpListedSession, error) { return listMCPSessions(t.Context(), endpoint) }
	old := row
	old.Generation = "retired"
	if _, err := attachReviewedTarget(t.Context(), endpoint, "session_id", row.Reference, &old); !errors.Is(err, errSessionListChanged) {
		t.Fatalf("stale attach: %v", err)
	}
	view, err := attachReviewedTarget(t.Context(), endpoint, "session_id", row.Reference, &row)
	if err != nil {
		t.Fatal(err)
	}
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}
	approved := false
	prompts := 0
	console := matrixConsole{out: &out, confirm: func(context.Context, string) (bool, error) { prompts++; return approved, nil }}
	if err := releaseListedSessions(t.Context(), console, endpoint, []mcpListedSession{old}, true, load); !errors.Is(err, errSessionListChanged) || prompts != 0 {
		t.Fatalf("stale release: prompts=%d err=%v", prompts, err)
	}
	if err := releaseListedSessions(t.Context(), console, endpoint, inv.Sessions, false, load); err != nil || len(host.manager.ListInfo()) != 1 || prompts != 1 {
		t.Fatalf("declined: %v prompts=%d", err, prompts)
	}
	approved = true
	if err := releaseListedSessions(t.Context(), console, endpoint, inv.Sessions, true, load); err != nil || len(host.manager.ListInfo()) != 0 || prompts != 2 {
		t.Fatalf("approved: %v prompts=%d output=%s", err, prompts, &out)
	}
}
