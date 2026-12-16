package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewedEncodingRejectsStaleAlias(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := StoreSSHAlias(path, "board", "user@host:22", "GBK", File{}); err != nil {
		t.Fatal(err)
	}
	before, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := StoreSSHAlias(path, "board", "user@host:22", "CP866", before); err != nil {
		t.Fatal(err)
	}
	if err := StoreSSHAlias(path, "board", "user@other:22", "UTF-8", before); err == nil {
		t.Fatal("stale encoding was accepted")
	}
	after, err := Load(path)
	if err != nil || after.Preferences.SSHEncoding["board"] != "CP866" || after.SSH.Aliases["board"] != "user@host:22" {
		t.Fatal(after, err)
	}
}

func TestStoreReviewedProfilesRejectStaleChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("# keep\n[other]\nvalue = 4\n[ssh.bindings]\n'root@board:22' = 'lab'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := StoreSSHAlias(path, "board", "root@board:22", "UTF-8", before); err != nil {
		t.Fatal(err)
	}
	if err := StoreSSHAlias(path, "board", "root@other:22", "UTF-8", before); err == nil {
		t.Fatal("overwrote concurrently created alias")
	}
	profile := SerialProfile{Port: "COM4", BaudRate: 921600, DataBits: 7, Parity: "even", StopBits: "2", FlowControl: "none", Wake: true}
	if err := StoreReviewedSerialProfile(path, "board", profile, "UTF-8", before); err != nil {
		t.Fatal(err)
	}
	if err := StoreReviewedSerialProfile(path, "board", SerialProfile{Port: "COM8"}, "UTF-8", before); err == nil {
		t.Fatal("overwrote concurrently created profile")
	}
	state, err := Load(path)
	if err != nil || state.SSH.Aliases["board"] != "root@board:22" || state.SSH.Bindings["root@board:22"] != "lab" || state.Serial.Profiles["board"] != profile {
		t.Fatalf("%+v %v", state, err)
	}
	if err := StoreSSHAlias(path, "board", "root@other:2222", "UTF-8", state); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "# keep") || !strings.Contains(string(data), "value = 4") || !strings.Contains(string(data), "root@other:2222") {
		t.Fatalf("%s, %v", data, err)
	}
}
