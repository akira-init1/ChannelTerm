package app

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	sshtransport "github.com/akira-init1/ChannelTerm/internal/transport/ssh"
)

func TestCurrentChannelReviewsRegistrationAndPreservesPartialCreation(t *testing.T) {
	dir := t.TempDir()
	a := managedTestApplication(t, dir, sshtransport.Config{})
	a.catalog = config.ChannelCatalog{Path: filepath.Join(dir, "channels.json")}
	ctx := transferOperator(t.Context())
	board := newFakeConnectedSession("board")
	if err := board.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.manager.RegisterWithMetadata(board, session.SessionMetadata{Transport: "serial", Endpoint: "fixture"}); err != nil {
		t.Fatal(err)
	}
	row := a.manager.ListInfo()[0]
	q := CurrentChannelRequest{Action: "create", SessionID: row.ID, Generation: row.Generation, Reference: row.Metadata.Reference, Name: "new board"}
	if _, err := a.ManageCurrentChannel(t.Context(), q); !errors.Is(err, ErrClientPermissionDenied) {
		t.Fatalf("missing authority: %v", err)
	}
	stale := q
	stale.Generation = "different"
	if _, err := a.ManageCurrentChannel(ctx, stale); !errors.Is(err, ErrChannelNotOwned) {
		t.Fatal(err)
	}
	other, err := a.catalog.Create(ctx, "other", "serial", "different", 0)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := a.catalog.ClaimExecution(other.ID, "serial", a.connectionFor(q.Reference).Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	v, err := a.ManageCurrentChannel(ctx, q)
	if unlockErr := unlock(); unlockErr != nil {
		t.Fatal(unlockErr)
	}
	if err != nil || v.Created == nil || !v.BindingFailed || v.Current != nil {
		t.Fatal(v, err)
	}
	created := *v.Created
	q.Action = "candidates"
	v, err = a.ManageCurrentChannel(ctx, q)
	if err != nil || len(v.Channels) != 1 || v.Channels[0] != created {
		t.Fatal(v, err)
	}
	q.Action = "bind"
	q.Expected = &other
	if _, err = a.ManageCurrentChannel(ctx, q); err == nil {
		t.Fatal("bound another endpoint")
	}
	q.Expected = &created
	v, err = a.ManageCurrentChannel(ctx, q)
	if err != nil || v.Current == nil || *v.Current != created {
		t.Fatal(v, err)
	}
	q.Action = "rename"
	q.Name = "renamed"
	v, err = a.ManageCurrentChannel(ctx, q)
	if err != nil || v.Current == nil || v.Current.ID != created.ID || v.Current.Name != q.Name || v.Generation != row.Generation {
		t.Fatal(v, err)
	}
	if _, err = a.ManageCurrentChannel(ctx, q); err == nil {
		t.Fatal("stale definition renamed")
	}
}
