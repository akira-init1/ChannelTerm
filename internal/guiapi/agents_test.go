package guiapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

func TestAgentManagementRoutesRequireAccountScope(t *testing.T) {
	local := app.WithLocalOperator(t.Context())
	scoped := app.WithClientIdentity(t.Context(), session.ClientIdentity{
		ID: "operator", Kind: "user", InstanceID: "terminal",
	})
	scoped = app.WithClientAccess(scoped, app.ClientAccess{Manage: true})
	for _, tc := range []struct {
		method, path string
		handler      http.Handler
	}{
		{http.MethodPost, AgentsPath, AgentHandler(app.NewHostCredentials(config.ClientStore{}))},
		{http.MethodGet, AgentActivityPath, AgentActivityHandler(config.ClientStore{}, nil, nil)},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, ctx := range []context.Context{local, scoped} {
				request := httptest.NewRequestWithContext(ctx, tc.method, tc.path, nil)
				response := httptest.NewRecorder()
				tc.handler.ServeHTTP(response, request)
				if response.Code != http.StatusForbidden {
					t.Fatalf("management request returned HTTP %d", response.Code)
				}
			}
		})
	}
}
