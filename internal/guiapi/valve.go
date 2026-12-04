package guiapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

// ValvePath is the authenticated operator endpoint for device-access vetoes.
const ValvePath = "/gui/v1/valve"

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
		var request struct {
			Action string `json:"action"`
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&request) != nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid valve request", http.StatusBadRequest)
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
