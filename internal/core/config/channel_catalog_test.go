package config

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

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
	if err := reopened.Rename(ctx, id, "lab"); err != nil {
		t.Fatal(err)
	}
	entry, err := store.ByID(id)
	if err != nil || entry.Name != "lab" || entry.Endpoint != "COM8" {
		t.Fatalf("rename: %+v %v", entry, err)
	}
	if err := store.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	replacement, err := store.Create(ctx, "lab", "ssh", "operator@192.0.2.1", 0)
	if err != nil || replacement.SSHPort != 22 || replacement.ID == id {
		t.Fatalf("replacement: %+v %v", replacement, err)
	}
	if err := store.Remove(ctx, id); err == nil {
		t.Fatal("stale removal accepted")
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
	broken := []byte(`{"version":2,"channels":[]}`)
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
