package guiapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// AgentsPath is the authenticated Host endpoint for Agent administration.
const AgentsPath = "/gui/v1/agents"

// AgentHandler requires management authority for all operations, including
// enumeration. Authentication must wrap this handler at the composition root.
func AgentHandler(store config.ClientStore) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 {
			http.Error(w, "browser origin rejected", http.StatusForbidden)
			return
		}
		if app.ClientIdentityFromContext(r.Context()).Kind != "user" || app.CheckClientAccess(r.Context(), app.ClientManage) != nil {
			http.Error(w, "management credential required", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "expected POST", http.StatusMethodNotAllowed)
			return
		}
		var q app.AgentRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&q) != nil || decoder.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid agent request", http.StatusBadRequest)
			return
		}
		result, err := app.ManageAgent(store, q)
		if err != nil {
			if errors.Is(err, config.ErrAgentNotFound) {
				http.Error(w, "agent identity not found", http.StatusNotFound)
			} else {
				http.Error(w, "agent operation failed", http.StatusBadRequest)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
}
