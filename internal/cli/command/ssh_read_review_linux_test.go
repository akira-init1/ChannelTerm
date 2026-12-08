package command

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSSHReviewDirectoryRejectsUnprotectedPaths(t *testing.T) {
	parent := t.TempDir()
	private := filepath.Join(parent, "host")
	if err := os.Mkdir(private, 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkReviewDirectory(private); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	if err := checkReviewDirectory(link); err == nil {
		t.Fatal("accepted symlink as operator directory")
	}
	if err := os.Chmod(private, 0750); err != nil {
		t.Fatal(err)
	}
	if err := checkReviewDirectory(private); err == nil {
		t.Fatal("accepted shared Host directory")
	}
	if err := os.Chmod(private, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0777); err != nil {
		t.Fatal(err)
	}
	if err := checkReviewDirectory(private); err == nil {
		t.Fatal("accepted replaceable directory")
	}
}
