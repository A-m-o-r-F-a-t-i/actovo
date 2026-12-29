package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

// EmergencyReadOnlyState 控制 0.1 秒全局只读急停熔断开关。
type EmergencyReadOnlyState struct {
	active atomic.Bool
}

func (e *EmergencyReadOnlyState) Enabled() bool {
	return e != nil && e.active.Load()
}

func (e *EmergencyReadOnlyState) Set(enabled bool) {
	if e != nil {
		e.active.Store(enabled)
	}
}

// VirtualSliceConfig 定义 /mcp/s/{slug} 虚拟服务切片的工具白名单与只读策略。
type VirtualSliceConfig struct {
	Slug         string   `json:"slug"`
	ReadOnly     bool     `json:"read_only"`
	AllowedTools []string `json:"allowed_tools,omitempty"`
}

// VirtualSliceRegistry 维护 /mcp/s/{slug} 切片定义。
type VirtualSliceRegistry struct {
	mu     sync.RWMutex
	slices map[string]VirtualSliceConfig
}

func NewVirtualSliceRegistry() *VirtualSliceRegistry {
	return &VirtualSliceRegistry{
		slices: map[string]VirtualSliceConfig{
			"readonly": {Slug: "readonly", ReadOnly: true},
			"coding":   {Slug: "coding", ReadOnly: false},
			"notes":    {Slug: "notes", ReadOnly: false},
			"ops":      {Slug: "ops", ReadOnly: false},
		},
	}
}

func (r *VirtualSliceRegistry) Get(slug string) (VirtualSliceConfig, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cfg, ok := r.slices[strings.ToLower(strings.TrimSpace(slug))]
	return cfg, ok
}

func (r *VirtualSliceRegistry) Set(cfg VirtualSliceConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.slices[strings.ToLower(strings.TrimSpace(cfg.Slug))] = cfg
}

var readOnlyToolWhitelist = map[string]bool{
	"read_file":             true,
	"list_dir":              true,
	"search_files":          true,
	"find_files":            true,
	"git_inspect":           true,
	"get_file_outline":      true,
	"query_structured_data": true,
	"workspace_context":     true,
	"list_file_snapshots":   true,
	"preview_snapshot_diff": true,
	"recall_search":         true,
	"recall_get":            true,
}

// mcpScopedHandler 统一承载 /mcp/ro、/mcp/s/{slug}、全局只读急停拦截与 _fields 响应裁剪。
func mcpScopedHandler(
	base http.Handler,
	forceReadOnly bool,
	slices *VirtualSliceRegistry,
	emergencyRO *EmergencyReadOnlyState,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		readOnly := forceReadOnly || (emergencyRO != nil && emergencyRO.Enabled())
		var allowedTools map[string]bool

		if strings.HasPrefix(r.URL.Path, "/mcp/s/") {
			slug := strings.Trim(strings.TrimPrefix(r.URL.Path, "/mcp/s/"), "/")
			if slug == "" || strings.Contains(slug, "/") {
				http.NotFound(w, r)
				return
			}
			if slices != nil {
				sliceCfg, ok := slices.Get(slug)
				if !ok {
					http.NotFound(w, r)
					return
				}
				if sliceCfg.ReadOnly {
					readOnly = true
				}
				if len(sliceCfg.AllowedTools) > 0 {
					allowedTools = make(map[string]bool, len(sliceCfg.AllowedTools))
					for _, t := range sliceCfg.AllowedTools {
						allowedTools[t] = true
					}
				}
			}
		}

		var projectFields []string
		if r.Method == http.MethodPost {
			rawBody, err := readAllAndRestore(r)
			if err == nil && len(rawBody) > 0 {
				var rpc struct {
					ID     any    `json:"id"`
					Method string `json:"method"`
					Params struct {
						Name      string         `json:"name"`
						Arguments map[string]any `json:"arguments"`
					} `json:"params"`
				}
				if json.Unmarshal(rawBody, &rpc) == nil && rpc.Method == "tools/call" {
					toolName := strings.TrimSpace(rpc.Params.Name)
					if readOnly && !readOnlyToolWhitelist[toolName] {
						writeJSONRPCError(w, rpc.ID, -32602, "READ_ONLY_MODE: write or shell tool '"+toolName+"' is blocked on read-only endpoint")
						return
					}
					if allowedTools != nil && !allowedTools[toolName] {
						writeJSONRPCError(w, rpc.ID, -32602, "SLICE_FORBIDDEN: tool '"+toolName+"' is not enabled in this virtual slice")
						return
					}
					if rawFields, ok := rpc.Params.Arguments["_fields"]; ok {
						projectFields = parseFieldsList(rawFields)
					}
				}
			}
		}

		if len(projectFields) == 0 {
			base.ServeHTTP(w, r)
			return
		}

		buf := &bufferedResponseWriter{header: make(http.Header), status: http.StatusOK}
		base.ServeHTTP(buf, r)
		body := buf.body.Bytes()
		if strings.Contains(strings.ToLower(buf.header.Get("Content-Type")), "application/json") {
			body = ProjectJSONFields(body, projectFields)
		}
		for k, vals := range buf.header {
			if strings.EqualFold(k, "Content-Length") {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(buf.status)
		_, _ = w.Write(body)
	}
}

// ProjectJSONFields 按字段白名单裁剪 JSON 对象（支持顶层或 JSON-RPC result 字段投影）。
func ProjectJSONFields(raw []byte, fields []string) []byte {
	if len(fields) == 0 {
		return raw
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return raw
	}
	allow := make(map[string]bool, len(fields))
	for _, f := range fields {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			allow[trimmed] = true
		}
	}
	if resultMap, ok := payload["result"].(map[string]any); ok {
		payload["result"] = filterMapFields(resultMap, allow)
	} else {
		payload = filterMapFields(payload, allow)
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return raw
	}
	return out
}

