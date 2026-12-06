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

	"github.com/akira-init1/ChannelTerm/internal/cli/terminalinput"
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
	}}
	if err = showProfileList(t.Context(), c, false, path, store, sshProfilePage, nil); err != nil || len(lines) != 0 || !strings.Contains(out.String(), "row 3 does not exist") || !strings.Contains(out.String(), snap.DefaultID) {
		t.Fatal(out.String(), err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created defaults", err)
	}
}

func TestCancelSSHProfileRestoresParentList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv(config.ChannelCatalogDirectoryEnv, t.TempDir())
	var out bytes.Buffer
	prompts := 0
	c := matrixConsole{out: &out, prompt: func(_ context.Context, prompt string) (string, error) {
		prompts++
		switch prompts {
		case 1:
			return "a", nil
		case 2:
			if prompt != "ChannelTerm:ssh:add> " {
				t.Fatal(prompt)
			}
			out.Reset()
			return "", terminalinput.ErrPromptEscape
		case 3:
			if prompt != "ChannelTerm:ssh> " || !strings.Contains(out.String(), "[ChannelTerm] SSH Connections") || strings.Contains(out.String(), "Saved profile configuration") {
				t.Fatal(prompt, &out)
			}
			return "q", nil
		default:
			t.Fatalf("unexpected prompt %s", prompt)
			return "", io.EOF
		}
	}}
	if err := showProfileList(t.Context(), c, false, path, config.SSHStore(path), sshProfilePage, nil); err != nil || prompts != 3 {
		t.Fatal(prompts, err)
	}
}

func TestConnectProfileUsesReviewedDefaultsAndStableID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	store := config.SSHStore(path)
	original, err := store.Create(t.Context(), "missing", config.SSHConnection{ProfileHeader: config.ProfileHeader{Name: "board"}, User: "operator", Host: "before.example"}, true)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	lines := []string{"1", "r", "1", "r", "1", "q"}
	step := 0
	c := matrixConsole{out: &out, prompt: func(ctx context.Context, _ string) (string, error) {
		switch step {
		case 0:
			_, err = config.UpdateDefaults(ctx, path, "missing", func(d *config.UserDefaults) error { d.SSH.Defaults.Port = new(2200); return nil })
		case 2:
			_, err = store.Update(ctx, original.Revision, original.DefaultID, func(p *config.SSHConnection) error { p.Host = "after.example"; return nil })
		}
		if err != nil {
			return "", err
		}
		if step == len(lines) {
			return "", io.EOF
		}
		line := lines[step]
		step++
		return line, nil
	}}
	calls := 0
	open := func(d config.UserDefaults, rows config.ProfileList[config.SSHConnection], id string) error {
		calls++
		selected, err := store.Select(rows, id, false)
		if err != nil {
			return err
		}
		p, _, _, err := config.ResolveSSHSelection(d, selected, "", "", config.SSHSettings{})
		if err != nil || calls != 1 || step != 5 || id != original.DefaultID || p.Host != "after.example" || *p.Port != 2200 {
			t.Fatalf("opened stale selection: %+v, %v, step %d", p, err, step)
		}
		return nil
	}
	if err := showProfileList(t.Context(), c, false, path, store, sshProfilePage, open); err != nil || calls != 1 || strings.Count(out.String(), "Enter r to refresh") != 2 {
		t.Fatal(err, calls, out.String())
	}
}
