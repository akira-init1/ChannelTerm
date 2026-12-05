package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTransferPreferencesDefaultsValidationAndPreservation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	p, err := LoadTransferPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode, _ := p.Mode(); mode != "ask" {
		t.Fatal(mode)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("read created configuration")
	}
	for _, mode := range []string{"ask", "tar", "files"} {
		if err := SaveTransferPreferences(t.Context(), path, TransferPreferences{DirectoryMode: mode}); err != nil {
			t.Fatal(err)
		}
		p, err := LoadTransferPreferences(path)
		if err != nil || p.DirectoryMode != mode {
			t.Fatal(p, err)
		}
	}
	if err := os.WriteFile(path, []byte("schema_version=2\n[file_transfer]\ndirectory_mode = 'zip'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTransferPreferences(path); err == nil || !strings.Contains(err.Error(), "directory_mode") {
		t.Fatal(err)
	}
}