func filterMapFields(m map[string]any, allow map[string]bool) map[string]any {
	out := make(map[string]any, len(allow))
	for k, v := range m {
		if allow[k] {
			out[k] = v
		}
	}
	return out
}

func parseFieldsList(raw any) []string {
	switch v := raw.(type) {
	case string:
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func readAllAndRestore(r *http.Request) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r.Body); err != nil {
		return nil, err
	}
	data := buf.Bytes()
	r.Body = nopCloser{bytes.NewReader(data)}
	return data, nil
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

type bufferedResponseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferedResponseWriter) Header() http.Header         { return b.header }
func (b *bufferedResponseWriter) WriteHeader(statusCode int)  { b.status = statusCode }
func (b *bufferedResponseWriter) Write(p []byte) (int, error) { return b.body.Write(p) }

func writeJSONRPCError(w http.ResponseWriter, id any, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}

// UndoStoreAPI 抽象持久化 Undo 栈接口，供本地管理端口调用。
type UndoStoreAPI interface {
	ListJSON(workspace string, limit int) (any, error)
	PreviewDiff(entryID string) (string, error)
	RollbackJSON(entryID string, paths []string, force bool) (any, []string, error)
}

// registerLocalUndoAndSafetyRoutes 注册本机管理端口的 Undo 历史抽屉与 0.1 秒急停只读接口。
func registerLocalUndoAndSafetyRoutes(mux *http.ServeMux, cfg config.Config, undoStore UndoStoreAPI, emergencyRO *EmergencyReadOnlyState) {
	if mux == nil {
		return
	}
	register := func(path string, handler http.HandlerFunc) {
		mux.HandleFunc(path, localAdminHandler(cfg, handler))
	}
	register("/api/v1/runtime/read-only", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, map[string]any{"read_only": emergencyRO.Enabled()})
		case http.MethodPost:
			var req struct {
				ReadOnly bool `json:"read_only"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			emergencyRO.Set(req.ReadOnly)
			writeJSON(w, map[string]any{"ok": true, "read_only": emergencyRO.Enabled()})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})

	if undoStore == nil {
		return
	}
	register("/api/v1/undo/entries", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		entries, err := undoStore.ListJSON(r.URL.Query().Get("workspace"), limit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"entries": entries})
	})
	register("/api/v1/undo/entries/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/undo/entries/")
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		entryID, action := parts[0], parts[1]
		switch {
		case action == "diff" && r.Method == http.MethodGet:
			diffText, err := undoStore.PreviewDiff(entryID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusNotFound)
				return
			}
			writeJSON(w, map[string]any{"entry_id": entryID, "diff": diffText})
		case action == "rollback" && r.Method == http.MethodPost:
			var req struct {
				Paths []string `json:"paths"`
				Force bool     `json:"force"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			entry, restored, err := undoStore.RollbackJSON(entryID, req.Paths, req.Force)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			writeJSON(w, map[string]any{"ok": true, "entry": entry, "restored_paths": restored})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}
