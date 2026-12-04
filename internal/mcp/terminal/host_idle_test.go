package terminal

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

func TestHostIdleStatusIsReadOnlyAndLegacyMonitoringRequiresRegistration(t *testing.T) {
	m := session.NewManager()
	defer m.Close()
	a, err := app.New(app.Dependencies{Manager: m, Idle: app.IdlePolicy{SessionTimeout: 30 * time.Second, Origin: "desktop"}})
	if err != nil {
		t.Fatal(err)
	}
	operator := app.WithClientAccess(app.WithClientIdentity(t.Context(), session.ClientIdentity{ID: "fixture", Kind: "user"}), app.ClientAccess{Manage: true})
	if _, err := a.ManageMasterValve(operator, "open"); err != nil {
		t.Fatal(err)
	}
	wrapped := authorizedTool{Tool: &hostIdleTool{application: a}, application: a}
	ctx := app.WithStdioObserver(t.Context())
	result, err := wrapped.Call(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	status := result["policy"].(app.HostIdleStatus)
	if status.Mode != "release" || status.Origin != "desktop" || status.SessionTimeoutMS != 30000 {
		t.Fatal(status)
	}
	if _, err := wrapped.Call(ctx, json.RawMessage(`{"mode":"keep"}`)); err == nil {
		t.Fatal("status accepted mutation")
	}
	if _, _, err := a.BeginClientCall(ctx, "anything", "terminal_read", false); !errors.Is(err, app.ErrIdleRegistration) {
		t.Fatal(err)
	}
}

func TestFencedResultOnlyReportsConfirmedInputWhileCredentialIsLive(t *testing.T) {
	payload := tool.Result{"bytes_written": 2, "data": "private", "session_id": "hidden"}
	for _, tc := range []struct {
		name   string
		reason error
		count  bool
	}{
		{"terminal_write", app.ErrValveClosed, true}, {"terminal_write_leased", app.ErrValveClosed, true},
		{"terminal_read", app.ErrValveClosed, false}, {"terminal_write", app.ErrClientPermissionDenied, false},
	} {
		result, err := fencedResult(tc.name, payload, tc.reason)
		if !errors.Is(err, tc.reason) || tc.count && (len(result) != 1 || result["bytes_written"] != 2) || !tc.count && result != nil {
			t.Fatalf("%s: %v %v", tc.name, result, err)
		}
	}
}
