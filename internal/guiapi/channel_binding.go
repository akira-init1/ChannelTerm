package guiapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// CurrentChannelPath manages a reviewed binding on the executing Host.
const CurrentChannelPath = "/gui/v1/channels/current"

// ChannelBindingPath binds one saved resource to an operator-confirmed live terminal.
const ChannelBindingPath = "/gui/v1/channels/bind"

// ChannelTerminalAccessPath publishes one Channel's terminal policy on its owner.
const ChannelTerminalAccessPath = "/gui/v1/channels/terminal-access"

func channelTerminalAccessHandler(application *app.Application) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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
		var q struct {
			ChannelID string `json:"channel_id"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		d.DisallowUnknownFields()
		if r.URL.RawQuery != "" || d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || !config.ValidChannelID(q.ChannelID) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		err := application.ReloadChannelTerminalAccess(r.Context(), q.ChannelID)
		switch {
		case errors.Is(err, app.ErrChannelNotOwned):
			w.WriteHeader(http.StatusConflict)
		case err != nil:
			w.WriteHeader(http.StatusUnprocessableEntity)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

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
