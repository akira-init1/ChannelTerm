package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestChannelTerminalAccessFencesReadsAndRetainedArchives(t *testing.T) {
	root := t.TempDir()
	catalog := config.ChannelCatalog{Path: filepath.Join(root, "channels.json")}
	manager := session.NewManager()
	defer manager.Close()
	terminal := bufferedPolicyRead{newFakeConnectedSession("board"), make(chan struct{}), make(chan struct{})}
	if err := manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	a, err := New(Dependencies{Manager: manager, Catalog: catalog, ConfigPath: filepath.Join(root, "config.toml")})
	if err != nil {
		t.Fatal(err)
	}
	human := transferOperator(t.Context())
	saved, err := catalog.Create(human, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	info := manager.ListInfo()[0]
	const id = "CL-0123456789abcdef0123456789abcdef"
	tag := config.CredentialGenerationTag("fixture-issuer")
	reader := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: id, Kind: "agent"}), ClientAccess{}), tag)
	rule := config.TerminalAccessRule{ChannelTarget: config.ChannelTarget{Endpoint: saved.Endpoint}, Read: map[string]string{id: tag}}
	const otherID = "CL-abcdef0123456789abcdef0123456789"
	otherTag := config.CredentialGenerationTag("other-issuance")
	other := WithCredentialGeneration(WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: otherID, Kind: "agent"}), ClientAccess{}), otherTag)
	rule.Read[otherID] = otherTag
	save := func(rules map[string]config.TerminalAccessRule) {
		t.Helper()
		if err := config.Save(a.configPath, config.File{TerminalAccess: rules}); err != nil {
			t.Fatal(err)
		}
	}
	reload := func() {
		t.Helper()
		if err := a.ReloadChannelTerminalAccess(human, saved.ID); err != nil {
			t.Fatal(err)
		}
	}
	save(map[string]config.TerminalAccessRule{saved.ID: rule})
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("unbound Host published a grant", err)
	}
	owner, _ := resultOwnerFromContext(reader)
	signal := manager.BindingSignal(info.ID, info.Metadata.Reference)
	a.diagnostics.entries = []diagnosticEntry{{owner: owner, reference: info.Metadata.Reference, connection: a.connectionFor(info.ID), bindingSignal: signal,
		info: DiagnosticArchive{ID: "archive", ExpiresAt: time.Now().Add(time.Hour)}, data: []byte("contents")}}
	key := a.connectionFor(info.ID)
	prebind, finish, err := a.guardTerminalObservation(reader, info.ID, info.Metadata.Reference, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.BindSavedChannel(human, saved.ID, info.ID, info.Generation); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(context.Cause(prebind), ErrClientPermissionDenied) || !errors.Is(finish(), ErrClientPermissionDenied) {
		t.Fatal("binding retained a temporary observation")
	}
	otherManager := session.NewManager()
	defer otherManager.Close()
	otherHost, err := New(Dependencies{Manager: otherManager, Catalog: catalog, ConfigPath: a.configPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := otherHost.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("another Host acknowledged publication", err)
	}
	check := func(ctx context.Context, want error) {
		t.Helper()
		_, raw := a.ReadSession(ctx, info.ID, nil, 1)
		_, activity := a.ReadSessionActivity(ctx, info.Metadata.Reference, nil, 1)
		_, events := a.ReadSessionEvents(ctx, info.ID, nil, 1)
		for _, err := range []error{raw, activity, events, a.AttachSession(ctx, info.ID), a.DetachSession(ctx, info.Metadata.Reference)} {
			if !errors.Is(err, want) {
				t.Fatalf("observation returned %v, want %v", err, want)
			}
		}
	}
	check(reader, ErrClientPermissionDenied)
	check(WithStdioObserver(t.Context()), ErrClientPermissionDenied)
	check(human, nil)
	if err := a.ReloadChannelTerminalAccess(reader, saved.ID); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("reader published its own rule", err)
	}
	reload()
	check(reader, nil)
	projection := a.channelInfo(reader, saved, info.Metadata.Reference, nil, owner)
	if len(projection.Permissions) != 2 || projection.Permissions[1] != "terminal.read" || projection.Availability != "terminal_granted" {
		t.Fatal("incorrect terminal permission projection", projection)
	}
	check(WithCredentialGeneration(reader, "replacement-issuance"), ErrClientPermissionDenied)
	if item, err := a.ReadDiagnostic(reader, "archive", 0, 8); err != nil || string(item.Data) != "contents" {
		t.Fatal("authorized original archive", err)
	}
	changed := rule
	changed.Endpoint = "different"
	save(map[string]config.TerminalAccessRule{saved.ID: changed})
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); err == nil {
		t.Fatal("published retargeted policy")
	}
	check(reader, nil)
	// The fake reader returns already-copied data after cancellation and a
	// fresh publication. The old call must never release those bytes or cursor.
	done := make(chan error, 1)
	ctx, stop := context.WithTimeout(reader, 5*time.Second)
	defer stop()
	go func() {
		var cursor session.OutputCursor
		chunk, err := a.ReadSession(ctx, info.ID, &cursor, 8)
		if len(chunk.Data) != 0 || chunk.Next != 0 {
			err = errors.New("revoked observation returned bytes or cursor")
		}
		done <- err
	}()
	select {
	case <-terminal.started:
	case <-ctx.Done():
		t.Fatal("read did not start")
	}
	retained, finishRetained, err := a.guardTerminalObservation(other, info.ID, info.Metadata.Reference, key)
	if err != nil {
		t.Fatal(err)
	}
	otherOnly := rule
	otherOnly.Read = map[string]string{otherID: otherTag}
	save(map[string]config.TerminalAccessRule{saved.ID: otherOnly})
	reload()
	if retained.Err() != nil || finishRetained() != nil {
		t.Fatal("revocation interrupted an independently authorized reader")
	}
	check(reader, ErrClientPermissionDenied)
	if chunk, err := a.ReadDiagnostic(reader, "archive", 0, 8); !errors.Is(err, ErrClientPermissionDenied) || len(chunk.Data) != 0 {
		t.Fatal("revoked archive", err)
	}
	save(map[string]config.TerminalAccessRule{saved.ID: rule})
	reload()
	close(terminal.release)
	if err := <-done; !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("late buffered result", err)
	}
	check(reader, nil)
	removed, ref, ok := manager.RemoveWithReference(info.ID)
	if !ok {
		t.Fatal("missing original registration")
	}
	save(map[string]config.TerminalAccessRule{saved.ID: otherOnly})
	reload()
	if _, err := a.ReadDiagnostic(reader, "archive", 0, 8); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("removed reader retained archive access during cleanup", err)
	}
	save(map[string]config.TerminalAccessRule{saved.ID: rule})
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("retiring registration accepted a new reader", err)
	}
	if err := manager.CloseRemoved(removed, ref, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReadDiagnostic(reader, "archive", 0, 8); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatal("closed binding retained archive access", err)
	}
	if err := a.ReloadChannelTerminalAccess(human, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("former owner acknowledged", err)
	}
}
