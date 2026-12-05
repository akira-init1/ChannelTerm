package guiapi

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/akira-init1/ChannelTerm/internal/core/app"
	"github.com/akira-init1/ChannelTerm/internal/core/config"
)

// FileTransferReloadPath reloads service settings without importing grants.
const FileTransferReloadPath = "/gui/v1/file-transfer/reload"

// FileGrantImportPath explicitly publishes reviewed temporary file grants.
const FileGrantImportPath = "/gui/v1/file-transfer/import-grants"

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
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var err error
		if r.URL.RawQuery == "" {
			if r.URL.Path == FileGrantImportPath {
				err = application.ImportFileGrants(r.Context())
			} else {
				err = application.ReloadFileTransferConfig(r.Context())
			}
		} else {
			query, parseErr := url.ParseQuery(r.URL.RawQuery)
			ids := query["channel_id"]
			if r.URL.Path != FileGrantImportPath || parseErr != nil || len(query) != 1 || len(ids) != 1 || !config.ValidChannelID(ids[0]) {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			err = application.ReloadChannelFileGrant(r.Context(), ids[0])
		}
		switch {
		case errors.Is(err, app.ErrClientPermissionDenied):
			w.WriteHeader(http.StatusForbidden)
		case errors.Is(err, app.ErrChannelNotOwned):
			w.WriteHeader(http.StatusConflict)
		case err != nil:
			http.Error(w, "could not load or validate Host file transfer configuration", http.StatusUnprocessableEntity)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
