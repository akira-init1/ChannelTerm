package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProtocolProfilesIndependentAndRevisioned(t *testing.T) {
	global := filepath.Join(t.TempDir(), "config.toml")
	serial, ssh := SerialStore(global), SSHStore(global)
	ss, err := serial.List()
	if err != nil {
		t.Fatal(err)
	}
	hs, err := ssh.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		ss, err = serial.Create(t.Context(), ss.Revision, SerialConnection{ProfileHeader: ProfileHeader{Name: name}, Port: "test-port", SerialSettings: SerialSettings{Wake: new(false)}}, name == "b")
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"one", "two"} {
		hs, err = ssh.Create(t.Context(), hs.Revision, SSHConnection{ProfileHeader: ProfileHeader{Name: name}, User: "guest", Host: "example.test", SSHSettings: SSHSettings{IdentityFiles: new([]string{}), WriteTimeout: new("0s")}}, false)
		if err != nil {
			t.Fatal(err)
		}
	}
	if p := hs.Connections[0]; p.IdentityFiles == nil || len(*p.IdentityFiles) != 0 || *p.WriteTimeout != "0s" {
		t.Fatal(p)
	}
	hs, err = ssh.Update(t.Context(), hs.Revision, hs.Connections[0].ID, func(p *SSHConnection) error { p.Port = new(2222); return nil })
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(ssh.path)
	if err != nil {
		t.Fatal(err)
	}
	old := ss.Revision
	id := ss.DefaultID
	ss, err = serial.Update(t.Context(), ss.Revision, id, func(p *SerialConnection) error { p.Name = "renamed"; p.Port = "other"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if ss.Connections[1].ID != id || ss.Connections[1].Name != "renamed" || ss.Connections[1].Wake == nil || *ss.Connections[1].Wake {
		t.Fatal(ss)
	}
	if _, err = serial.DeleteAll(t.Context(), old); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	ss, err = serial.Delete(t.Context(), ss.Revision, id)
	if err != nil || ss.DefaultID != "" {
		t.Fatalf("delete default: %+v %v", ss, err)
	}
	ss, err = serial.DeleteAll(t.Context(), ss.Revision)
	if err != nil || len(ss.Connections) != 0 {
		t.Fatal(ss, err)
	}
	after, err := os.ReadFile(ssh.path)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("SSH file changed", err)
	}
}

func TestOrdinaryConfigurationRejectsDamagedOrUnknownFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, raw := range []string{"", "[serial.profiles.old]\nport='test'", "schema_version=3", "schema_version=2\n[unknown]", "schema_version=2\n[ssh.defaults]\npassword='fake'", "schema_version=2\n[serial.defaults]\nbaud=0", "schema_version=["} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := UpdateDefaults(t.Context(), path, "missing", func(d *UserDefaults) error { t.Fatal("edited invalid config"); return nil })
		if err == nil {
			t.Fatalf("accepted %q", raw)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != raw {
			t.Fatal("changed invalid config", err)
		}
	}
}

func TestDefaultsAndExplicitValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	d, err := ReadDefaults(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err = UpdateDefaults(t.Context(), path, d.Revision, func(d *UserDefaults) error {
		d.Serial.Defaults.Wake = new(true)
		d.Serial.Defaults.BaudRate = new(9600)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	actual, source := ResolveSerialSettings(d.Serial.Defaults, SerialSettings{Wake: new(false)}, SerialSettings{BaudRate: new(19200)})
	if *actual.Wake || *actual.BaudRate != 19200 || *actual.DataBits != 8 || source["wake"] != "profile" || source["baud"] != "request" {
		t.Fatal(actual, source)
	}
}

func TestProfileValidationPreservesInvalidFile(t *testing.T) {
	store := SerialStore(filepath.Join(t.TempDir(), "config.toml"))
	if err := os.MkdirAll(filepath.Dir(store.path), 0700); err != nil {
		t.Fatal(err)
	}
	const header = "schema_version=1\n[[connections]]\nid='CP-serial-0123456789abcdef0123456789abcdef'\nname='example'\nport='test'\n"
	for _, body := range []string{"", "schema_version=99", "schema_version=1\ndefault_profile_id='absent'", header + "password='fixture'", header + "backend='system'", header + "baud=0", header + "channel_id='SER-1'", header + header} {
		if err := os.WriteFile(store.path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.DeleteAll(t.Context(), "missing"); err == nil {
			t.Fatal("accepted invalid profile file")
		}
		data, err := os.ReadFile(store.path)
		if err != nil || string(data) != body {
			t.Fatal("changed invalid file", err)
		}
	}
}

func TestExplicitSerialPortDoesNotSelectDefault(t *testing.T) {
	store := SerialStore(filepath.Join(t.TempDir(), "config.toml"))
	profiles, err := store.Create(t.Context(), "missing", SerialConnection{ProfileHeader: ProfileHeader{Name: "board"}, Port: "port-a", SerialSettings: SerialSettings{Wake: new(true)}}, true)
	if err != nil {
		t.Fatal(err)
	}
	s := SerialSnapshot{Profiles: profiles}
	got, err := s.Resolve("", SerialOverrides{Port: new("port-b")})
	if err != nil || got.Wake || got.Port != "port-b" {
		t.Fatal(got, err)
	}
	if _, err := s.Resolve("board", SerialOverrides{Port: new("port-b")}); err == nil {
		t.Fatal("allowed conflicting endpoint")
	}
}
