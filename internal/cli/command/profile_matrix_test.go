package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestProfileListNoninteractiveAndReviewedDetails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	store := config.SSHStore(path)
	snap, err := store.Create(t.Context(), "missing", config.SSHConnection{ProfileHeader: config.ProfileHeader{Name: "Board"}, Host: "example.test", User: "operator"}, true)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = runProfileList(t.Context(), "ssh", []string{"--config", path}, nil, &out); err != nil || !strings.Contains(out.String(), "example.test") || strings.Contains(out.String(), "ChannelTerm:ssh>") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err = runProfileList(t.Context(), "ssh", []string{"--config", path, "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var got config.ProfileList[config.SSHConnection]
	if err = json.Unmarshal(out.Bytes(), &got); err != nil || got.Revision != snap.Revision || len(got.Connections) != 1 {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	lines := []string{"3i", "1i", "r", "q"}
	c := matrixConsole{out: &out, width: 65, prompt: func(ctx context.Context, p string) (string, error) {
		if len(lines) == 0 {
			return "", io.EOF
		}
		v := lines[0]
		lines = lines[1:]
		return v, nil
	}}
	if err = showProfileList(t.Context(), c, false, path, store, sshProfilePage); err != nil || len(lines) != 0 || !strings.Contains(out.String(), "row 3 does not exist") || !strings.Contains(out.String(), snap.DefaultID) {
		t.Fatal(out.String(), err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created defaults", err)
	}
}
