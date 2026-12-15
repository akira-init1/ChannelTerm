package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveSSHBindingPreservesDocument(t *testing.T) {
	const target = "root@board.example:22"
	const original = "# User configuration\n[custom]\nnotes = '''\n[ssh.bindings]\nignored = true\n'''\n"
	const line = "\"root@board.example:22\"  =  'old'  # keep this\n"
	for _, tc := range []struct {
		name, input string
		rebind      bool
	}{
		{"new section", original, false},
		{"empty table", original + "[ssh.bindings] # my keys", false},
		{"table", "[ssh.bindings] # keys\n'other@host:22' = 'other'\n" + original, false},
		{"quoted table", original + "[ 'ssh' . \"bindings\" ] # keys\n" + line, true},
		{"dotted", "ssh.bindings." + line + original, true},
		{"multiline", "[ssh.bindings]\n'root@board.example:22' = '''old''' # note\n" + original, true},
		{"escaped key", "[ssh.bindings]\n\"root@board\\u002Eexample:22\" = 'old'\n" + original, true},
		{"dotted sibling", "[ssh]\nbindings.'other@host:22' = 'other'\n" + original, false},
		{"inline", "ssh = { bindings = { 'root@board.example:22' = 'old' }, option = 2 }\n" + original, true},
		{"empty inline", "[ssh]\nbindings = {}\n" + original, false},
		{"inline dotted", "ssh = { bindings.'other@host:22' = 'other' }\n" + original, false},
		{"inline other", "ssh = { option = 2 }\n" + original, false},
		{"unrelated dotted", "ssh.other = 2\n" + original, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tc.input), 0600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := saveSSHBinding(path, target, "qa050"); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got := string(data)
			if !strings.Contains(got, original) || strings.Count(got, "qa050") != 1 {
				t.Fatalf("unexpected document: %q", got)
			}
			if tc.rebind && got != strings.Replace(tc.input, "'old'", "'qa050'", 1) {
				t.Fatalf("only the old key name should change: %q", got)
			}
			file, err := Load(path)
			if err != nil || file.SSH.Bindings[target] != "qa050" {
				t.Fatalf("binding not saved: %+v, %v", file.SSH, err)
			}
			if strings.Contains(tc.input, "other@host") && file.SSH.Bindings["other@host:22"] != "other" {
				t.Fatal("sibling binding changed")
			}
		})
	}
}

func TestConcurrentSSHBindingsPreserveOtherSettings(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(key, home)
	}
	key, err := SSHIdentityPath("qa050")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(key), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	targets := []string{"root@board:22", "Root@board:22", "test'o@[::1]:2222"}
	result := make(chan error, len(targets))
	for _, target := range targets {
		go func() { result <- BindSSHIdentity(target, "qa050") }()
	}
	for range targets {
		if err := <-result; err != nil {
			t.Error(err)
		}
	}
	path, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), defaultTemplate) {
		t.Fatalf("template not preserved: %q, %v", data, err)
	}
	file, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range targets {
		if file.SSH.Bindings[target] != "qa050" {
			t.Errorf("missing binding for %q", target)
		}
	}
}

func TestSaveSSHBindingRejectsInvalidConfigWithoutWriting(t *testing.T) {
	for _, input := range []string{"[broken", "[connection]\ndefault_policy = 'bad'\n"} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if err := saveSSHBinding(path, "root@board:22", "qa050"); err == nil {
			t.Fatal("accepted invalid configuration")
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != input {
			t.Fatalf("configuration changed: %q, %v", got, err)
		}
	}
}
