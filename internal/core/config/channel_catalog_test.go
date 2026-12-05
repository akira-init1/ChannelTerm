package config

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedCatalogKeepsHostCredentialsIndependent(t *testing.T) {
	primary, secondary, shared := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv(HostConfigDirectoryEnv, primary)
	t.Setenv(ChannelCatalogDirectoryEnv, "")
	catalog, err := DefaultChannelCatalog()
	if err != nil || catalog.Path != filepath.Join(primary, "channels.json") {
		t.Fatal("default catalog", catalog, err)
	}
	t.Setenv(ChannelCatalogDirectoryEnv, "relative")
	if _, err := DefaultChannelCatalog(); err == nil {
		t.Fatal("accepted a working-directory-dependent catalog")
	}
	t.Setenv(ChannelCatalogDirectoryEnv, shared)
	catalog, err = DefaultChannelCatalog()
	if err != nil || catalog.Path != filepath.Join(shared, "channels.json") {
		t.Fatal("shared catalog", catalog, err)
	}
	first, err := DefaultClientStore()
	if err != nil {
		t.Fatal(err)
	}
	agent, token, err := first.Register("fixture", "agent")
	if err != nil {
		t.Fatal(err)
	}
	channel, err := catalog.Create(t.Context(), "bench", "ssh", "fixture@target.test", 22)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetVisibility(t.Context(), first, channel.ID, agent.ID, true); err != nil {
		t.Fatal(err)
	}
	snapshot, err := os.ReadFile(catalog.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(HostConfigDirectoryEnv, secondary)
	otherCatalog, err := DefaultChannelCatalog()
	if err != nil || otherCatalog != catalog {
		t.Fatal("other Host lost the shared catalog", otherCatalog, err)
	}
	second, err := DefaultClientStore()
	if err != nil || second.Path == first.Path {
		t.Fatal("Host credential stores overlap", err)
	}
	if _, ok, err := second.Authenticate(token); err != nil || ok {
		t.Fatal("second Host accepted the first Host's credential", err)
	}
	if _, err := first.RevokeAgent(agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetVisibility(t.Context(), first, channel.ID, agent.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalog.Path, snapshot, 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := first.Authenticate(token); err != nil || ok {
		t.Fatal("restoring a shared catalog restored a revoked credential", err)
	}
}

func TestChannelCatalogPreservesV1BeforeExplicitEdit(t *testing.T) {
	const id = "CH-0123456789abcdef0123456789abcdef"
	const agent = "CL-0123456789abcdef0123456789abcdef"
	const pin = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	tag := strings.Repeat("1", 64)
	original := "{ \"version\": 1, \"channels\": [{\"id\":\"" + id + "\",\"name\":\"bench\",\"endpoint\":\"dev@host\",\"backend\":\"ssh\",\"ssh_port\":22,\"readers\":{\"" + agent + "\":\"" + tag + "\"}}] }\r\n"
	for _, backup := range []string{"missing", "matching", "conflicting", "directory"} {
		t.Run(backup, func(t *testing.T) {
			s := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
			if err := os.WriteFile(s.Path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			assertFile := func(path, want string) {
				t.Helper()
				got, err := os.ReadFile(path)
				if err != nil || string(got) != want {
					t.Fatalf("unexpected contents of %s: %q, %v", path, got, err)
				}
			}
			visible, err := s.VisibleTo(agent, tag)
			if err != nil || len(visible) != 1 || visible[0].SSHHostKey != "" {
				t.Fatal(visible, err)
			}
			if err := s.Rename(t.Context(), "unknown", "name", ""); err == nil {
				t.Fatal("unknown edit accepted")
			}
			assertFile(s.Path, original)
			path := s.Path + ".v1.bak"
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("backup created by read or failed edit", err)
			}
			if backup == "directory" {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := s.PinSSHHostKey(t.Context(), id, pin); err == nil {
					t.Fatal("accepted backup directory")
				}
				assertFile(s.Path, original)
				return
			}
			if backup != "missing" {
				data := original
				if backup == "conflicting" {
					data = "previous backup"
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err = s.PinSSHHostKey(t.Context(), id, pin)
			if backup == "conflicting" {
				if err == nil {
					t.Fatal("conflicting backup accepted")
				}
				assertFile(s.Path, original)
				assertFile(path, "previous backup")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertFile(path, original)
			f, err := s.read()
			if err != nil || f.Version != catalogVersion {
				t.Fatal("catalog version after edit", f.Version, err)
			}
			visible, err = s.VisibleTo(agent, tag)
			if err != nil || len(visible) != 1 || visible[0].ID != id || visible[0].SSHHostKey != pin {
				t.Fatal(visible, err)
			}
			if other, err := s.VisibleTo(agent, strings.Repeat("2", 64)); err != nil || len(other) != 0 {
				t.Fatal("credential generation changed", other, err)
			}
		})
	}
}

func TestChannelCatalogPinIsImmutableAndCanonical(t *testing.T) {
	s := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	ctx := t.Context()
	serial, err := s.Create(ctx, "console", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	pin := "SHA256:" + strings.Repeat("A", 43)
	if err := s.PinSSHHostKey(ctx, serial.ID, pin); err == nil {
		t.Fatal("accepted SSH pin on serial")
	}
	saved, err := s.Create(ctx, "shell", "ssh", "dev@host", 22)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "MD5:00", pin + "=", pin[:len(pin)-1], pin + "\n", pin[:len(pin)-1] + "B"} {
		if err := s.PinSSHHostKey(ctx, saved.ID, invalid); err == nil {
			t.Fatalf("accepted invalid fingerprint %q", invalid)
		}
	}
	second := "SHA256:B" + strings.Repeat("A", 42)
	done := make(chan error, 2)
	for _, candidate := range []string{pin, second} {
		go func() { done <- s.PinSSHHostKey(ctx, saved.ID, candidate) }()
	}
	if a, b := <-done, <-done; (a == nil) == (b == nil) {
		t.Fatalf("competing pins: %v / %v", a, b)
	}
	if err := s.Rename(ctx, saved.ID, "renamed", ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.ByID(saved.ID)
	if err != nil || (got.SSHHostKey != pin && got.SSHHostKey != second) {
		t.Fatal(got, err)
	}
	if err := s.PinSSHHostKey(ctx, saved.ID, got.SSHHostKey); err != nil {
		t.Fatal("repeating confirmed pin", err)
	}
}

func TestChannelCatalogConcurrentCreateAndRestart(t *testing.T) {
	store := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	ctx := context.Background()
	if all, err := store.List(); err != nil || len(all) != 0 {
		t.Fatalf("empty catalog: %v %v", all, err)
	}
	if _, err := os.Stat(store.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read created a file: %v", err)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { _, err := store.Create(ctx, "board", "serial", "COM8", 0); done <- err }()
	}
	e1, e2 := <-done, <-done
	if (e1 == nil) == (e2 == nil) {
		t.Fatalf("duplicate admission: %v / %v", e1, e2)
	}
	reopened := ChannelCatalog{Path: store.Path}
	all, err := reopened.List()
	if err != nil || len(all) != 1 {
		t.Fatalf("reopen: %v %v", all, err)
	}
	id := all[0].ID
	if err := reopened.Rename(ctx, id, "lab", ""); err != nil {
		t.Fatal(err)
	}
	entry, err := store.ByID(id)
	if err != nil || entry.Name != "lab" || entry.Endpoint != "COM8" {
		t.Fatalf("rename: %+v %v", entry, err)
	}
	if err := store.Rename(ctx, id, "board", ""); err != nil {
		t.Fatal("same resource could not reclaim its name", err)
	}
	if err := store.Rename(ctx, id, "lab", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"board", "lab"} {
		if _, err := reopened.Create(ctx, name, "ssh", "operator@192.0.2.1", 0); err == nil {
			t.Errorf("a different resource silently acquired retired nickname %q", name)
		}
	}
	replacement, err := store.Create(ctx, "replacement", "ssh", "operator@192.0.2.1", 0)
	if err != nil || replacement.SSHPort != 22 || replacement.ID == id {
		t.Fatalf("replacement: %+v %v", replacement, err)
	}
	if err := reopened.Rename(ctx, replacement.ID, "lab", replacement.ID); err == nil {
		t.Fatal("wrong previous owner confirmed a reassignment")
	}
	if err := reopened.Rename(ctx, replacement.ID, "lab", id); err != nil {
		t.Fatal("confirmed reassignment failed", err)
	}
	if err := reopened.Rename(ctx, replacement.ID, "lab", id); err == nil {
		t.Fatal("previous confirmation replayed after reassignment")
	}
	if err := store.Remove(ctx, id); err == nil {
		t.Fatal("stale removal accepted")
	}
}

func TestChannelCatalogPreservesV2BeforeRecordingRetiredNames(t *testing.T) {
	const id = "CH-0123456789abcdef0123456789abcdef"
	const pin = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	original := []byte(" { \"version\":2,\"channels\":[{\"id\":\"" + id + "\",\"name\":\"one\",\"backend\":\"ssh\",\"endpoint\":\"u@host\",\"ssh_port\":22,\"ssh_host_key\":\"" + pin + "\"}]}\r\n")
	s := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	if err := os.WriteFile(s.Path, original, 0600); err != nil {
		t.Fatal(err)
	}
	row, err := s.ByID(id)
	if err != nil || row.SSHHostKey != pin {
		t.Fatal("old pin unavailable", row, err)
	}
	if _, err := os.Stat(s.Path + ".v2.bak"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read generated backup", err)
	}
	if err := s.Rename(t.Context(), id, "two", ""); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(s.Path + ".v2.bak")
	if err != nil || !bytes.Equal(backup, original) {
		t.Fatal("version 2 source bytes changed", err)
	}
	f, err := s.read()
	if err != nil || f.Retired["one"] != id || len(f.Channels) != 1 || f.Channels[0].SSHHostKey != pin {
		t.Fatal("resource identity changed across the first edit", f, err)
	}
}

func TestChannelCatalogRejectsInvalidTransaction(t *testing.T) {
	store := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	ctx := context.Background()
	for _, q := range []SavedChannel{
		{Name: "x", Backend: "ssh", Endpoint: "u:password@board"},
		{Name: "x", Backend: "ssh", Endpoint: "u@host/dir"},
		{Name: "x", Backend: "ssh", Endpoint: "u@fe80::1%eth0"},
		{Name: "x", Backend: "serial", Endpoint: "COM8", SSHPort: 22},
		{Name: "x", Backend: "telnet", Endpoint: "host"},
		{Name: "x\n", Backend: "serial", Endpoint: "COM8"},
	} {
		if _, err := store.Create(ctx, q.Name, q.Backend, q.Endpoint, q.SSHPort); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
	broken := []byte(`{"version":99,"channels":[]}`)
	if err := os.WriteFile(store.Path, broken, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(ctx, "valid", "ssh", "u@host", 0); err == nil {
		t.Fatal("overwrote unknown version")
	}
	got, err := os.ReadFile(store.Path)
	if err != nil || !bytes.Equal(got, broken) {
		t.Fatal("lost original file", err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := store.Remove(canceled, "x"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestChannelCatalogPreservesInvalidUTF8(t *testing.T) {
	store := ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	data := []byte(`{"version":1,"channels":[{"id":"CH-0123456789abcdef0123456789abcdef","name":"x","backend":"serial","endpoint":"port"}]}`)
	data[bytes.Index(data, []byte(`"x"`))+1] = 0xff
	if err := os.WriteFile(store.Path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(t.Context(), "another", "serial", "COM9", 0); err == nil {
		t.Fatal("rewrote a catalog containing invalid UTF-8")
	}
	got, err := os.ReadFile(store.Path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("original catalog changed", err)
	}
}

func TestReviewedVisibilityNoOpPreservesOtherIssuance(t *testing.T) {
	dir := t.TempDir()
	store := ClientStore{Path: filepath.Join(dir, "clients.json")}
	catalog := ChannelCatalog{Path: filepath.Join(dir, "channels.json")}
	agent, old, err := store.AddAgent("fixture", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	target, err := catalog.Create(t.Context(), "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetVisibility(t.Context(), store, target.ID, agent.ID, true); err != nil {
		t.Fatal(err)
	}
	token, _, err := store.RotateAgent(agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.SetReviewedVisibility(t.Context(), store, target, agent.ID, CredentialGenerationTag(token), false, false); err != nil {
		t.Fatal(err)
	}
	oldRows, err := catalog.VisibleTo(agent.ID, CredentialGenerationTag(old))
	if err != nil || len(oldRows) != 1 {
		t.Fatal("unreviewed catalog entry changed", err)
	}
	rows, err := catalog.VisibleTo(agent.ID, CredentialGenerationTag(token))
	if err != nil || len(rows) != 0 {
		t.Fatal("new issuance inherited visibility", err)
	}
	if _, ok, err := store.Authenticate(old); err != nil || ok {
		t.Fatal("retired issuance was admitted", err)
	}
}
