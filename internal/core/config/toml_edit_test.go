package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSerialProfileEditsPreserveDocument(t *testing.T) {
	for _, source := range []string{
		"[serial.profiles.'dev.one']\nbaud = 9_600 # original\ncustom = 'leave'",
		"serial.profiles.'dev.one'.baud = 9600\nserial.profiles.'dev.one'.custom = 'leave'",
		"[serial]\nprofiles = { 'dev.one' = { baud = 9600, custom = 'leave' } }",
		"serial = { profiles = { 'dev.one' = { custom = 'leave' } } }",
		"[serial.profiles.'dev.one']\ncustom = 'leave'\nwake = true",
	} {
		path := filepath.Join(t.TempDir(), "test.toml")
		const suffix = "\r\n[custom]\r\nnotes = 'keep' # UTF-8 comment: café\r\n[ssh.bindings]\r\n'root@board:22' = 'my_key'"
		data := strings.ReplaceAll(source, "\n", "\r\n") + suffix
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		p := builtinSerialProfile()
		p.Port = "COM8"
		for range 2 {
			if err := StoreSerialProfile(path, "dev.one", p); err != nil {
				t.Fatalf("%q: %v", source, err)
			}
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.HasSuffix(got, []byte(suffix)) || !bytes.Contains(got, []byte("custom = 'leave'")) || strings.Count(string(got), "115200") != 1 || strings.Contains(strings.ReplaceAll(string(got), "\r\n", ""), "\n") {
			t.Fatalf("saved %q: %v", got, err)
		}
		if strings.Contains(source, "# original") && !strings.Contains(string(got), "baud = 115200 # original") {
			t.Fatal(string(got))
		}
		f, err := Load(path)
		if err != nil || f.Serial.Default != "" || f.Serial.Profiles["dev.one"] != p {
			t.Fatalf("%+v %v", f, err)
		}
	}
}

func TestMixedConfigEditsAndFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[broken"), 0600); err != nil {
		t.Fatal(err)
	}
	p := builtinSerialProfile()
	p.Port = "COM9"
	if err := StoreSerialProfile(path, "new", p); err == nil {
		t.Fatal("accepted invalid input")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "[broken" {
		t.Fatalf("%s: %v", b, err)
	}
	const header = "[serial]\ndefault = 'old' # keep\n[serial.profiles.old]\nport = 'COM8'\n"
	if err := os.WriteFile(path, []byte(header), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	go func() { done <- StoreSerialProfile(path, "new", p) }()
	go func() {
		done <- withConfigLock(path, func() error { return saveSSHBinding(path, "user@board:22", "key") })
	}()
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	f, err := Load(path)
	if err != nil || f.Serial.Default != "old" || f.Serial.Profiles["new"] != p || f.SSH.Bindings["user@board:22"] != "key" {
		t.Fatalf("%+v %v", f, err)
	}
	before, _ := os.Stat(path)
	if err := StoreSerialProfile(path, "new", p); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	if !os.SameFile(before, after) {
		t.Fatal("unchanged profile replaced the file")
	}
}
