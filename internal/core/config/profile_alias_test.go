package config

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAliasPartialSaveCanLinkExistingChannelAndRenameByID(t *testing.T) {
	dir := t.TempDir()
	s := SerialStore(filepath.Join(dir, "config.toml"))
	catalog := ChannelCatalog{Path: filepath.Join(dir, "catalog", "channels.json")}
	draft := SerialConnection{Port: "fixture"}
	q := ProfileAliasRequest{Name: "Board"}
	if v, err := s.SaveAlias(t.Context(), catalog, "missing", draft, q); err == nil || v.ID != "" {
		t.Fatal("invalid profile created a Channel", v, err)
	}
	draft.Name = "Profile A"
	// Hold the profile lock across publication of the independent catalog entry.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var durable SavedChannel
	err := withConfigLock(t.Context(), s.path, 0700, func() error {
		done := make(chan error, 1)
		go func() { var err error; durable, err = s.SaveAlias(ctx, catalog, "missing", draft, q); done <- err }()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			rows, err := catalog.List()
			if err == nil && len(rows) == 1 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		return <-done
	})
	if err == nil || durable.ID == "" {
		t.Fatal(durable, err)
	}
	empty, err := s.List()
	if err != nil || len(empty.Connections) != 0 {
		t.Fatal(empty, err)
	}
	draft.Name = "Profile A"
	q.Existing = &durable
	linked, err := s.SaveAlias(t.Context(), catalog, empty.Revision, draft, q)
	if err != nil || linked != durable {
		t.Fatal(linked, err)
	}
	list, err := s.List()
	if err != nil || len(list.Connections) != 1 || list.Connections[0].ChannelID != durable.ID {
		t.Fatal(list, err)
	}
	q.Name = "Renamed"
	if _, err := s.SaveAlias(t.Context(), catalog, empty.Revision, list.Connections[0], q); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal(err)
	}
	renamed, err := s.SaveAlias(t.Context(), catalog, list.Revision, list.Connections[0], q)
	if err != nil || renamed.ID != durable.ID || renamed.Name != q.Name {
		t.Fatal(renamed, err)
	}
	if _, err = s.SaveAlias(t.Context(), catalog, list.Revision, list.Connections[0], q); !errors.Is(err, ErrRevisionConflict) {
		t.Fatal(err)
	}
	if _, err = s.DeleteAll(t.Context(), list.Revision); err != nil {
		t.Fatal(err)
	}
	if got, err := catalog.ByID(durable.ID); err != nil || got != renamed {
		t.Fatal(got, err)
	}
}
