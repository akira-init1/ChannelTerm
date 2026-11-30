package command

import (
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// requireClientToken authenticates non-MCP HTTP APIs. Their handlers enforce
// the access needed for each operation, including management-only mutations.
func requireClientToken(store config.ClientStore, next http.Handler) http.Handler {
	return requireHTTPIdentity(store, "Bearer", "", next)
}

const operatorScheme = "ChannelTerm-Operator"

// operatorPath keeps the human terminal on the same listener and at a separate path for
// the configured endpoint. A generic Agent Bearer cannot authenticate on this route.
func operatorPath(path string) string {
	if path == "" {
		path = "/"
	}
	return "/operator" + path
}

// requireHTTPIdentity verifies the bearer against the current store and binds
// its registered identity. A nonempty kind also restricts the entire route.
func requireHTTPIdentity(store config.ClientStore, scheme, kind string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(header, scheme+" ") || len(header) > 4096 {
			w.Header().Set("WWW-Authenticate", scheme)
			http.Error(w, "unauthorized: check the configured credential; ask the operator to inspect or rotate it in AI Integration > Agent identities", http.StatusUnauthorized)
			return
		}
		token := strings.TrimPrefix(header, scheme+" ")
		client, ok, err := store.Authenticate(token)
		if err != nil {
			http.Error(w, "client authentication unavailable", http.StatusServiceUnavailable)
			return
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", scheme)
			http.Error(w, "unauthorized: check the configured credential; ask the operator to inspect or rotate it in AI Integration > Agent identities", http.StatusUnauthorized)
			return
		}
		if kind != "" && client.Kind != kind {
			http.Error(w, "credential not authorized for this endpoint", http.StatusForbidden)
			return
		}
		ctx := app.WithClientAccess(r.Context(), app.ClientAccess{Write: client.WriteAllowed || client.Kind == "user", Manage: client.Kind == "user"})
		ctx = app.WithCredentialGeneration(ctx, config.CredentialGenerationTag(token))
		ctx = app.WithClientIdentity(ctx, session.ClientIdentity{ID: client.ID, Name: client.Name, Kind: client.Kind})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// loadHTTPClientToken preserves explicit client credentials. Only the trusted
// local account's implicit default uses the separate management registration.
func loadHTTPClientToken() (string, error) {
	if os.Getenv(httpAuthTokenEnvVar) != "" {
		return explicitHTTPClientToken()
	}
	store, err := config.DefaultClientStore()
	if err != nil {
		return "", err
	}
	return store.LoadOrCreateLocalClientToken()
}

// explicitHTTPClientToken is also used for MCP client configuration. Requiring
// an explicit independent credential prevents exporting local management by default.
func explicitHTTPClientToken() (string, error) {
	token := strings.TrimSpace(os.Getenv(httpAuthTokenEnvVar))
	if token == "" || len(token) > 4096 || strings.ContainsAny(token, "\r\n \t") {
		return "", fmt.Errorf("set %s to an independent client credential; use clients add --credential-file FILE first", httpAuthTokenEnvVar)
	}
	return token, nil
}

// requireDesktopManagement applies the same application grants to non-MCP
// desktop routes. GET observes profiles; all current mutations require management.
func requireDesktopManagement(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		effect := app.ClientManage
		if r.Method == http.MethodGet {
			effect = app.ClientRead
		}
		if err := app.CheckClientAccess(r.Context(), effect); err != nil {
			http.Error(w, "client permission denied", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// localHTTPTokenKey is only set by a foreground Host composition for its own
// attachment. External client inputs and environment credentials cannot set it.
type localHTTPTokenKey struct{}
