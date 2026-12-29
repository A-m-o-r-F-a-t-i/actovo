package httpx

import (
	"encoding/json"
	"net/http"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func registerLocalMCPToolReview(mux *http.ServeMux, cfg config.Config, store *toolmcp.QuarantineStore) {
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
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&request); err != nil {
				http.Error(w, "invalid tool review request", http.StatusBadRequest)
				return
			}
			record, err := store.ApproveDefinition(request.Server, request.Tool, request.Digest)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			writeJSON(w, record)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
}
