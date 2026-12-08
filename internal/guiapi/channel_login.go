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

// BusinessGrantsPath manages temporary and persistent business records on this Host.
const BusinessGrantsPath = "/gui/v1/grants"

// SSHReadReviewPath is served only on the trusted operator listener.
const SSHReadReviewPath = "/operator/v1/ssh-read-review"

// SSHReadReviewHandler adapts an authenticated operator's versioned decision.
// The composition root keeps this endpoint off every Agent-facing listener.
func SSHReadReviewHandler(application *app.Application) http.Handler {
	return channelManagementHandler(application.ManageSSHReadRequest)
}

// DiscoveryPolicyPath reviews one Agent issuance's saved Channel visibility.
const DiscoveryPolicyPath = "/gui/v1/channels/discovery-policy"

func channelPolicyHandler[P any](publish func(context.Context, P) error) http.HandlerFunc {
	return channelManagementHandler(func(ctx context.Context, q P) (any, error) {
		return nil, publish(ctx, q)
	})
}

func channelManagementHandler[P, R any](manage func(context.Context, P) (R, error)) http.HandlerFunc {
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
		result, err := manage(r.Context(), q)
		switch {
		case errors.Is(err, app.ErrClientPermissionDenied):
			w.WriteHeader(http.StatusForbidden)
		case errors.Is(err, app.ErrChannelNotOwned), errors.Is(err, app.ErrGrantReviewChanged):
			w.WriteHeader(http.StatusConflict)
		case err != nil:
			w.WriteHeader(http.StatusUnprocessableEntity)
		case any(result) == nil:
			w.WriteHeader(http.StatusNoContent)
		default:
			reply(w, http.StatusOK, result)
		}
	}
}
