package recall

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (r *Router) Register(mux *http.ServeMux) {
	if r.store == nil {
		return
	}
	mux.HandleFunc("GET /api/recall/v1/tasks", r.requireScope(ScopeTasksQuery, func(w http.ResponseWriter, q *http.Request, subject string) {
		input, err := ParseTaskQuery(q.URL.Query())
		if err != nil {
			writeResponse(w, Response{}, err)
			return
		}
		result, err := r.QueryTasks(q.Context(), subject, input)
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("POST /api/recall/v1/task-queries", r.requireScope(ScopeTasksQuery, func(w http.ResponseWriter, q *http.Request, subject string) {
		var input TaskQuery
		if !decodeRequest(w, q, &input) {
			return
		}
		result, err := r.QueryTasks(q.Context(), subject, input)
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("GET /api/recall/v1/task-queries/{queryID}/coverage", r.requireScope(ScopeTasksQuery, func(w http.ResponseWriter, q *http.Request, subject string) {
		result, err := r.taskCoverage(q.Context(), subject, q.PathValue("queryID"))
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("GET /api/recall/v1/status", r.requireScope("read", func(w http.ResponseWriter, q *http.Request, _ string) {
		result, err := r.Status(q.Context())
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("POST /api/recall/v1/search", r.requireScope("read", func(w http.ResponseWriter, q *http.Request, _ string) {
		var request SearchRequest
		if !decodeRequest(w, q, &request) {
			return
		}
		result, err := r.Search(q.Context(), request)
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("GET /api/recall/v1/entries", r.requireScope("read", func(w http.ResponseWriter, q *http.Request, _ string) {
		input, err := ParseReadRequest(q.URL.Query())
		if err != nil {
			writeError(w, http.StatusBadRequest, "RECALL_INVALID_ARGUMENTS")
			return
		}
		result, err := r.Read(q.Context(), input)
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("POST /api/recall/v1/inbox/capture", r.requireScope("capture", func(w http.ResponseWriter, q *http.Request, subject string) {
		var input CaptureRequest
		if !decodeRequest(w, q, &input) {
			return
		}
		key := q.Header.Get("Idempotency-Key")
		if key == "" || len(key) > 256 {
			writeError(w, http.StatusBadRequest, "RECALL_IDEMPOTENCY_REQUIRED")
			return
		}
		input.Action = "submit"
		result, err := r.Inbox(q.Context(), input, subject+":"+key)
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("POST /api/recall/v1/inbox/review", r.requireScope("maintain", func(w http.ResponseWriter, q *http.Request, _ string) {
		var input CaptureRequest
		if !decodeRequest(w, q, &input) {
			return
		}
		if input.Action == "submit" {
			writeError(w, http.StatusBadRequest, "RECALL_INVALID_ARGUMENTS")
			return
		}
		result, err := r.Inbox(q.Context(), input, "")
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("POST /api/recall/v1/private-notes", r.requireScope("private-notes", func(w http.ResponseWriter, q *http.Request, _ string) {
		var input PrivateRequest
		if !decodeRequest(w, q, &input) {
			return
		}
		result, err := r.PrivateNote(q.Context(), input)
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("POST /api/recall/v1/maintain", r.requireScope("maintain", func(w http.ResponseWriter, q *http.Request, subject string) {
		var input MaintenanceRequest
		if !decodeRequest(w, q, &input) {
			return
		}
		key := q.Header.Get("Idempotency-Key")
		if input.Action == "restore" && (key == "" || len(key) > 256) {
			writeError(w, http.StatusBadRequest, "RECALL_IDEMPOTENCY_REQUIRED")
			return
		}
		result, err := r.Maintain(q.Context(), input, subject+":"+key)
		writeResponse(w, result, err)
	}))
	mux.HandleFunc("POST /api/recall/v1/write", r.requireScope("write", func(w http.ResponseWriter, q *http.Request, subject string) {
		var request WriteRequest
		if !decodeRequest(w, q, &request) {
			return
		}
		key := q.Header.Get("Idempotency-Key")
		if !request.Preview && (key == "" || len(key) > 256) {
			writeError(w, http.StatusBadRequest, "RECALL_IDEMPOTENCY_REQUIRED")
			return
		}
		result, err := r.Write(q.Context(), request, subject+":"+key)
		writeResponse(w, result, err)
	}))
}

func ParseReadRequest(params url.Values) (ReadRequest, error) {
	input := ReadRequest{Path: params.Get("path"), EntryID: params.Get("entry_id")}
	if raw := params.Get("revision"); raw != "" {
		revision, err := strconv.ParseUint(raw, 10, 63)
		if err != nil || revision == 0 {
			return ReadRequest{}, errors.New("invalid Recall revision")
		}
		input.Revision = revision
	}
	return input, nil
}

func (r *Router) requireScope(scope string, handler func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		started := time.Now()
		host, _, _ := net.SplitHostPort(q.RemoteAddr)
		if q.TLS == nil && !net.ParseIP(host).IsLoopback() {
			writeError(w, http.StatusForbidden, "RECALL_TLS_REQUIRED")
			return
		}
		token, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" || r.config.AuthToken != "" && hmac.Equal([]byte(token), []byte(r.config.AuthToken)) {
			writeError(w, http.StatusUnauthorized, "RECALL_CREDENTIAL_REQUIRED")
			return
		}
		settings := r.runtimeSettings()
		for _, item := range settings.PeerMonitor.Credentials {
			peerKey, err := r.credential(item.TokenFile)
			if err == nil && hmac.Equal([]byte(token), []byte(peerKey)) {
				writeError(w, http.StatusUnauthorized, "RECALL_CREDENTIAL_REQUIRED")
				return
			}
		}
		for _, item := range settings.Recall.Credentials {
			expected, err := r.credential(item.TokenFile)
			if err != nil || expected == "" || !hmac.Equal([]byte(token), []byte(expected)) {
				continue
			}
			response := &credentialAccessWriter{ResponseWriter: w}
			w = response
			defer func() { r.accessLog.add(item.ID, scope, max(response.status, http.StatusOK), started) }()
			if !item.ValidAt(time.Now()) {
				writeError(w, http.StatusUnauthorized, "RECALL_CREDENTIAL_REQUIRED")
				return
			}
			if !slices.Contains(item.Scopes, scope) {
				writeError(w, http.StatusForbidden, "RECALL_SCOPE_REQUIRED")
				return
			}
			if q.Header.Get("X-Recall-Authority") != r.store.Authority.ID ||
				q.Header.Get("X-Recall-Epoch") != fmt.Sprint(r.store.Authority.Epoch) {
				writeError(w, http.StatusConflict, ErrAuthorityChanged.Error())
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			if scope == ScopeTasksQuery {
				q = q.WithContext(context.WithValue(q.Context(), taskCredentialKey{}, taskRequester(item.ID, token)))
			}
			if len(item.EntryScopes) > 0 || len(item.EntryKinds) > 0 {
				access := entryAccess{scopes: item.EntryScopes, kinds: item.EntryKinds}
				q = q.WithContext(context.WithValue(q.Context(), entryAccessKey{}, access))
			}
			handler(w, q, item.ID)
			return
		}
		writeError(w, http.StatusUnauthorized, "RECALL_CREDENTIAL_REQUIRED")
	}
}

func decodeRequest(w http.ResponseWriter, q *http.Request, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, q.Body, maxEntryBytes+4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeError(w, http.StatusBadRequest, "RECALL_INVALID_ARGUMENTS")
		return false
	}
	return true
}

func writeResponse(w http.ResponseWriter, result Response, err error) {
	switch {
	case errors.Is(err, errScopeRequired):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, ErrTaskDirectoryUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, ErrStorageQuota):
		writeError(w, http.StatusInsufficientStorage, err.Error())
	case errors.Is(err, ErrTaskDirectoryCursor):
		writeError(w, http.StatusGone, err.Error())
	case errors.Is(err, ErrInvalidTaskQuery):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrPrivateKeyUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, ErrEntryNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrRevisionConflict), errors.Is(err, ErrRequestConflict), errors.Is(err, ErrAuthorityFrozen):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		writeError(w, http.StatusBadRequest, "RECALL_REQUEST_FAILED")
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code})
}
