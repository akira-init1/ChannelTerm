package command

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func TestAgentMatrixRotationDuringReviewCannotGrantToReplacement(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	admin, err := store.LoadOrCreateLocalClientToken()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(httpAuthTokenEnvVar, admin)
	credentials := app.NewHostCredentials(store)
	server := httptest.NewServer(requireClientToken(credentials, guiapi.AgentHandler(credentials)))
	defer server.Close()
	row, first, err := store.AddAgent("private", "bench")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	destination := filepath.Join(t.TempDir(), "new-issuance")
	input := []string{"1w+", "r", "1w+", "1k", destination, "1d", "q"}
	confirms := 0
	c := matrixConsole{out: &out, prompt: func(context.Context, string) (string, error) {
		if len(input) == 0 {
			return "", io.EOF
		}
		v := input[0]
		input = input[1:]
		return v, nil
	}, confirm: func(ctx context.Context, prompt string) (bool, error) {
		if !strings.Contains(prompt, row.ID) {
			t.Fatal(prompt)
		}
		confirms++
		if confirms == 1 {
			_, _, err := store.RotateAgent(row.ID)
			return true, err
		}
		if confirms == 2 {
			rows, err := store.AgentPermissions()
			if err != nil || rows[0].WriteAllowed {
				t.Fatal("unreviewed issuance admitted", err)
			}
		}
		return confirms < 4, nil
	}}
	err = showAgentList(t.Context(), c, server.URL)
	if err != nil || confirms != 4 || !strings.Contains(out.String(), "refresh and review") {
		t.Fatal(err, confirms, out.String())
	}
	data, err := os.ReadFile(destination)
	token := strings.TrimSpace(string(data))
	if err != nil || token == "" || strings.Contains(out.String(), token) || strings.Contains(out.String(), first) {
		t.Fatal("private delivery failed", err)
	}
	got, ok, err := store.Authenticate(token)
	if err != nil || !ok || got.ID != row.ID || !got.WriteAllowed {
		t.Fatal(got, ok, err)
	}
}

func TestUndeliveredAgentCleanupPreservesReplacement(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	store, err := config.DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	first, token, err := store.AddAgent("fixture", "first")
	if err != nil {
		t.Fatal(err)
	}
	if err = removeUndeliveredAgent(t.Context(), "", first, token); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.Authenticate(token); err != nil || ok {
		t.Fatal("undelivered credential still active", err)
	}
	second, old, err := store.AddAgent("fixture", "second")
	if err != nil {
		t.Fatal(err)
	}
	replacement, _, err := store.RotateAgent(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeUndeliveredAgent(t.Context(), "", second, old); !errors.Is(err, config.ErrRevisionConflict) {
		t.Fatal(err)
	}
	if _, ok, err := store.Authenticate(replacement); err != nil || !ok {
		t.Fatal("replacement lost", err)
	}
}

func TestStandaloneAgentListIdentifiesLocalRegistry(t *testing.T) {
	t.Setenv(config.HostConfigDirectoryEnv, t.TempDir())
	var out bytes.Buffer
	if err := runAgentList(t.Context(), []string{"--plain"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Scope: Local Agent registry") {
		t.Fatal(out.String())
	}
}
