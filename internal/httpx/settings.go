package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func registerSettingsRoutes(mux *http.ServeMux, cfg config.Config) {
	service := config.FileService{Path: cfg.SettingsFile}
	mux.HandleFunc("GET /v1/config", localControl(cfg, func(w http.ResponseWriter, _ *http.Request) {
		document, err := service.Document()
		if err != nil {
			writeRuntimeAPIError(w, http.StatusServiceUnavailable, "CONFIG_UNAVAILABLE", err.Error())
			return
		}
		writeJSON(w, document)
	}))
	mux.HandleFunc("PUT /v1/config", localControl(cfg, func(w http.ResponseWriter, request *http.Request) {
		var input struct {
			ExpectedRevision string `json:"expected_revision"`
			TOML             string `json:"toml"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, config.MaxSettingsBytes*3))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
			writeRuntimeAPIError(w, http.StatusBadRequest, "INVALID_CONFIG_UPDATE", "A configuration revision and TOML document are required")
			return
		}
		document, err := service.SaveDocument(request.Context(), input.ExpectedRevision, input.TOML)
		switch {
		case errors.Is(err, config.ErrSettingsConflict):
			writeRuntimeAPIError(w, http.StatusConflict, "CONFIG_REVISION_CONFLICT", "The configuration file changed. Reload it before saving.")
		case err != nil:
			writeRuntimeAPIError(w, http.StatusBadRequest, "INVALID_CONFIG_UPDATE", err.Error())
		default:
			writeJSON(w, document)
		}
	}))
}
