package guiapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

// ChannelLoginPolicyPath publishes a connection-only delegation on this Host.
const ChannelLoginPolicyPath = "/gui/v1/channels/login-policy"

// ChannelBusinessPolicyPath publishes a designated executor's durable SSH business policy.
const ChannelBusinessPolicyPath = "/gui/v1/channels/business-policy"

func channelPolicyHandler[P any](publish func(context.Context, P) error) http.HandlerFunc {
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
		var q P
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		d.DisallowUnknownFields()
		if r.URL.RawQuery != "" || d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		err := publish(r.Context(), q)
		switch {
		case errors.Is(err, app.ErrClientPermissionDenied):
			w.WriteHeader(http.StatusForbidden)
		case err != nil:
			w.WriteHeader(http.StatusUnprocessableEntity)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
