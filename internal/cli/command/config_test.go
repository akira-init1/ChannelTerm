package command

import (
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

func TestConfigurationSSHResolution(t *testing.T) {
	path := filepath.Join(t.TempDir(), "global.toml")
	ctx := t.Context()
	_, err := config.UpdateDefaults(ctx, path, "missing", func(d *config.UserDefaults) error {
		d.SSH.Defaults.Port = new(2200)
		d.SSH.Defaults.KeepaliveInterval = new("20s")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	store := config.SSHStore(path)
	_, err = store.Create(ctx, "missing", config.SSHConnection{ProfileHeader: config.ProfileHeader{Name: "server"}, User: "user", Host: "2001:db8::1", SSHSettings: config.SSHSettings{KeepaliveInterval: new("0s"), IdentityFiles: new([]string{})}}, true)
	if err != nil {
		t.Fatal(err)
	}
	p, _, sources, err := config.ResolveSSHConnection(path, "", "", "", config.SSHSettings{Port: new(2222)})
	if err != nil || p.Host != "2001:db8::1" || *p.Port != 2222 || *p.KeepaliveInterval != "0s" || p.IdentityFiles == nil || sources["port"] != "request" || sources["keepalive_interval"] != "profile" {
		t.Fatal(p, sources, err)
	}
	p, _, _, err = config.ResolveSSHConnection(path, "", "other", "example.test", config.SSHSettings{})
	if err != nil || p.ID != "" || *p.Port != 2200 || p.IdentityFiles != nil {
		t.Fatal(p, err)
	}
	if _, _, _, err = config.ResolveSSHConnection(path, "server", "other", "example.test", config.SSHSettings{}); err == nil {
		t.Fatal("accepted conflicting destination")
	}
}
