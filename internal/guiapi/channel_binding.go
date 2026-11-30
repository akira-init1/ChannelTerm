package guiapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

// ChannelBindingPath binds one saved resource to an operator-confirmed live terminal.
const ChannelBindingPath = "/gui/v1/channels/bind"

// ChannelBindingRequest pins both the catalog identity and the specific Host registration.
type ChannelBindingRequest struct {
	ChannelID  string `json:"channel_id"`
	SessionID  string `json:"session_id"`
	Generation string `json:"registration_generation"`
}

func channelBindingHandler(application *app.Application) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Origin") != "" || app.CheckClientAccess(r.Context(), app.ClientManage) != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var q ChannelBindingRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		d.DisallowUnknownFields()
		if r.URL.RawQuery != "" || d.Decode(&q) != nil || d.Decode(&struct{}{}) != io.EOF ||
			q.ChannelID == "" || q.SessionID == "" || q.Generation == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		err := application.BindSavedChannel(r.Context(), q.ChannelID, q.SessionID, q.Generation)
		switch {
		case errors.Is(err, app.ErrClientPermissionDenied), errors.Is(err, app.ErrControlRequired), errors.Is(err, app.ErrClientInstance):
			w.WriteHeader(http.StatusForbidden)
		case err != nil:
			w.WriteHeader(http.StatusConflict)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
