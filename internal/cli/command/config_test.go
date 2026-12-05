package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestConfigurationJSONAndHostUseSameProfileRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var out bytes.Buffer
	run := func(body string, args ...string) error {
		out.Reset()
		return runConfiguration(t.Context(), append([]string{"--config", path}, args...), strings.NewReader(body), &out)
	}
	if err := run(`{"name":"board","port":"fixture","wake":false}`, "--revision", "missing", "serial", "create"); err != nil {
		t.Fatal(err)
	}
	var list config.ProfileList[config.SerialConnection]
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || len(list.Connections) != 1 {
		t.Fatal(err, out.String())
	}
	if err := run(`{"baud":38400}`, "--id", list.Connections[0].ID, "serial", "resolve"); err != nil {
		t.Fatal(err)
	}
	var preview struct {
		Connection config.SerialConnection
		Sources    map[string]string
	}
	if err := json.Unmarshal(out.Bytes(), &preview); err != nil || *preview.Connection.BaudRate != 38400 || preview.Sources["baud"] != "request" {
		t.Fatal(out.String(), err)
	}
	manager := session.NewManager()
	defer manager.Close()
	host, err := app.New(app.Dependencies{Manager: manager, Serial: app.SerialDependencies{ConfigPath: func() (string, error) { return path, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := host.ReadSerialProfiles(t.Context())
	if err != nil || len(snapshot.Profiles) != 1 || snapshot.Profiles[0].ID != list.Connections[0].ID || snapshot.Revision != list.Revision {
		t.Fatal(snapshot, err)
	}
	p := snapshot.Profiles[0].Profile
	if err := run("", "--id", list.Connections[0].ID, "--revision", snapshot.Revision, "serial", "delete-all"); err == nil {
		t.Fatal("delete-all accepted a single-profile scope")
	}
	p.BaudRate = 9600
	if err := host.SaveSerialProfile(t.Context(), "board", p, true, snapshot.Revision); err != nil {
		t.Fatal(err)
	}
	if err := run(`{"wake":true}`, "--revision", snapshot.Revision, "--id", list.Connections[0].ID, "serial", "update"); !errors.Is(err, config.ErrRevisionConflict) {
		t.Fatal(err)
	}
	if err := run("", "serial", "list"); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &list); err != nil || *list.Connections[0].BaudRate != 9600 {
		t.Fatal(err, out.String())
	}
}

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
