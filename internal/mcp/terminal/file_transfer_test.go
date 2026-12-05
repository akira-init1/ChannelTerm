package terminal

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestFileTransferToolRejectsInvalidInputAndEnforcesWrites(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	a, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	tool := authorizedTool{Tool: &fileTransferTool{application: a}}
	for _, input := range []string{`null`, `{}`, `{"action":"unknown"}`, `{"action":"interrupt","transfer_id":"FT-example","wait_ms":1}`, `{"action":"interrupt","transfer_id":"FT-example","session_id":"other"}`, `{"action":"status","transfer_id":"x","sources":["a"]}`, `{"action":"cancel","transfer_id":"x","wait_ms":30001}`, `{"action":"start","unexpected":true}`, `{"action":"status"} {}`} {
		if _, err := tool.Call(app.WithLocalOperator(t.Context()), json.RawMessage(input)); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	ctx := app.WithClientAccess(app.WithClientIdentity(t.Context(), session.ClientIdentity{ID: "reader", Kind: "agent"}), app.ClientAccess{})
	if _, err := tool.Call(ctx, json.RawMessage(`{"action":"start"}`)); !errors.Is(err, app.ErrClientPermissionDenied) {
		t.Fatal(err)
	}
	if _, err := tool.Call(ctx, json.RawMessage(`{"action":"interrupt","transfer_id":"FT-abcdefghijklmnop"}`)); !errors.Is(err, app.ErrClientPermissionDenied) {
		t.Fatal(err)
	}
	if _, err := tool.Call(ctx, json.RawMessage(`{"action":"cancel","transfer_id":"x"}`)); !errors.Is(err, app.ErrClientPermissionDenied) {
		t.Fatal(err)
	}
	if _, err := tool.Call(ctx, json.RawMessage(`{"action":"status","transfer_id":"x"}`)); errors.Is(err, app.ErrClientPermissionDenied) {
		t.Fatal("read-only status denied")
	}
}

func TestFileTransferListAllowsReadersAndRejectsUnexpectedArguments(t *testing.T) {
	manager := session.NewManager()
	defer manager.Close()
	a, err := app.New(app.Dependencies{Manager: manager})
	if err != nil {
		t.Fatal(err)
	}
	operator := app.WithClientAccess(app.WithClientIdentity(t.Context(), session.ClientIdentity{ID: "fixture", Kind: "user"}), app.ClientAccess{Manage: true})
	if _, err := a.ManageMasterValve(operator, "open"); err != nil {
		t.Fatal(err)
	}
	tool := authorizedTool{Tool: &listFileTransfersTool{application: a}, application: a}
	ctx := app.WithClientAccess(app.WithClientIdentity(t.Context(), session.ClientIdentity{ID: "reader", Kind: "agent"}), app.ClientAccess{})
	result, err := tool.Call(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := result["transfers"].([]app.TransferSummary)
	if !ok || rows == nil || len(rows) != 0 {
		t.Fatalf("expected empty public list, got %#v", result)
	}
	for _, input := range []string{`null`, `{"cancel":true}`, `{"transfer_id":"FT-example"}`, `{} {}`} {
		if _, err := tool.Call(ctx, json.RawMessage(input)); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}
