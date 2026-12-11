package command

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

func TestSSHSetupBindingAndFileCommandSelection(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(k, home)
	}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := Run(context.Background(), args, strings.NewReader(""), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	pub := run("setup", "key")
	if !strings.HasPrefix(pub, "ssh-ed25519 ") || run("setup", "key") != pub {
		t.Fatal("unstable default public key")
	}
	run("setup", "key", "--name", "vendor_key")
	run("ssh", "key", "bind", "vendor_key", "user@[::1]", "-p", "2222")
	for _, protocol := range []string{"sftp", "scp"} {
		for _, tc := range []struct{ port, identity string }{{"2222", "vendor_key"}, {"22", config.DefaultSSHIdentity}} {
			args := []string{"user@[::1]", "put", "local.bin", "remote.bin", "-p", tc.port}
			invoked := false
			err := runSSHFiles(context.Background(), protocol, args, strings.NewReader(""), io.Discard, func(_ context.Context, r app.SSHFilesRequest) (app.SSHFilesResult, error) {
				invoked = true
				if filepath.Base(r.Config.PrivateKeyPath) != tc.identity {
					t.Errorf("%s: selected %q", protocol, r.Config.PrivateKeyPath)
				}
				return app.SSHFilesResult{}, nil
			})
			if err != nil || !invoked {
				t.Fatalf("%s: %v", protocol, err)
			}
		}
	}
	vendor, _ := config.SSHIdentityPath("vendor_key")
	if err := os.Remove(vendor); err != nil {
		t.Fatal(err)
	}
	cfg := sshtransport.Config{User: "user", Host: "::1", Port: 2222}
	if err := selectSSHIdentity(&cfg); err == nil {
		t.Fatal("broken binding silently fell back")
	}
	cfg.PrivateKeyPath = "explicit"
	if err := selectSSHIdentity(&cfg); err != nil || cfg.PrivateKeyPath != "explicit" {
		t.Fatal("explicit -i did not override binding")
	}
	for _, args := range [][]string{{"setup", "key", "--name", "../outside"}, {"ssh", "key", "bind", "unknown", "user@board"}, {"ssh", "key", "bind", "../bad", "user@board"}, {"ssh", "key", "bind", "vendor_key", "user@board", "-p", "0"}} {
		if err := Run(context.Background(), args, strings.NewReader(""), io.Discard, io.Discard); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
}
