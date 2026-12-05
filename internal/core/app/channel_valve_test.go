package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestChannelValveSurvivesRestartOnlyInOriginalHostDomain(t *testing.T) {
	ctx := transferOperator(t.Context())
	root := t.TempDir()
	catalog := config.ChannelCatalog{Path: filepath.Join(root, "shared", "channels.json")}
	channel, err := catalog.Create(ctx, "Bench", "serial", "fixture", 0)
	if err != nil {
		t.Fatal(err)
	}
	host := func(domain string) *Application {
		t.Helper()
		dir := filepath.Join(root, domain)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		m := session.NewManager()
		t.Cleanup(func() { _ = m.Close() })
		a, err := New(Dependencies{Manager: m, Catalog: catalog, LoginClients: config.ClientStore{Path: filepath.Join(dir, "clients.json")}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	first := host("first")
	check := func(a *Application, action string, open bool) {
		t.Helper()
		state, err := a.ManageChannelValve(ctx, channel.ID, action)
		if err != nil || state.Open != open || state.ChannelID != channel.ID || state.MasterOpen {
			t.Fatal(action, state, err)
		}
	}
	check(first, "close", false)
	check(host("second"), "status", true)
	if err := catalog.Rename(ctx, channel.ID, "renamed", ""); err != nil {
		t.Fatal(err)
	}
	restarted := host("first")
	check(restarted, "status", false)
	check(restarted, "open", true)
	check(host("first"), "status", true)
}

func TestChannelValveFencesOriginalBindingAndOverlappingUnboundWork(t *testing.T) {
	operator := transferOperator(t.Context())
	catalog := config.ChannelCatalog{Path: filepath.Join(t.TempDir(), "channels.json")}
	saved, err := catalog.Create(operator, "Bench", "serial", "fixture-port", 0)
	if err != nil {
		t.Fatal(err)
	}
	manager := session.NewManager()
	defer manager.Close()
	a, err := New(Dependencies{Manager: manager, Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	board := newFakeConnectedSession("fixture")
	if err := board.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: saved.Backend, Endpoint: saved.Endpoint}); err != nil {
		t.Fatal(err)
	}
	info := manager.ListInfo()[0]
	if err := a.BindSavedChannel(operator, saved.ID, info.ID, info.Generation); err != nil {
		t.Fatal(err)
	}
	agent := WithClientAccess(WithClientIdentity(t.Context(), session.ClientIdentity{ID: "CL-fixture", Kind: "agent"}), ClientAccess{})
	if _, err := a.ManageMasterValve(operator, "open"); err != nil {
		t.Fatal(err)
	}
	submitted := a.CaptureMasterValve(agent)
	call, finish, err := a.GuardSessionCall(submitted, info.Metadata.Reference)
	if err != nil {
		t.Fatal(err)
	}
	_, finishInventory, err := a.GuardValveInventory(submitted, true)
	if err != nil {
		t.Fatal(err)
	}
	key := connectionKey(saved.Backend, savedEndpoint(saved))
	_, finishUnbound, err := a.guardConnection(submitted, key)
	if err != nil {
		t.Fatal(err)
	}
	_, finishOther, err := a.guardConnection(submitted, connectionKey("serial", "other-port"))
	if err != nil {
		t.Fatal(err)
	}
	// An independently authorized saved login can target the same address.
	// Only the login admission path supplies the verified ID before it dials.
	sibling, err := catalog.Create(operator, "Second", saved.Backend, saved.Endpoint, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherLogin := context.WithValue(submitted, verifiedChannelKey{}, sibling.ID)
	_, finishSibling, err := a.guardConnection(otherLogin, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.publishChannelValve(agent, saved, true); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatalf("Agent changed the valve: %v", err)
	}
	if err := a.publishChannelValve(operator, saved, true); err != nil {
		t.Fatal(err)
	}
	closed, err := a.InspectChannelValve(operator, saved.ID)
	if err != nil || closed.Open || !closed.MasterOpen || closed.ManualOnly {
		t.Fatal("incorrect scoped receipt after closing Channel", closed, err)
	}
	if !errors.Is(context.Cause(call), ErrChannelValveClosed) {
		t.Fatal("original call was not fenced", context.Cause(call))
	}
	fresh := a.CaptureMasterValve(agent)
	if _, _, err := a.GuardValveInventory(fresh, false); !errors.Is(err, ErrChannelValveClosed) {
		t.Fatalf("ambiguous device inventory: %v", err)
	}
	_, finishFiltered, err := a.GuardValveInventory(fresh, true)
	if err != nil || finishFiltered() != nil {
		t.Fatalf("row-filtered inventory unavailable: %v", err)
	}
	view := ClientInstance{Uses: []InstanceUse{{reference: info.Metadata.Reference, SessionID: info.ID}}}
	if len(a.VisibleInstanceUses(fresh, view).Uses) != 0 || len(a.VisibleInstanceUses(operator, view).Uses) != 1 {
		t.Fatal("presence snapshot disclosed a closed registration or hid it from the operator")
	}
	if _, release, err := a.GuardSessionCall(operator, info.ID); err != nil {
		t.Fatal(err)
	} else if err := release(); err != nil {
		t.Fatal(err)
	}
	if err := a.publishChannelValve(operator, saved, false); err != nil {
		t.Fatal(err)
	}
	for _, end := range []func() error{finish, finishUnbound, finishInventory} {
		if !errors.Is(end(), ErrChannelValveClosed) {
			t.Fatal("old call delivered after reopen")
		}
	}
	if err := finishOther(); err != nil {
		t.Fatalf("unrelated work was stopped: %v", err)
	}
	if err := finishSibling(); err != nil {
		t.Fatalf("verified independent Channel was stopped: %v", err)
	}
	if _, _, err := a.GuardSessionCall(submitted, info.ID); !errors.Is(err, ErrChannelValveClosed) {
		t.Fatalf("request queued before close/open was admitted: %v", err)
	}
	_, finishNew, err := a.GuardSessionCall(a.CaptureMasterValve(agent), info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := finishNew(); err != nil {
		t.Fatal(err)
	}
	if gen, id := manager.RegistrationIdentity(info.ID, info.Metadata.Reference); gen != info.Generation || id != saved.ID {
		t.Fatal("closing a Channel Valve changed its physical registration")
	}
	if err := a.setConnectionPolicy(operator, key, true); err != nil {
		t.Fatal(err)
	}
	peer, err := a.InspectChannelValve(operator, sibling.ID)
	if err != nil || !peer.Open || !peer.MasterOpen || !peer.ManualOnly {
		t.Fatal("sibling should have its own open Valve and shared endpoint veto", peer, err)
	}
}
