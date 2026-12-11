//go:build linux

package command

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSSHInteractiveAuthentication uses a real Linux PTY and generated-key
// loopback server. It needs no external sshd or personal credentials.
func TestSSHInteractiveAuthentication(t *testing.T) {
	for _, mode := range []string{"accept", "reject", "cancel-host", "cancel-password", "wrong-password", "known-host"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			configDir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", configDir)
			t.Setenv(httpAuthTokenEnvVar, "fixture-auth-token")
			args, _ := sshCommandServerWithPassword(t, true)
			var filtered []string
			trust := filepath.Join(configDir, "channelterm", "ssh", "known_hosts")
			var serverRecord []byte
			for i := 0; i < len(args); i++ {
				if args[i] == "--identity" {
					i++
					continue
				}
				if args[i] == "--known-hosts" {
					i++
					var err error
					serverRecord, err = os.ReadFile(args[i])
					if err != nil {
						t.Fatal(err)
					}
					continue
				}
				filtered = append(filtered, args[i])
			}
			// Even a matching OpenSSH record must not suppress first-use confirmation.
			systemTrust := filepath.Join(home, ".ssh", "known_hosts")
			if err := os.MkdirAll(filepath.Dir(systemTrust), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(systemTrust, serverRecord, 0600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				got, err := os.ReadFile(systemTrust)
				if err != nil || !bytes.Equal(got, serverRecord) {
					t.Errorf("OpenSSH trust file changed: %v", err)
				}
			})
			if mode == "known-host" {
				if err := os.MkdirAll(filepath.Dir(trust), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(trust, serverRecord, 0600); err != nil {
					t.Fatal(err)
				}
			}
			owner := startSSHPTYProcess(t, append([]string{"ssh"}, filtered...))
			if mode != "known-host" {
				owner.wait(0, "Trust and save this host key (yes/no)? ")
				if mode == "reject" || mode == "cancel-host" {
					if mode == "reject" {
						owner.write("no\r")
					} else {
						owner.write("\x03")
					}
					owner.waitExit(false)
					if _, err := os.Stat(trust); !os.IsNotExist(err) {
						t.Fatal("rejected trust was persisted")
					}
					return
				}
				owner.write("yes\r")
			}
			owner.wait(0, "'s password: ")
			if got, err := os.ReadFile(trust); err != nil || !bytes.Equal(got, serverRecord) {
				t.Fatalf("expected accepted server key in ChannelTerm trust file: %v", err)
			}
			if mode == "cancel-password" {
				owner.write("\x03")
				owner.waitExit(false)
				return
			}
			if mode == "wrong-password" {
				for i := 0; i < 3; i++ {
					after := len(owner.output.String())
					owner.write("fixture-wrong-password\r")
					if i < 2 {
						owner.wait(after, "'s password: ")
					}
				}
				owner.waitExit(false)
			} else {
				owner.write("fixture-password\r")
				owner.wait(0, "test-shell$ ")
				owner.write("uname -a\n")
				owner.wait(0, "Linux test-kernel")
				owner.write("\x1dq")
				owner.waitExit(true)
			}
			if strings.Contains(owner.output.String(), "fixture-password") || strings.Contains(owner.output.String(), "fixture-wrong-password") {
				t.Fatal("password appeared in terminal output")
			}
			if mode == "known-host" && strings.Contains(owner.output.String(), "Trust and save") {
				t.Fatal("known host prompted")
			}
		})
	}
}
