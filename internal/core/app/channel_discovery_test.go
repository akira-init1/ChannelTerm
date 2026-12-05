package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

func TestPersistentChannelFileGrantRequiresPublicationOnCurrentOwner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	catalog := config.ChannelCatalog{Path: filepath.Join(dir, "channels.json")}
	operator := transferOperator(t.Context())
	saved, err := catalog.Create(operator, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	permission := config.FilePermission{ClientID: "CL-fixture", CredentialGeneration: config.CredentialGenerationTag("fixture"), Protocol: "serial", Direction: "send"}
	policy := config.ChannelFilePolicy{ChannelTarget: config.ChannelTarget{Endpoint: saved.Endpoint}, Allow: []config.FilePermission{permission}}
	file := config.File{FileTransfer: config.FileTransfer{Root: dir, ChannelGrants: map[string]config.ChannelFilePolicy{saved.ID: policy}}}
	write := func() {
		t.Helper()
		if err := config.Save(path, file); err != nil {
			t.Fatal(err)
		}
	}
	write()
	open := func() (*Application, session.SessionInfo) {
		t.Helper()
		a := managedTestApplication(t, dir, sshtransport.Config{})
		a.catalog, a.configPath = catalog, path
		board := newFakeConnectedSession("board")
		if err := board.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := a.manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: saved.Endpoint}); err != nil {
			t.Fatal(err)
		}
		return a, a.manager.ListInfo()[0]
	}
	first, old := open()
	second, fresh := open()
	check := func(a *Application, info session.SessionInfo, want bool) {
		t.Helper()
		a.transfers.mu.Lock()
		defer a.transfers.mu.Unlock()
		g := a.transfers.live[info.Metadata.Reference]
		if g[permission] != want || len(g) > 1 {
			t.Fatalf("published file permissions = %v, want send = %v", g, want)
		}
	}
	reload := func(a *Application) {
		t.Helper()
		if err := a.ImportFileGrants(operator); err != nil {
			t.Fatal(err)
		}
	}
	bind := func(a *Application, info session.SessionInfo) {
		t.Helper()
		if err := a.BindSavedChannel(operator, saved.ID, info.ID, info.Generation); err != nil {
			t.Fatal(err)
		}
	}
	reload(first)
	if binding := first.OperatorSessionBinding(operator, old); binding == nil || binding.ID != "" {
		t.Fatal("expected an unbound registration", binding)
	}
	bind(first, old)
	if binding := first.OperatorSessionBinding(operator, old); binding == nil || binding.ID != saved.ID || binding.Name != saved.Name {
		t.Fatal("expected verified binding", binding)
	}
	for _, identity := range []session.ClientIdentity{{ID: "fixture", Kind: "agent"}, {ID: "fixture", Kind: "user", ParentInstanceID: "delegated"}, {ID: "fixture", Kind: "user", OperationID: "scoped"}} {
		ctx := WithClientAccess(WithClientIdentity(t.Context(), identity), ClientAccess{Manage: true})
		if got := first.OperatorSessionBinding(ctx, old); got != nil {
			t.Fatal("disclosed catalog binding", identity, got)
		}
	}
	if got := first.OperatorSessionBinding(operator, fresh); got != nil {
		t.Fatal("accepted another Host's generation", got)
	}
	check(first, old, false)
	if err := first.ReloadChannelFileGrant(operator, saved.ID); err != nil {
		t.Fatal(err)
	}
	check(first, old, true)
	reload(second)
	check(second, fresh, false)
	if err := second.BindSavedChannel(operator, saved.ID, fresh.ID, fresh.Generation); !errors.Is(err, config.ErrChannelOwned) {
		t.Fatal("two executing Hosts", err)
	}
	// A second Host can save or reload shared settings without publishing in the first.
	delete(file.FileTransfer.ChannelGrants, saved.ID)
	write()
	if err := second.ReloadChannelFileGrant(operator, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("non-owner acknowledged publication", err)
	}
	reload(second)
	check(first, old, true)
	// An outstanding Host root edit must not prevent a resource revocation or
	// silently redirect a newly granted upload into a different directory.
	file.FileTransfer.Root = t.TempDir()
	write()
	if err := first.ReloadChannelFileGrant(operator, saved.ID); err != nil {
		t.Fatal(err)
	}
	check(first, old, false)
	file.FileTransfer.ChannelGrants[saved.ID] = policy
	write()
	if err := first.ReloadChannelFileGrant(operator, saved.ID); err == nil {
		t.Fatal("granted against a different Host transfer root")
	}
	check(first, old, false)
	file.FileTransfer.Root = dir
	write()
	reload(second)
	check(first, old, false)
	if err := first.manager.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.ReloadChannelFileGrant(operator, saved.ID); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("former owner acknowledged publication", err)
	}
	if err := second.BindSavedChannel(operator, saved.ID, fresh.ID, old.Generation); !errors.Is(err, session.ErrResourceBindingConflict) {
		t.Fatal("stale ownership proof", err)
	}
	bind(second, fresh)
	check(second, fresh, false)
	reload(second)
	check(second, fresh, true)
	// Invalid competing sources or a retargeted policy must leave publication intact.
	file.FileTransfer.LiveSessions = map[string]config.LiveFilePolicy{fresh.ID: {RegistrationGeneration: fresh.Generation, Allow: policy.Allow}}
	write()
	if err := second.ImportFileGrants(operator); err == nil {
		t.Fatal("accepted two permission sources")
	}
	file.FileTransfer.LiveSessions = nil
	policy.Endpoint = "other-board"
	file.FileTransfer.ChannelGrants[saved.ID] = policy
	write()
	if err := second.ImportFileGrants(operator); err == nil {
		t.Fatal("accepted a different pinned endpoint")
	}
	// A matching edit in both shared files still cannot retarget an existing binding.
	data, err := os.ReadFile(catalog.Path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(data, []byte(`"fixture"`), []byte(`"other-board"`), 1)
	if bytes.Equal(data, changed) {
		t.Fatal("missing fixture endpoint")
	}
	if err := os.WriteFile(catalog.Path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	retargeted, err := catalog.ByID(saved.ID)
	if err != nil || !policy.MatchesTarget(retargeted) {
		t.Fatalf("retargeted catalog fixture: %v, %v", retargeted, err)
	}
	if err := second.ImportFileGrants(operator); err == nil {
		t.Fatal("published a rule for a different target on the original registration")
	}
	check(second, fresh, true)
}

func TestQueuedChannelFilePublicationCannotRevokeSuccessorOrOtherChannel(t *testing.T) {
	root := t.TempDir()
	original := channelBinding{channel: config.SavedChannel{ID: "bench"}, reference: "SER-1", sessionID: "same", generation: "old"}
	successor := original
	successor.reference, successor.generation = "SER-2", "new"
	other := channelBinding{channel: config.SavedChannel{ID: "meter"}, reference: "SER-3", sessionID: "other", generation: "other"}
	allow := config.FilePermission{ClientID: "CL-fixture", CredentialGeneration: config.CredentialGenerationTag("fixture"), Protocol: "serial", Direction: "send"}
	a := &Application{}
	a.access.bindings = map[string]channelBinding{"bench": successor, "meter": other}
	c := &a.transfers
	c.settings.Root = root
	c.live = map[string]fileGrant{"SER-2": {allow: true}, "SER-3": {allow: true}}
	observed := c.live
	if err := a.publishChannelFileGrant(t.Context(), original, root, nil); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal("accepted a publication prepared before handover", err)
	}
	if !c.live["SER-2"][allow] || !c.live["SER-3"][allow] {
		t.Fatal("stale revocation changed published permissions")
	}
	if err := a.publishChannelFileGrant(t.Context(), successor, root, nil); err != nil {
		t.Fatal(err)
	}
	if c.live["SER-2"][allow] || !c.live["SER-3"][allow] || !observed["SER-2"][allow] {
		t.Fatal("scoped revocation changed an unrelated grant or an observer's immutable snapshot")
	}
}

