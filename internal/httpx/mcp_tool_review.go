package httpx

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func registerLocalMCPToolReview(
	mux *http.ServeMux,
	cfg config.Config,
	store *toolmcp.QuarantineStore,
	activeServers func(context.Context) (map[string]bool, error),
) {
	if store == nil {
		return
	}
	mux.HandleFunc("/api/mcp/tool-review", localAdminHandler(cfg, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			records, err := store.Records(r.Context())
			if err != nil {
				http.Error(w, "tool review store unavailable", http.StatusServiceUnavailable)
				return
			}
			writeJSON(w, map[string]any{"tools": records})
		case http.MethodPost:
			var request struct {
				Server string `json:"server_id"`
				Tool   string `json:"tool_name"`
				Digest string `json:"definition_sha256"`
				Direct *bool  `json:"direct,omitempty"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&request); err != nil {
				http.Error(w, "invalid tool review request", http.StatusBadRequest)
				return
			}
			var record toolmcp.ToolApprovalRecord
			var err error
			if request.Direct != nil {
				record, err = store.SetDirect(r.Context(), request.Server, request.Tool, request.Digest, *request.Direct)
			} else {
				record, err = store.ApproveDefinition(request.Server, request.Tool, request.Digest)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			writeJSON(w, record)
		case http.MethodDelete:
			if strings.EqualFold(r.URL.Query().Get("stale"), "true") {
				active := map[string]bool{}
				if activeServers != nil {
					var err error
					active, err = activeServers(r.Context())
					if err != nil {
						http.Error(w, "failed to load active MCP servers", http.StatusServiceUnavailable)
						return
					}
				}
				removed, err := store.PruneServers(r.Context(), active)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				writeJSON(w, map[string]any{"ok": true, "removed": removed})
				return
			}
			serverID := strings.TrimSpace(r.URL.Query().Get("server_id"))
			toolName := strings.TrimSpace(r.URL.Query().Get("tool_name"))
			if serverID == "" || toolName == "" {
				http.Error(w, "server_id and tool_name are required", http.StatusBadRequest)
				return
			}
			deleted, err := store.DeleteRecord(r.Context(), serverID, toolName)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, map[string]any{"ok": true, "removed": deleted})
		default:
			w.Header().Set("Allow", "GET, POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
}
