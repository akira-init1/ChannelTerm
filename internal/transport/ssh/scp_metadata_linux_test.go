package ssh

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSCPMetadataRejectsSymlinkAncestors checks the exact quoted guard on a
// POSIX filesystem, including a legitimate name containing shell punctuation.
func TestSCPMetadataRejectsSymlinkAncestors(t *testing.T) {
	root := t.TempDir()
	regular := filepath.Join(root, "-quoted ' $literal")
	if err := os.Mkdir(regular, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "alias")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		dir     string
		allowed bool
	}{{regular, true}, {link, false}} {
		target := filepath.Join(tc.dir, "new file")
		command, err := scpMetadataCommand(target, `printf '%s' "$p"`)
		if err != nil {
			t.Fatal(err)
		}
		result, err := exec.CommandContext(t.Context(), "sh", "-c", command).Output()
		if (err == nil) != tc.allowed || (tc.allowed && string(result) != target) {
			t.Fatalf("guard for %q: %v", tc.dir, err)
		}
	}
}
