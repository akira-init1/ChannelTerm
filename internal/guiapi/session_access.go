package guiapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
	"github.com/akira-init1/ChannelTerm/internal/core/session"
)

// SessionAccessPath manages terminal permissions on one temporary registration.
const SessionAccessPath = "/gui/v1/sessions/terminal-access"

// SessionAccessRequest identifies the confirmed registration and credential. A
// grant requires the non-bearer reference, so rotation invalidates a delayed grant.
type SessionAccessRequest struct {
	Operation  string `json:"operation"`
	Action     string `json:"action"`
	SessionID  string `json:"session_id"`
	Generation string `json:"registration_generation"`
	ClientID   string `json:"client_id"`
	Issuance   string `json:"credential_generation,omitempty"`
}

// SessionAccessHandler accepts authenticated human administration on the Host
// that owns the live registration, including a foreground terminal Host.
func SessionAccessHandler(application *app.Application, store config.ClientStore) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 || app.CheckHostManagement(r.Context()) != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var q SessionAccessRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		d.DisallowUnknownFields()
		if r.URL.RawQuery != "" || d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF ||
			(q.Operation != "read" && q.Operation != "write") || q.SessionID == "" || q.Generation == "" || q.ClientID == "" ||
			!(q.Action == "grant" && q.Issuance != "" || q.Action == "revoke" && q.Issuance == "") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if q.Action == "grant" {
			current, err := store.GrantReference(q.ClientID)
			if err != nil || current != q.Issuance {
				w.WriteHeader(http.StatusConflict)
				return
			}
		}
		err := application.SetTemporaryTerminalAccess(r.Context(), q.SessionID, q.Generation, q.Operation, q.ClientID, q.Issuance)
		switch {
		case errors.Is(err, session.ErrResourceBindingConflict):
			w.WriteHeader(http.StatusConflict)
		case err != nil:
			w.WriteHeader(http.StatusUnprocessableEntity)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
}