func TestReloadLiveFileGrantRequiresObservedRegistrationAfterRestart(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	operator := transferOperator(t.Context())
	open := func() (*Application, session.SessionInfo) {
		t.Helper()
		a := managedTestApplication(t, root, sshtransport.Config{})
		a.configPath = path
		device := newFakeConnectedSession("reused-id")
		if err := device.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := a.manager.RegisterWithMetadata(device, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
			t.Fatal(err)
		}
		return a, a.manager.ListInfo()[0]
	}
	save := func(observed string) {
		t.Helper()
		permission := config.FilePermission{ClientID: "CL-fixture", CredentialGeneration: config.CredentialGenerationTag("test-grant"), Protocol: "serial", Direction: "send"}
		settings := config.FileTransfer{Root: root, LiveSessions: map[string]config.LiveFilePolicy{
			"reused-id": {RegistrationGeneration: observed, Allow: []config.FilePermission{permission}},
		}}
		if err := config.Save(path, config.File{FileTransfer: settings}); err != nil {
			t.Fatal(err)
		}
	}
	first, prior := open()
	save(prior.Generation)
	if err := first.ImportFileGrants(operator); err != nil {
		t.Fatal(err)
	}
	if err := first.manager.Close(); err != nil {
		t.Fatal(err)
	}
	second, next := open()
	if next.Metadata.Reference != prior.Metadata.Reference || next.ID != prior.ID || next.Generation == prior.Generation {
		t.Fatal("expected the same ID and alias in a fresh Host")
	}
	for _, stale := range []string{prior.Generation, prior.Metadata.Reference} {
		save(stale)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := second.ImportFileGrants(operator); err == nil {
			t.Fatal("published a stale grant")
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(original, after) {
			t.Fatal("reload changed the original configuration", err)
		}
	}
	save(next.Generation)
	if err := second.ImportFileGrants(operator); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointTargetRequiresFreshBindingOnRestart(t *testing.T) {
	dir := t.TempDir()
	catalog := config.ChannelCatalog{Path: filepath.Join(dir, "channels.json")}
	operator := WithCredentialGeneration(transferOperator(t.Context()), "operator-generation")
	saved, err := catalog.Create(operator, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	open := func() (*Application, string) {
		a := managedTestApplication(t, dir, sshtransport.Config{})
		a.catalog = catalog
		terminal := newFakeConnectedSession("reused-id")
		if err := terminal.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := a.manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
			t.Fatal(err)
		}
		ref, _ := a.manager.Reference(terminal.ID())
		return a, ref
	}
	first, ref := open()
	firstGeneration, _ := first.manager.RegistrationIdentity("reused-id", ref)
	if err := first.BindSavedChannel(operator, saved.ID, "reused-id", firstGeneration); err != nil {
		t.Fatal(err)
	}
	original := first.fileCheckpointTarget(operator, "reused-id", ref)
	second, next := open()
	secondGeneration, _ := second.manager.RegistrationIdentity("reused-id", next)
	if err := second.BindSavedChannel(operator, saved.ID, "reused-id", secondGeneration); !errors.Is(err, config.ErrChannelOwned) {
		t.Fatalf("second Host bound an owned Channel: %v", err)
	}
	alias, err := catalog.Create(operator, "second-name", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.BindSavedChannel(operator, alias.ID, "reused-id", secondGeneration); !errors.Is(err, config.ErrChannelOwned) {
		t.Fatalf("second Host bound the same physical endpoint under another Channel: %v", err)
	}
	if err := first.manager.Close(); err != nil {
		t.Fatal(err)
	}
	if next != ref {
		t.Fatal("fixture must reuse the short reference across restart")
	}
	replacement := second.fileCheckpointTarget(operator, "reused-id", next)
	if err := original.Check(replacement); !errors.Is(err, ErrCheckpointTarget) || !replacement.valid() {
		t.Fatalf("unbound replacement: %+v %v", replacement, err)
	}
	for _, stale := range []string{firstGeneration, ref, ""} {
		if err := second.BindSavedChannel(operator, saved.ID, "reused-id", stale); !errors.Is(err, session.ErrResourceBindingConflict) {
			t.Fatalf("stale binding: %v", err)
		}
	}
	if bound := second.manager.ResourceReference(saved.ID); bound != "" {
		t.Fatalf("stale confirmation bound replacement %q", bound)
	}
	if err := second.BindSavedChannel(operator, saved.ID, "reused-id", secondGeneration); err != nil {
		t.Fatal(err)
	}
	rebound := second.fileCheckpointTarget(operator, "reused-id", next)
	if err := original.Check(rebound); err != nil || rebound.Registration == original.Registration || rebound.ChannelID != saved.ID {
		t.Fatalf("verified rebound target: %+v %v", rebound, err)
	}
}

func TestReusedChannelNicknameCannotCarryFileControlToAnotherRegistration(t *testing.T) {
	root := t.TempDir()
	a := managedTestApplication(t, root, sshtransport.Config{})
	a.configPath = filepath.Join(t.TempDir(), "config.toml")
	a.catalog = config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	operator := transferOperator(t.Context())
	issuer := config.CredentialGenerationTag("nickname-fixture")
	ctx := WithCredentialGeneration(WithClientAccess(operator, ClientAccess{Write: true, Manage: true}), issuer)
	_, instance, err := a.RegisterClientInstance(ctx, InstanceRegistration{Name: "fixture", Entry: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = a.BindClientInstance(WithInstanceProof(ctx, instance), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	ctx = ExternalControl(ctx)
	policies := map[string]config.LiveFilePolicy{}
	bind := func(name string) config.SavedChannel {
		t.Helper()
		terminal := newFakeConnectedSession(name)
		if err := terminal.Connect(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := a.manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: name}); err != nil {
			t.Fatal(err)
		}
		saved, err := a.catalog.Create(operator, name, "serial", name, 0)
		if err != nil {
			t.Fatal(err)
		}
		ref, _ := a.manager.Reference(name)
		generation, _ := a.manager.RegistrationIdentity(name, ref)
		if err := a.BindSavedChannel(operator, saved.ID, name, generation); err != nil {
			t.Fatal(err)
		}
		policies[name] = config.LiveFilePolicy{RegistrationGeneration: generation, Allow: []config.FilePermission{{ClientID: "operator", CredentialGeneration: issuer, Protocol: "serial", Direction: "send"}}}
		return saved
	}
	first, next := bind("bench"), bind("other")
	if err := config.Save(a.configPath, config.File{FileTransfer: config.FileTransfer{Root: root, LiveSessions: policies}}); err != nil {
		t.Fatal(err)
	}
	if err := a.ImportFileGrants(operator); err != nil {
		t.Fatal(err)
	}
	proof, err := a.ChannelControlProof(ctx, "", first.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.catalog.Rename(operator, first.ID, "original", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.catalog.Rename(operator, next.ID, first.Name, first.ID); err != nil {
		t.Fatal(err)
	}
	replacement, err := a.ChannelControlProof(ctx, "", first.Name)
	if err != nil || replacement.Version == proof.Version {
		t.Fatalf("new owner of nickname has no distinct control generation: %v", err)
	}
	q := TransferRequest{Channel: first.Name, RequestID: "old-proof", Direction: "send", Sources: []string{"source"}, Destination: "/out"}
	if _, err := a.StartFileTransfer(WithControlProof(ctx, proof), q); !errors.Is(err, ErrControlStale) {
		t.Fatalf("retired nickname proof admitted against replacement: %v", err)
	}
	if len(a.transfers.runs) != 0 {
		t.Fatal("stale proof published a transfer")
	}
}

func TestChannelDiscoveryAndControlUsePublishedFilePermissions(t *testing.T) {
	root := t.TempDir()
	a := managedTestApplication(t, root, sshtransport.Config{})
	dir := t.TempDir()
	a.configPath = filepath.Join(dir, "config.toml")
	a.catalog = config.ChannelCatalog{Path: filepath.Join(dir, "channels.json")}
	store := config.ClientStore{Path: filepath.Join(dir, "clients.json")}
	operator := transferOperator(t.Context())
	saved, err := a.catalog.Create(operator, "bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	agent, token, err := store.AddAgent("fixture", "bench operator")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.catalog.SetVisibility(operator, store, saved.ID, agent.ID, true); err != nil {
		t.Fatal(err)
	}
	generation := config.CredentialGenerationTag(token)
	ctx := WithClientIdentity(t.Context(), session.ClientIdentity{ID: agent.ID, Kind: "agent"})
	ctx = WithCredentialGeneration(WithClientAccess(ctx, ClientAccess{Write: true}), generation)
	_, credential, err := a.RegisterClientInstance(ctx, InstanceRegistration{Name: "reader", Entry: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = a.BindClientInstance(WithInstanceProof(ctx, credential), "mcp")
	if err != nil {
		t.Fatal(err)
	}
	ctx = ExternalControl(ctx)
	terminal := newFakeConnectedSession("board")
	if err := terminal.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(terminal, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	ref, _ := a.manager.Reference(terminal.ID())
	registration, _ := a.manager.RegistrationIdentity(terminal.ID(), ref)
	if err := a.BindSavedChannel(operator, saved.ID, terminal.ID(), registration); err != nil {
		t.Fatal(err)
	}

	original := a.fileCheckpointTarget(WithCredentialGeneration(operator, "operator-generation"), terminal.ID(), ref)
	if !original.valid() || original.ChannelID != saved.ID {
		t.Fatalf("bound operator target = %+v", original)
	}
	for _, limited := range []context.Context{ctx, operator, WithClientIdentity(WithCredentialGeneration(operator, "operator-generation"), session.ClientIdentity{ID: "operator", Kind: "user", ParentInstanceID: "parent"})} {
		target := a.fileCheckpointTarget(limited, terminal.ID(), ref)
		if target.Registration != original.Registration || target.ChannelID != "" {
			t.Fatalf("catalog scope leaked: %+v", target)
		}
	}

	grant := config.FilePermission{ClientID: agent.ID, CredentialGeneration: generation, Protocol: "serial", Direction: "send"}
	settings := config.FileTransfer{Root: root, LiveSessions: map[string]config.LiveFilePolicy{terminal.ID(): {RegistrationGeneration: registration, Allow: []config.FilePermission{grant}}}}
	publish := func() {
		t.Helper()
		if err := config.Save(a.configPath, config.File{FileTransfer: settings}); err != nil {
			t.Fatal(err)
		}
		if err := a.ImportFileGrants(operator); err != nil {
			t.Fatal(err)
		}
	}
	check := func(ctx context.Context, wantErr error) {
		t.Helper()
		rows, err := a.DiscoverChannels(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("catalog: %+v %v", rows, err)
		}
		permissions := []string{"channel.discover"}
		availability := "discovery_only"
		if wantErr == nil {
			availability = "file_granted"
			permissions = append(permissions, "file.serial.send")
		}
		if !slices.Equal(rows[0].Permissions, permissions) || rows[0].Availability != availability ||
			!slices.Equal(rows[0].Capabilities, []string{"terminal.read", "terminal.write", "terminal.exec", "terminal.uboot", "terminal.rsp", "file.serial.receive", "file.serial.send"}) {
			t.Errorf("catalog = %+v, want permissions %v and availability %s", rows[0], permissions, availability)
		}
		proof, err := a.ChannelControlProof(ctx, saved.ID, "")
		bySession, sessionErr := a.SessionControlProof(ctx, terminal.ID())
		if bySession != proof || !errors.Is(sessionErr, wantErr) {
			t.Errorf("Session proof = %+v, %v; Channel proof = %+v, %v", bySession, sessionErr, proof, err)
		}
		// Discovery and independent file operations never imply observation
		// of the controller, even if the caller already knows both selectors.
		for _, target := range []string{terminal.ID(), ref, "absent"} {
			if view, err := a.SessionControl(ctx, target); view != (ControlStatus{}) || !errors.Is(err, ErrSessionNotFound) {
				t.Errorf("full snapshot for %q = %+v, %v", target, view, err)
			}
		}
		if visible, err := a.VisibleSessions(ctx); err != nil || len(visible) != 0 {
			t.Errorf("file-only inventory = %+v, %v", visible, err)
		}
		if wantErr == nil {
			if err != nil || proof.Version == "" {
				t.Errorf("granted control proof: %+v %v", proof, err)
			}
		} else if !errors.Is(err, wantErr) || proof != (ControlProof{}) {
			t.Errorf("withheld control proof: %+v %v", proof, err)
		}
	}
	check(ctx, ErrClientPermissionDenied)
	publish()
	check(ctx, nil)
	check(WithClientAccess(ctx, ClientAccess{}), ErrDevicePermissionDenied)
	key := a.connectionFor(ref)
	a.applyConnectionPolicy(key, true)
	check(ctx, ErrManualOnly)
	a.applyConnectionPolicy(key, false)
	otherIssuance := grant
	otherIssuance.CredentialGeneration = config.CredentialGenerationTag("fixture-rotation")
	settings.LiveSessions[terminal.ID()] = config.LiveFilePolicy{RegistrationGeneration: registration, Allow: []config.FilePermission{otherIssuance}}
	publish()
	check(ctx, ErrClientPermissionDenied)
	settings.LiveSessions[terminal.ID()] = config.LiveFilePolicy{RegistrationGeneration: registration, Allow: []config.FilePermission{grant}}
	// Retaining the configured rule while disabling its root cannot leave a live proof.
	settings.Root = ""
	publish()
	check(ctx, ErrClientPermissionDenied)
	settings.Root = root
	publish()
	check(ctx, nil)
	human := controlTestClient(t, a, "operator", "user")
	status, err := a.SessionControl(human, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.TakeControl(human, ref, controlProof(status)); err != nil {
		t.Fatal(err)
	}
	check(ctx, ErrAgentPaused)
	if err := a.CloseFileTransfers(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(ctx, ErrClientPermissionDenied)
}
