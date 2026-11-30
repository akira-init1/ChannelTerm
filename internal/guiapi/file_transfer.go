package guiapi

import (
	"errors"
	"net/http"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
)

// FileTransferReloadPath reloads the standalone HTTP Host's managed transfer grant.
const FileTransferReloadPath = "/gui/v1/file-transfer/reload"

func fileTransferReloadHandler(application *app.Application) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		err := application.ReloadFileTransferConfig(r.Context())
		switch {
		case errors.Is(err, app.ErrClientPermissionDenied):
			w.WriteHeader(http.StatusForbidden)
		case errors.Is(err, app.ErrFileTransfersActive):
			http.Error(w, app.ErrFileTransfersActive.Error(), http.StatusConflict)
		case err != nil:
			http.Error(w, "could not load or validate Host file transfer configuration", http.StatusUnprocessableEntity)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
