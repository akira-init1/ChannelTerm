package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProfileReplaceSharingViolationAndRetry(t *testing.T) {
	store := SSHStore(filepath.Join(t.TempDir(), "config.toml"))
	snapshot, err := store.Create(t.Context(), "missing", SSHConnection{ProfileHeader: ProfileHeader{Name: "one"}, User: "operator", Host: "example.test"}, true)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(store.path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, saveErr := store.DeleteAll(t.Context(), snapshot.Revision)
	if err := windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	if saveErr == nil {
		t.Fatal("unexpected replacement of delete-denying handle")
	}
	got, err := os.ReadFile(store.path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("failed replacement altered original", err)
	}
	temps, err := filepath.Glob(filepath.Join(filepath.Dir(store.path), ".ssh.toml-*"))
	if err != nil || len(temps) != 0 {
		t.Fatal(temps, err)
	}
	if _, err := store.DeleteAll(t.Context(), snapshot.Revision); err != nil {
		t.Fatal(err)
	}
}
