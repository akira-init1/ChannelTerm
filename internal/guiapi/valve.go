package guiapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// ValvePath is the authenticated operator endpoint for device-access vetoes.
const ValvePath = "/gui/v1/valve"

// CollaborationPath is the human management endpoint for volatile Agent approvals.
const CollaborationPath = "/gui/v1/collaborations"

// CollaborationHandler passes authenticated human requests to the executing Host.
func CollaborationHandler(application *app.Application, store config.ClientStore) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 || app.CheckHostManagement(r.Context()) != nil {
			http.Error(w, "management credential required", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "expected POST", http.StatusMethodNotAllowed)
			return
		}
		var request app.CollaborationRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if r.URL.RawQuery != "" || r.URL.ForceQuery || d.Decode(&request) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid collaboration request", http.StatusBadRequest)
			return
		}
		rows, err := application.ManageCollaborations(r.Context(), store, request)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	})
}

// ValveHandler applies human management requests to the executing Application.
func ValveHandler(application *app.Application) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 || app.CheckHostManagement(r.Context()) != nil {
			http.Error(w, "management credential required", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "expected POST", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.Error(w, "valve selectors belong in the request body", http.StatusBadRequest)
			return
		}
		var request struct {
			Action    string          `json:"action"`
			ChannelID json.RawMessage `json:"channel_id"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&request) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid valve request", http.StatusBadRequest)
			return
		}
		switch request.Action {
		case "channel_status", "channel_close", "channel_open":
			var id string
			if json.Unmarshal(request.ChannelID, &id) != nil || id == "" {
				http.Error(w, "expected a saved Channel ID", http.StatusBadRequest)
				return
			}
			status, err := application.ManageChannelValve(r.Context(), id, request.Action[len("channel_"):])
			if err != nil {
				if errors.Is(err, app.ErrChannelValveStorage) {
					http.Error(w, "Channel Valve persistence unconfirmed; inspect this Host and retry", http.StatusInternalServerError)
					return
				}
				http.Error(w, "saved Channel unavailable", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(status)
			return
		}
		if request.ChannelID != nil {
			http.Error(w, "unexpected Channel selector for Host action", http.StatusBadRequest)
			return
		}
		status, err := application.ManageMasterValve(r.Context(), request.Action)
		if err != nil {
			http.Error(w, "valve request rejected", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(status)
	})
}
