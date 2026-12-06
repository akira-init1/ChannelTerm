package command

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/guiapi"
)

func TestAttachedPermissionsApplyOnlyToReviewedRootAndIssuance(t *testing.T) {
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
	defer manager.Close()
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
	server := httptest.NewServer(requireClientToken(creds, mux))
	defer server.Close()
	ctx := context.WithValue(t.Context(), attachedManagementKey{}, &attachedManagement{endpoint: server.URL, token: token})
	row := mcpListedSession{ID: item.ID, Reference: item.Metadata.Reference, Transport: "serial", Generation: item.Generation}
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
		if !strings.Contains(prompt, agent.ID) || !strings.Contains(prompt, item.Generation) {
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
	if err := (*attachInputDispatcher)(nil).permissionPage(ctx, c, server.URL, row, permissionScope{lifetime: "temporary"}); err != nil {
		t.Fatal(err)
	}
	if prompts != 2 || !strings.Contains(out.String(), "file.serial.send") || !strings.Contains(out.String(), "refresh and review") {
		t.Fatal(prompts, out.String())
	}
	result, err := requestBusinessGrants(ctx, server.URL, grantSubject(row, agent.ID))
	if err != nil || len(result.Temporary) != 0 {
		t.Fatal(result, err)
	}
}
