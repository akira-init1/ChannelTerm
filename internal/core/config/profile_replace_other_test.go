//go:build !windows

package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProfileStorePreservesReadOnlyFileAndRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	before, err := EnsureDefaults(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateDefaults(t.Context(), path, before.Revision, func(d *UserDefaults) error { d.Serial.Defaults.Wake = new(true); return nil }); !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	linked := filepath.Join(root, "link.toml")
	if err := os.Symlink(path, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDefaults(linked); err == nil {
		t.Fatal("followed configuration symlink")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, got) {
		t.Fatal("changed read-only file", err)
	}
}
