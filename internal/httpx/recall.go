package httpx

import (
	"errors"
	"net/http"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
)

func registerLocalRecallRoutes(mux *http.ServeMux, authority *recall.Router, cfg config.Config) {
	reply := func(w http.ResponseWriter, status any, err error) {
		switch {
		case errors.Is(err, recall.ErrDisabled):
			writeJSON(w, map[string]string{"connection": "disabled"})
		case errors.Is(err, recall.ErrEntryNotFound):
			writeRuntimeAPIError(w, http.StatusNotFound, err.Error(), "Recall entry unavailable")
		case errors.Is(err, recall.ErrRevisionConflict), errors.Is(err, recall.ErrRequestConflict):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "The Recall record changed")
		case errors.Is(err, recall.ErrInvalidTaskQuery):
			writeRuntimeAPIError(w, http.StatusBadRequest, err.Error(), "Use a cursor or query filters")
		case errors.Is(err, recall.ErrTaskDirectoryCursor):
			writeRuntimeAPIError(w, http.StatusGone, err.Error(), "Refresh the task directory")
		case errors.Is(err, recall.ErrTaskDirectoryUnavailable):
			writeRuntimeAPIError(w, http.StatusServiceUnavailable, err.Error(), "Recall task directory unavailable")
		case errors.Is(err, recall.ErrStorageQuota):
			writeRuntimeAPIError(w, http.StatusInsufficientStorage, err.Error(), "Recall storage limit reached")
		case errors.Is(err, recall.ErrHostRequired):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "This action requires the local Recall authority")
		case errors.Is(err, recall.ErrDraftNotFound):
			writeRuntimeAPIError(w, http.StatusNotFound, err.Error(), "The local draft was not found")
		case errors.Is(err, recall.ErrDraftConflict):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "The local draft changed")
		case errors.Is(err, recall.ErrDraftInvalid):
			writeRuntimeAPIError(w, http.StatusBadRequest, err.Error(), "The local draft is invalid")
		case errors.Is(err, recall.ErrDraftLimit):
			writeRuntimeAPIError(w, http.StatusInsufficientStorage, err.Error(), "The local draft store is full")
		case errors.Is(err, recall.ErrAuthorityChanged):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "Recall authority changed")
		case errors.Is(err, recall.ErrAuthorityFrozen):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "Recall authority is read-only after transfer")
		case err != nil:
			writeRuntimeAPIError(w, http.StatusBadGateway, "RECALL_HOST_UNAVAILABLE", "Recall authority unavailable")
		default:
			writeJSON(w, status)
		}
	}
	mux.HandleFunc("GET /v1/recall/tasks", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		input, err := recall.ParseTaskQuery(r.URL.Query())
		if err != nil {
			reply(w, recall.Response{}, err)
			return
		}
		status, err := authority.QueryTasks(r.Context(), "", input)
		reply(w, status, err)
	}))
	mux.HandleFunc("POST /v1/recall/task-queries", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		var input recall.TaskQuery
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		status, err := authority.QueryTasks(r.Context(), "", input)
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/task-queries/{queryID}/coverage", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		status, err := authority.TaskCoverage(r.Context(), "", r.PathValue("queryID"))
		reply(w, status, err)
	}))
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
		status, err := authority.LocalStatus(r.Context())
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/credentials", localControl(cfg, func(w http.ResponseWriter, _ *http.Request) {
		result, err := authority.LocalCredentials()
		reply(w, result, err)
	}))
	mux.HandleFunc("POST /v1/recall/credentials", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		var input recall.CredentialRequest
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		result, err := authority.ChangeLocalCredential(r.Context(), input)
		switch {
		case errors.Is(err, config.ErrSettingsConflict), errors.Is(err, recall.ErrCredentialExists):
			writeRuntimeAPIError(w, http.StatusConflict, "RECALL_CREDENTIAL_CONFLICT", "Refresh the credentials before applying this change")
		case errors.Is(err, recall.ErrCredentialInvalid):
			writeRuntimeAPIError(w, http.StatusBadRequest, err.Error(), "Check the credential ID, scopes and expiration")
		case errors.Is(err, recall.ErrCredentialMissing):
			writeRuntimeAPIError(w, http.StatusNotFound, err.Error(), "The Recall credential is unavailable")
		default:
			reply(w, result, err)
		}
	}))
	mux.HandleFunc("POST /v1/recall/maintain", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Action string `json:"action"`
		}
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		if input.Action != "snapshot" && input.Action != "reindex" {
			writeRuntimeAPIError(w, http.StatusBadRequest, "RECALL_INVALID_ARGUMENTS", "Choose snapshot or reindex")
			return
		}
		status, err := authority.LocalMaintain(r.Context(), input.Action)
		reply(w, status, err)
	}))
	mux.HandleFunc("POST /v1/recall/host-actions", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		if buildinfo.EmbeddedAndroid {
			writeRuntimeAPIError(w, http.StatusForbidden, "RECALL_HOST_REQUIRED", "Android is a Recall client")
			return
		}
		var input recall.HostActionRequest
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		result, err := authority.LocalHostAction(r.Context(), input)
		switch {
		case errors.Is(err, recall.ErrHostActionInvalid):
			writeRuntimeAPIError(w, http.StatusBadRequest, err.Error(), "Check the action, source path and backup details")
		case errors.Is(err, recall.ErrHostStoreActive):
			writeRuntimeAPIError(w, http.StatusConflict, err.Error(), "Select a device setup without an existing Recall store")
		case err != nil && !errors.Is(err, recall.ErrHostRequired) && !errors.Is(err, recall.ErrAuthorityChanged):
			writeRuntimeAPIError(w, http.StatusUnprocessableEntity, "RECALL_HOST_ACTION_FAILED", err.Error())
		default:
			reply(w, result, err)
		}
	}))
	mux.HandleFunc("GET /v1/recall/search", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		status, err := authority.LocalKnowledgeSearch(r.Context(), recall.SearchRequest{Query: query.Get("query"), Kind: query.Get("kind"), Scope: query.Get("scope"), IncludeSnippet: true})
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/entry", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		input, err := recall.ParseReadRequest(r.URL.Query())
		if err != nil {
			writeRuntimeAPIError(w, http.StatusBadRequest, "RECALL_INVALID_ARGUMENTS", err.Error())
			return
		}
		status, err := authority.LocalKnowledgeRead(r.Context(), input)
		reply(w, status, err)
	}))
	mux.HandleFunc("GET /v1/recall/drafts", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		drafts, err := authority.LocalDrafts(r.Context())
		reply(w, map[string]any{"drafts": drafts}, err)
	}))
	mux.HandleFunc("GET /v1/recall/drafts/{id}", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		draft, err := authority.LocalDraft(r.Context(), r.PathValue("id"))
		reply(w, map[string]any{"draft": draft}, err)
	}))
	mux.HandleFunc("POST /v1/recall/drafts", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		var input recall.SaveDraftRequest
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		draft, err := authority.SaveLocalDraft(r.Context(), input)
		reply(w, map[string]any{"draft": draft}, err)
	}))
	mux.HandleFunc("POST /v1/recall/drafts/{id}", localControl(cfg, func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Action           string `json:"action"`
			ExpectedRevision uint64 `json:"expected_local_revision"`
		}
		if !decodeExecutionBody(w, r, &input) {
			return
		}
		id := r.PathValue("id")
		switch input.Action {
		case "submit":
			draft, err := authority.SubmitLocalDraft(r.Context(), id, input.ExpectedRevision)
			reply(w, map[string]any{"draft": draft}, err)
		case "discard":
			err := authority.DiscardLocalDraft(r.Context(), id, input.ExpectedRevision)
			reply(w, map[string]bool{"ok": err == nil}, err)
		default:
			writeRuntimeAPIError(w, http.StatusBadRequest, "RECALL_DRAFT_INVALID", "Choose submit or discard")
		}
	}))
}
