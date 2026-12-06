package command

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestChannelMatrixRequiresFreshReviewAfterRenameDuringRetirement(t *testing.T) {
	catalog := config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	row, err := catalog.Create(t.Context(), "board", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	lines := []string{"1d", "1n=stale", "r", "1n=reviewed", "1i", "1d", "q"}
	confirmations := 0
	c := matrixConsole{out: &out, prompt: func(_ context.Context, p string) (string, error) {
		if p == "ChannelTerm:details> " {
			return "", terminalinput.ErrPromptEscape
		}
		if len(lines) == 0 {
			return "", io.EOF
		}
		v := lines[0]
		lines = lines[1:]
		return v, nil
	}, confirm: func(ctx context.Context, prompt string) (bool, error) {
		if !strings.Contains(prompt, row.ID) || !strings.Contains(prompt, "live Sessions remain open") {
			t.Fatal(prompt)
		}
		confirmations++
		if confirmations == 1 {
			return true, catalog.Rename(ctx, row.ID, "concurrent", "")
		}
		return false, nil
	}}
	err = showChannelList(t.Context(), c, catalog, func(context.Context) (map[string]string, error) { return map[string]string{row.ID: "connected"}, nil })
	got, readErr := catalog.ByID(row.ID)
	if err != nil || readErr != nil || got.Name != "reviewed" || confirmations != 2 || strings.Count(out.String(), "Channel definition changed") != 2 || !strings.Contains(out.String(), "connected") {
		t.Fatal(err, readErr, got, out.String())
	}
	// Retirement is an ID-specific transaction. Recreating the old name still
	// requires the independent previous-owner workflow.
	if err := catalog.RemoveReviewed(t.Context(), got); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Create(t.Context(), got.Name, "serial", "another-fixture", 0); err == nil {
		t.Fatal("retired nickname was reassigned")
	}
}

func TestChannelMatrixDoesNotResolveProfilesByNameOrEndpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	store := config.SSHStore(path)
	const id = "CH-11111111111111111111111111111111"
	list, err := store.Create(t.Context(), "missing", config.SSHConnection{ProfileHeader: config.ProfileHeader{Name: "board"}, User: "operator", Host: "example.test"}, true)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	c := matrixConsole{out: &out, prompt: func(context.Context, string) (string, error) {
		t.Fatal("unlinked names cannot enter a profile draft")
		return "", io.EOF
	}}
	if _, err := chooseLinkedProfile(t.Context(), c, config.UserDefaults{}, id, store, func(p config.SSHConnection) config.ProfileHeader { return p.ProfileHeader }); err == nil {
		t.Fatal(list)
	}
}
