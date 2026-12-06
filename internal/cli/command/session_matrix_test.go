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
	"time"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func TestSessionInventoryFailuresThroughHTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		state  string
	}{
		{"credentials", http.StatusUnauthorized, "Authentication failed"},
		{"forbidden", http.StatusForbidden, "Access denied"},
		{"unexpected MCP reply", http.StatusOK, "Protocol error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "test response", tc.status)
			}))
			defer server.Close()
			_, err := querySessionSnapshot(t.Context(), server.URL, listMCPSessions)
			if err == nil || hostQueryState(err) != tc.state {
				t.Fatalf("want %s, got %v", tc.state, err)
			}
			var out bytes.Buffer
			if err := runSessionList(t.Context(), []string{"--json", "--endpoint", server.URL}, nil, &out); err == nil || out.Len() != 0 {
				t.Fatalf("machine failure: %v, stdout=%q", err, &out)
			}
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer slow.Close()
	_, err := querySessionSnapshot(ctx, slow.URL, listMCPSessions)
	if err == nil || hostQueryState(err) != "Request timed out" {
		t.Fatalf("slow Host: %v", err)
	}
}

func TestCustomInventoryEndpointDoesNotReceiveImplicitCredentials(t *testing.T) {
	t.Setenv(httpAuthTokenEnvVar, "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("custom audience received an implicit credential")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := listMCPSessions(t.Context(), server.URL)
	if hostQueryState(err) != "Authentication failed" {
		t.Fatal(err)
	}
}

func TestDelegatedInventoryValidatesEndpointBeforeConnecting(t *testing.T) {
	t.Setenv("CHANNELTERM_CLIENT_DELEGATION", "test-delegation")
	t.Setenv("CHANNELTERM_CLIENT_DELEGATION_ENDPOINT", "http://127.0.0.1:1/mcp")
	called := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case called <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	if _, err := listMCPSessions(t.Context(), server.URL); err == nil || !strings.Contains(err.Error(), "delegation endpoint mismatch") {
		t.Fatal(err)
	}
	select {
	case <-called:
		t.Fatal("contacted a different Host")
	default:
	}
}

func TestSessionOfflinePageRefreshDetailsAndExit(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	var out bytes.Buffer
	keys := []string{"?", "i", "r", "q"}
	c := matrixConsole{out: &out, prompt: func(ctx context.Context, prompt string) (string, error) {
		if prompt == "ChannelTerm:help> " && len(keys) == 3 && strings.Contains(out.String(), "Sessions Help") {
			return "", terminalinput.ErrPromptEscape
		}
		if prompt != "ChannelTerm:session> " || len(keys) == 0 {
			t.Fatal(prompt)
		}
		if len(keys) >= 3 && strings.Contains(out.String(), server.URL) {
			t.Fatal("compact output includes the endpoint", out.String())
		}
		key := keys[0]
		keys = keys[1:]
		return key, nil
	}}
	if err := showSessionList(t.Context(), c, nil, server.URL); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "[ChannelTerm] Sessions\n") != 3 || !strings.Contains(out.String(), "Host: Offline") || !strings.Contains(out.String(), server.URL) || strings.Contains(out.String(), "Release all") {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := runSessionList(t.Context(), []string{"--plain", "--endpoint", server.URL}, nil, &out); err == nil || !strings.Contains(err.Error(), "Host: Offline") || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
}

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
	t.Run("registration changes while confirming", func(t *testing.T) {
		calls := 0
		reload := func() ([]mcpListedSession, error) {
			current, err := load()
			calls++
			if err == nil && calls == 2 {
				current[0].Generation = "replacement"
			}
			return current, err
		}
		c := matrixConsole{out: &out, confirm: func(context.Context, string) (bool, error) { return true, nil }}
		if err := releaseListedSessions(t.Context(), c, endpoint, inv.Sessions, true, reload); !errors.Is(err, errSessionListChanged) || len(host.manager.ListInfo()) != 1 {
			t.Fatal(err)
		}
	})
	approved = true
	if err := releaseListedSessions(t.Context(), console, endpoint, inv.Sessions, true, load); err != nil || len(host.manager.ListInfo()) != 0 || prompts != 2 {
		t.Fatalf("approved: %v prompts=%d output=%s", err, prompts, &out)
	}
}
