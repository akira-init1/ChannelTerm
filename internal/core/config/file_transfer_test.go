package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFileTransferConfigurationRoundTripAndDefaultDisabled(t *testing.T) {
	file := File{FileTransfer: FileTransfer{Root: t.TempDir(), SSH: map[string]FileTransferSSH{"board": {User: "fixture", Host: "192.0.2.1", Port: 2222, PrivateKey: "/fixture/key", KnownHosts: "/fixture/known_hosts"}}}}
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := Save(p, file); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.FileTransfer, file.FileTransfer) {
		t.Fatalf("%+v", got.FileTransfer)
	}
	if err := Save(p, File{}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "file_transfer") {
		t.Fatalf("disabled section persisted: %s", b)
	}
	got, err = Load(p)
	if err != nil || got.FileTransfer.Root != "" {
		t.Fatalf("%+v %v", got.FileTransfer, err)
	}
}

func TestLoadFileTransferIsScopedAndStrict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if _, err := LoadFileTransfer(path); !os.IsNotExist(err) {
		t.Fatalf("missing config: %v", err)
	}
	for _, tc := range []struct {
		data, root string
		valid      bool
	}{
		{"[connection]\ndefault_policy='future'\n[file_transfer]\nroot='example'", "example", true},
		{"[preferences.file_transfer]\ndirectory_mode='files'", "", true},
		{"[file_transfer]\nrott='example'", "", false},
		{"[file_transfer.ssh.board]\nprivate_keys='unknown'", "", false},
		{"[file_transfer]\nroot=123", "", false},
		{"[broken", "", false},
	} {
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadFileTransfer(path)
		if (err == nil) != tc.valid || got.Root != tc.root {
			t.Errorf("load %q: root %q, error %v", tc.data, got.Root, err)
		}
	}
}
