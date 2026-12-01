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

func TestHostStartupValidatesOnlyPublishedGrantFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if file, err := LoadHostOrCreate(path); err != nil || file.FileTransfer.Root != "" {
		t.Fatalf("new Host configuration: root %q, err %v", file.FileTransfer.Root, err)
	}
	const settings = "[extension]\nfuture = true\n[host]\nidle_exit_timeout = '5m'\n[file_transfer]\nroot = 'example'\n"
	for _, tc := range []struct {
		name, extra string
		allow       bool
	}{
		{"unrelated extension", "", true},
		{"unrelated unpublished rule", "[terminal_access.board]\nfuture = true\n", true},
		{"unknown nested file permission", "[[file_transfer.channel_grants.board.allow]]\nfuture = true\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(settings+tc.extra), 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := LoadHostOrCreate(path)
			grant, reloadErr := LoadFileTransfer(path)
			if (err == nil) != tc.allow || (reloadErr == nil) != tc.allow {
				t.Fatalf("startup error = %v, reload error = %v", err, reloadErr)
			}
			if tc.allow && (file.Host.IdleExitTimeout != "5m" || grant.Root != "example" || !reflect.DeepEqual(grant, file.FileTransfer)) {
				t.Fatal("Host startup lost settings or published a different grant")
			}
			if !tc.allow && !reflect.DeepEqual(file, File{}) {
				t.Fatal("invalid permission exposed a partial startup configuration")
			}
		})
	}
}

func TestTerminalReadGrantConfiguration(t *testing.T) {
	const channel = "CH-0123456789abcdef0123456789abcdef"
	const agent = "CL-0123456789abcdef0123456789abcdef"
	tag := CredentialGenerationTag("fixture")
	path := filepath.Join(t.TempDir(), "config.toml")
	rule := "[terminal_access.'" + channel + "']\nendpoint='/dev/ttyUSB0'\nread={'" + agent + "'='" + tag + "'}\n"
	write := func(value string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(rule)
	if err := Update(path, func(f *File) error {
		f.Host.IdleExitTimeout = "5m"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	grants, err := LoadTerminalAccess(path)
	if err != nil || grants[channel].Endpoint != "/dev/ttyUSB0" || grants[channel].Read[agent] != tag {
		t.Fatal("unrelated update changed the durable rule", err)
	}
	for _, suffix := range []string{"typo=true", "ssh_port='abc'", "[broken"} {
		write(rule + suffix)
		if candidate, err := LoadTerminalAccess(path); err == nil || candidate != nil {
			t.Fatal("invalid document exposed a partial candidate", suffix)
		}
	}
	for _, read := range []map[string]string{{agent: strings.ToUpper(tag)}, {agent: ""}, {strings.ToLower(agent): tag}} {
		if err := (TerminalAccessRule{Read: read}).ValidateReaders(); err == nil {
			t.Fatal("accepted a malformed issuance or client ID")
		}
	}
}

func TestLegacyLiveFileGrantsRequireExplicitReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	const original = "# operator note\n[file_transfer.live_sessions]\nboard = ['CL-example']\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFileTransfer(path); err == nil {
		t.Error("accepted a list of bare client IDs as a live file grant")
	}
	if err := Update(path, func(*File) error { return nil }); err == nil {
		t.Error("rewrote a configuration containing obsolete live grants")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != original {
		t.Fatal("original configuration was not preserved", err)
	}
}
