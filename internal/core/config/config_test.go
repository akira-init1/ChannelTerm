package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOrCreateCreatesMinimalTemplateOnlyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	file, err := LoadOrCreate(path)
	if err != nil {
		t.Fatalf("LoadOrCreate() error = %v", err)
	}
	policy, err := file.ConnectionPolicy()
	if err != nil {
		t.Fatalf("ConnectionPolicy() error = %v", err)
	}
	if policy != "ask" {
		t.Errorf("ConnectionPolicy() = %q, want ask", policy)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !strings.Contains(string(before), "[connection]") {
		t.Errorf("template = %q, want connection section", before)
	}
	if _, err := LoadOrCreate(path); err != nil {
		t.Fatalf("second LoadOrCreate() error = %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() after second load error = %v", err)
	}
	if string(after) != string(before) {
		t.Error("LoadOrCreate() changed an existing configuration file")
	}
}

func TestSaveAtomicallyReplacesConfigurationWithoutTemporaryFiles(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.toml")
	if err := os.WriteFile(path, []byte("invalid = ["), 0o600); err != nil {
		t.Fatal(err)
	}
	want := File{Host: Host{IdleExitTimeout: "5m"}}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() after Save error = %v", err)
	}
	if got.Host != want.Host {
		t.Errorf("saved configuration = %+v, want board profile", got)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.toml" {
		t.Errorf("configuration directory entries = %v, want only config.toml", entries)
	}
}

func TestUpdatePreservesUnrecognizedConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, section string }{
		{"terminal grant", "[terminal_access.saved]\nendpoint = 'test-port'\n[terminal_access.saved.future_rule]\nagent = 'example'\n"},
		{"file grant", "[[file_transfer.channel_grants.saved.allow]]\nfuture_condition = 'example'\n"},
		{"unrelated table", "[extension]\nsetting = 'example'\n"},
		{"empty table", "[extension]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			original := "# operator notes\n[connection]\ndefault_policy = 'ask'\n" + tc.section
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadOrCreate(path); err != nil {
				t.Fatalf("read-only load: %v", err)
			}
			called := false
			err := Update(path, func(file *File) error {
				called = true
				file.Host.IdleExitTimeout = "3m"
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), "unrecognized fields") || called {
				t.Errorf("update = %v, callback called = %v, want rejection before editing", err, called)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != original {
				t.Errorf("original configuration was not preserved: read error = %v", err)
			}
		})
	}
}

func TestUpdatePreservesConcurrentChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	errs := make(chan error, 2)
	for _, name := range []string{"left", "right"} {
		name := name
		go func() {
			errs <- Update(path, func(file *File) error {
				started <- struct{}{}
				if name == "left" {
					<-release
				}
				file.ManualOnly = append(file.ManualOnly, ManualConnection{Transport: "serial", Endpoint: name})
				return nil
			})
		}()
	}
	<-started
	close(release)
	if err := <-errs; err != nil {
		t.Fatalf("first Update() error = %v", err)
	}
	if err := <-errs; err != nil {
		t.Fatalf("second Update() error = %v", err)
	}
	file, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.ManualOnly) != 2 || file.ManualOnly[0].Endpoint == file.ManualOnly[1].Endpoint {
		t.Fatal("lost concurrent change")
	}
}

func TestLoadResolvesConnectionPolicyAndRejectsInvalidValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, tt := range []struct {
		name    string
		policy  string
		wantErr string
	}{
		{name: "auto", policy: "auto"},
		{name: "deny", policy: "deny"},
		{name: "invalid", policy: "xxx", wantErr: `connection default policy is invalid: "xxx"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := "[connection]\ndefault_policy = \"" + tt.policy + "\"\n"
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			file, err := Load(path)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("Load() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			policy, err := file.ConnectionPolicy()
			if err != nil {
				t.Fatalf("ConnectionPolicy() error = %v", err)
			}
			if string(policy) != tt.policy {
				t.Errorf("ConnectionPolicy() = %q, want %q", policy, tt.policy)
			}
		})
	}
}

func TestDefaultPathUsesUserConfigDirectory(t *testing.T) {
	path, err := DefaultPath()
	if err != nil {
		t.Fatalf("DefaultPath() error = %v", err)
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir() error = %v", err)
	}
	want := filepath.Join(directory, applicationDirectory, configurationFile)
	if path != want {
		t.Errorf("DefaultPath() = %q, want %q", path, want)
	}
}

func TestDefaultStatePathUsesUserConfigDirectory(t *testing.T) {
	path, err := DefaultStatePath()
	if err != nil {
		t.Fatalf("DefaultStatePath() error = %v", err)
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("UserConfigDir() error = %v", err)
	}
	want := filepath.Join(directory, applicationDirectory, stateFile)
	if path != want {
		t.Errorf("DefaultStatePath() = %q, want %q", path, want)
	}
}
