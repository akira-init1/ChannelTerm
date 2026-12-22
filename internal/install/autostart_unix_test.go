//go:build linux || darwin

package install

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnixAutostartFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	u := &user.User{Uid: "1234", Username: "test", HomeDir: home}
	for _, platform := range []string{"linux", "darwin"} {
		for _, boot := range []bool{true, false} {
			job, err := unixStartupFile(platform, u, filepath.Join(home, "test & space", "channelterm"), boot)
			if err != nil {
				t.Fatal(err)
			}
			if boot && !strings.Contains(job.body, "User=1234") && !strings.Contains(job.body, "<key>UserName</key><string>test</string>") {
				t.Fatal("missing user", job)
			}
			if platform == "darwin" && !strings.Contains(job.body, "&amp;") {
				t.Fatal("unescaped plist")
			}
			// Never write a system directory, including in privileged test processes.
			root := t.TempDir()
			job.path = filepath.Join(root, filepath.Base(job.path))
			if job.link != "" {
				job.link = filepath.Join(root, "wants", filepath.Base(job.path))
			}
			if enabled, err := job.check(); enabled || err != nil {
				t.Fatal(enabled, err)
			}
			if _, err = job.change(true); err != nil {
				t.Fatal(err)
			}
			if enabled, err := job.check(); !enabled || err != nil {
				t.Fatal(enabled, err)
			}
			if _, err = job.change(false); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(job.path, []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = job.check(); err == nil {
				t.Fatal("adopted foreign job")
			}
		}
	}
}
