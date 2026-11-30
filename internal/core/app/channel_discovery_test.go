package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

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
	if err := first.BindSavedChannel(operator, saved.ID, "reused-id", ref); err != nil {
		t.Fatal(err)
	}
	original := first.fileCheckpointTarget(operator, "reused-id", ref)
	if err := first.manager.Close(); err != nil {
		t.Fatal(err)
	}
	second, next := open()
	if next != ref {
		t.Fatal("fixture must reuse the short reference across restart")
	}
	replacement := second.fileCheckpointTarget(operator, "reused-id", next)
	if err := original.Check(replacement); !errors.Is(err, ErrCheckpointTarget) || !replacement.valid() {
		t.Fatalf("unbound replacement: %+v %v", replacement, err)
	}
	if err := second.BindSavedChannel(operator, saved.ID, "reused-id", next); err != nil {
		t.Fatal(err)
	}
	rebound := second.fileCheckpointTarget(operator, "reused-id", next)
	if err := original.Check(rebound); err != nil || rebound.Registration == original.Registration || rebound.ChannelID != saved.ID {
		t.Fatalf("verified rebound target: %+v %v", rebound, err)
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
	if err := a.BindSavedChannel(operator, saved.ID, terminal.ID(), ref); err != nil {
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
	settings := config.FileTransfer{Root: root, LiveSessions: map[string]config.LiveFilePolicy{terminal.ID(): {Reference: ref, Allow: []config.FilePermission{grant}}}}
	publish := func() {
		t.Helper()
		if err := config.Save(a.configPath, config.File{FileTransfer: settings}); err != nil {
			t.Fatal(err)
		}
		if err := a.ReloadFileTransferConfig(operator); err != nil {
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
			!slices.Equal(rows[0].Capabilities, []string{"terminal.read", "terminal.write", "file.serial.receive", "file.serial.send"}) {
			t.Errorf("catalog = %+v, want permissions %v and availability %s", rows[0], permissions, availability)
		}
		proof, err := a.FileChannelControl(ctx, saved.ID)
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
	settings.LiveSessions[terminal.ID()] = config.LiveFilePolicy{Reference: ref, Allow: []config.FilePermission{otherIssuance}}
	publish()
	check(ctx, ErrClientPermissionDenied)
	settings.LiveSessions[terminal.ID()] = config.LiveFilePolicy{Reference: ref, Allow: []config.FilePermission{grant}}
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
