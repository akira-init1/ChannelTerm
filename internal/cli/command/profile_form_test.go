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

func TestSSHMatrixDraftQuickEditsAndDeleteConsent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	store := config.SSHStore(path)
	var output bytes.Buffer
	lines := []string{"a", "n=A=B", "h=old.example", "u=user", "j", "s", "a", "1h=new.example", "1p", "2200", "1e", "n=abandoned", "p=2300", "\x1b", "1m", "1d", "da", "q"}
	confirmations := 0
	con := matrixConsole{out: &output, prompt: func(_ context.Context, _ string) (string, error) {
		if len(lines) == 0 {
			return "", io.EOF
		}
		line := lines[0]
		lines = lines[1:]
		if line == "\x1b" {
			return "", terminalinput.ErrPromptEscape
		}
		return line, nil
	},
		confirm: func(context.Context, string) (bool, error) { confirmations++; return false, nil }}
	if err := showProfileList(t.Context(), con, false, path, store, sshProfilePage, nil); err != nil {
		t.Fatal(err)
	}
	list, err := store.List()
	if err != nil || len(list.Connections) != 1 || confirmations != 2 || len(lines) != 0 {
		t.Fatal(list, err, output.String())
	}
	v := list.Connections[0]
	if v.Name != "A=B" || v.Host != "new.example" || v.Port == nil || *v.Port != 2200 || v.IdentityFiles == nil || len(*v.IdentityFiles) != 0 || v.ID != list.DefaultID {
		t.Fatal(v, output.String())
	}
}

func TestDeleteConfirmationRechecksRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	store := config.SerialStore(path)
	s, err := store.Create(t.Context(), "missing", config.SerialConnection{ProfileHeader: config.ProfileHeader{Name: "a"}, Port: "fixture"}, true)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{"da", "1b=9600", "r", "1b=19200", "q"}
	var output bytes.Buffer
	c := matrixConsole{out: &output, prompt: func(_ context.Context, _ string) (string, error) {
		if len(lines) == 0 {
			return "", io.EOF
		}
		line := lines[0]
		lines = lines[1:]
		return line, nil
	},
		confirm: func(ctx context.Context, _ string) (bool, error) {
			_, err := store.Update(ctx, s.Revision, s.DefaultID, func(p *config.SerialConnection) error { p.Port = "updated-port"; return nil })
			return true, err
		}}
	if err := showProfileList(t.Context(), c, false, path, store, serialProfilePage, nil); err != nil {
		t.Fatal(err)
	}
	list, err := store.List()
	if err != nil || len(list.Connections) != 1 {
		t.Fatal(list, err)
	}
	if list.Connections[0].BaudRate == nil || *list.Connections[0].BaudRate != 19200 || list.Connections[0].Port != "updated-port" || strings.Count(output.String(), "Enter r to refresh") != 2 {
		t.Fatal(list, output.String())
	}
}
