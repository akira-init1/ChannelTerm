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

func TestConfigurationMatrixRequiresRefreshAfterConcurrentEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var out bytes.Buffer
	lines := []string{"1", "b", "9600", "w+", "r", "b=19200", "w+", "ESC", "4", "m=tar", "ESC", "2", "p=2202", "j", "s", "ESC", "3", "h-", "ESC", "5", "m=append", "m=invalid", "ESC", "6", "ESC", "q"}
	c := matrixConsole{out: &out, prompt: func(ctx context.Context, prompt string) (string, error) {
		if len(lines) == 0 {
			return "", io.EOF
		}
		if prompt == "ChannelTerm:config:storage> " && (!strings.Contains(out.String(), "serial.toml") || !strings.Contains(out.String(), "ssh.toml")) {
			t.Fatal(out.String())
		}
		value := lines[0]
		lines = lines[1:]
		if value == "ESC" {
			return "", terminalinput.ErrPromptEscape
		}
		if value == "9600" {
			_, err := config.UpdateDefaults(ctx, path, "missing", func(d *config.UserDefaults) error { d.Serial.Defaults.DataBits = new(7); return nil })
			if err != nil {
				t.Fatal(err)
			}
		}
		return value, nil
	}}
	if err := showConfiguration(t.Context(), c, path); err != nil {
		t.Fatal(err)
	}
	d, err := config.ReadDefaults(path)
	if err != nil || len(lines) != 0 || strings.Count(out.String(), "Enter r to refresh") != 2 {
		t.Fatalf("remaining %v error %v output %s", lines, err, &out)
	}
	if d.CLI.MenuRefresh == nil || *d.CLI.MenuRefresh != "append" || !strings.Contains(out.String(), "inline or append") || *d.Serial.Defaults.DataBits != 7 || *d.Serial.Defaults.BaudRate != 19200 || !*d.Serial.Defaults.Wake || *d.FileTransfer.DirectoryMode != "tar" || *d.SSH.Defaults.Port != 2202 || d.SSH.Defaults.IdentityFiles == nil || len(*d.SSH.Defaults.IdentityFiles) != 0 || *d.Terminal.Highlight {
		t.Fatalf("saved settings %#v", d)
	}
	out.Reset()
	if err := runConfiguration(t.Context(), []string{"--config", path}, strings.NewReader("s\nb=1\n"), &out); err != nil || strings.Contains(out.String(), "ChannelTerm:config>") {
		t.Fatal(err, &out)
	}
	after, err := config.ReadDefaults(path)
	if err != nil || after.Revision != d.Revision {
		t.Fatal("redirected input changed settings", err)
	}
}
