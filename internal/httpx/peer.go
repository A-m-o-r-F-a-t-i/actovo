package httpx

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/peer"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

func localControl(cfg config.Config, handler http.HandlerFunc) http.HandlerFunc {
	authorize := auth.Bearer{Token: cfg.AuthToken}
	return func(w http.ResponseWriter, r *http.Request) {
		if !directLoopbackRequest(r) {
			writeRuntimeAPIError(w, http.StatusForbidden, "LOCAL_ONLY", "A direct local connection is required")
			return
		}
		if cfg.AuthRequired() && (cfg.AuthToken == "" || !authorize.Authorized(r)) {
			writeRuntimeAPIError(w, http.StatusUnauthorized, "UNAUTHORIZED", "A local runtime credential is required")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		handler(w, r)
	}
}

func registerLocalPeerRoutes(mux *http.ServeMux, monitor *peer.Service, cfg config.Config) {
	reply := func(w http.ResponseWriter, value any, err error) {
		if err != nil {
			writeRuntimeAPIError(w, http.StatusBadGateway, "PEER_UNAVAILABLE", "Peer request unavailable")
			return
		}
		writeJSON(w, value)
	}
	mux.HandleFunc("GET /v1/peers", localControl(cfg, func(w http.ResponseWriter, _ *http.Request) {
		rows := []map[string]string{}
		for _, configured := range monitor.Peers() {
			rows = append(rows, map[string]string{"id": configured.ID, "display_name": configured.DisplayName})
		}
		writeJSON(w, map[string]any{"enabled": monitor.Enabled(), "peers": rows})
	}))
	mux.HandleFunc("GET /v1/peer-tasks", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		limit := 50
		if value := params.Get("limit"); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 1 || parsed > 100 {
				writeRuntimeAPIError(w, http.StatusBadRequest, "INVALID_LIMIT", "Invalid task page size")
				return
			}
			limit = parsed
		}
		cursor := params.Get("cursor")
		if cursor != "" && (params.Has("query") || params.Has("status")) {
			writeRuntimeAPIError(w, http.StatusBadRequest, "CURSOR_WITH_FILTER", "Continue with the cursor and page size")
			return
		}
		result, err := monitor.BrowseTasks(r.Context(), params.Get("query"), params.Get("status"), cursor, limit)
		if errors.Is(err, peer.ErrDirectoryCursor) {
			writeRuntimeAPIError(w, http.StatusGone, "CURSOR_EXPIRED", "Refresh the task directory")
			return
		}
		reply(w, result, err)
	}))
	mux.HandleFunc("GET /v1/peers/{id}/summary", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		result, err := monitor.FetchSummary(r.Context(), r.PathValue("id"))
		reply(w, result, err)
	}))
	mux.HandleFunc("GET /v1/peers/{id}/tasks", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		result, err := monitor.FetchTasks(r.Context(), r.PathValue("id"), r.URL.Query())
		reply(w, result, err)
	}))
	mux.HandleFunc("GET /v1/peers/{id}/conversations/{conversation}", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		result, err := monitor.FetchConversation(r.Context(), r.PathValue("id"), r.PathValue("conversation"))
		reply(w, result, err)
	}))
	mux.HandleFunc("GET /v1/peers/{id}/conversations/{conversation}/calls", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		result, err := monitor.FetchCalls(r.Context(), r.PathValue("id"), r.PathValue("conversation"), r.URL.Query())
		reply(w, result, err)
	}))
	mux.HandleFunc("POST /v1/peers/{id}/tasks/{task}/insertions", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		var input wire.Insertion
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		result, err := monitor.SubmitInsertion(r.Context(), r.PathValue("id"), r.PathValue("task"), input)
		reply(w, result, err)
	}))
}
