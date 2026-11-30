package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
	"github.com/akira-init1/ChannelTerm/internal/core/tool"
)

type accessProbe struct{ called bool }

func (*accessProbe) Name() string                  { return "future_unknown_operation" }
func (*accessProbe) Description() string           { return "test" }
func (*accessProbe) InputSchema() tool.InputSchema { return tool.InputSchema{Type: "object"} }
func (p *accessProbe) Call(context.Context, json.RawMessage) (tool.Result, error) {
	p.called = true
	return tool.Result{}, nil
}

func TestUnclassifiedToolsNeverReachInvocation(t *testing.T) {
	probe := &accessProbe{}
	wrapped := authorizedTool{Tool: probe}
	for _, ctx := range []context.Context{
		t.Context(),
		app.WithClientAccess(t.Context(), app.ClientAccess{}),
		app.WithClientAccess(t.Context(), app.ClientAccess{Write: true, Manage: true}),
	} {
		_, err := wrapped.Call(ctx, nil)
		if !errors.Is(err, app.ErrClientPermissionDenied) || probe.called {
			t.Fatalf("unclassified tool called = %v, error = %v", probe.called, err)
		}
	}
}

func TestRegisteredToolsHaveReviewedEffects(t *testing.T) {
	application, err := app.New(app.Dependencies{Manager: session.NewManager()})
	if err != nil {
		t.Fatal(err)
	}
	registered, err := NewTools(application)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range registered {
		if err := app.CheckClientAccess(app.WithLocalOperator(t.Context()), clientEffect(entry.Name())); err != nil {
			t.Errorf("tool %q has no reviewed effect: %v", entry.Name(), err)
		}
	}
}
