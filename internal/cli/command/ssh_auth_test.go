package command

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

func TestSSHIdentityDiscoveryAndExplicitSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(dir, "id_ed25519"), filepath.Join(dir, "id_rsa")
	for _, file := range []string{first, second} {
		if err := os.WriteFile(file, []byte("fixture path discovery only"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("APPDATA", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	path, err := config.SSHIdentityPath(config.DefaultSSHIdentity)
	if err != nil {
		t.Fatal(err)
	}
	cfg := sshtransport.Config{User: "root", Host: "board"}
	if err := configureSSHAuthentication(&cfg, strings.NewReader(""), os.Stdout); err == nil {
		t.Fatal("used a system identity")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture path discovery only"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := configureSSHAuthentication(&cfg, strings.NewReader(""), os.Stdout); err != nil || cfg.PrivateKeyPath != path {
		t.Fatalf("default=%+v, %v", cfg, err)
	}
	var selected identityFlags
	selected.Set("explicit-first")
	selected.Set("explicit-second")
	cfg = sshtransport.Config{}
	selected.configure(&cfg)
	if err := configureSSHAuthentication(&cfg, strings.NewReader(""), os.Stdout); err != nil {
		t.Fatal(err)
	}
	if cfg.PrivateKeyPath != "explicit-first" || !reflect.DeepEqual(cfg.PrivateKeyPaths, []string{"explicit-second"}) {
		t.Fatal("defaults mixed with explicit identities")
	}
	if cfg.KeyPassphrase != nil || cfg.Password != nil {
		t.Fatal("nonterminal received interactive callbacks")
	}
}
