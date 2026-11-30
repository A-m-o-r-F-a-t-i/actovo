package httpx

import (
	"errors"
	"net/http"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
)

func registerLocalRecallRoutes(mux *http.ServeMux, authority *recall.Router, cfg config.Config) {
	reply := func(w http.ResponseWriter, status recall.Response, err error) {
		switch {
		case errors.Is(err, recall.ErrDisabled):
			writeJSON(w, map[string]string{"connection": "disabled"})
		case errors.Is(err, recall.ErrEntryNotFound):
			writeRuntimeAPIError(w, http.StatusNotFound, err.Error(), "Recall entry unavailable")
		case errors.Is(err, recall.ErrRevisionConflict), errors.Is(err, recall.ErrRequestConflict):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "The Recall record changed")
		case errors.Is(err, recall.ErrAuthorityChanged):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "Recall authority changed")
		case err != nil:
			writeRuntimeAPIError(w, http.StatusBadGateway, "RECALL_HOST_UNAVAILABLE", "Recall authority unavailable")
		default:
			writeJSON(w, status)
		}
	}
	mux.HandleFunc("GET /v1/recall/inbox", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		status, err := authority.Inbox(r.Context(), recall.CaptureRequest{Action: "list"}, "")
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/inbox/{id}", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		status, err := authority.Inbox(r.Context(), recall.CaptureRequest{Action: "read", ID: r.PathValue("id")}, "")
		reply(w, status, err)
	}))
	mux.HandleFunc("POST /v1/recall/inbox/{id}", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		var input recall.CaptureRequest
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		if input.Action != "accept" && input.Action != "discard" {
			writeRuntimeAPIError(w, http.StatusBadRequest, "RECALL_INVALID_ARGUMENTS", "Choose accept or discard")
			return
		}
		input.ID = r.PathValue("id")
		status, err := authority.Inbox(r.Context(), input, "")
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/authority", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		status, err := authority.Status(r.Context())
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/search", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		status, err := authority.Search(r.Context(), recall.SearchRequest{Query: query.Get("query"), Kind: query.Get("kind"), Scope: query.Get("scope"), IncludeSnippet: true})
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/entry", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		status, err := authority.Read(r.Context(), r.URL.Query().Get("path"))
		reply(w, status, err)
	}))
}
