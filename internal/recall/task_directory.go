package recall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/peer"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

const (
	ScopeTasksQuery   = "recall.tasks.query"
	ScopeTasksRefresh = "recall.tasks.refresh"
)

var (
	ErrTaskDirectoryUnavailable = errors.New("RECALL_TASK_DIRECTORY_UNAVAILABLE")
	ErrTaskDirectoryCursor      = errors.New("RECALL_TASK_CURSOR_UNAVAILABLE")
	ErrInvalidTaskQuery         = errors.New("RECALL_INVALID_TASK_QUERY")
)

type TaskQuery struct {
	Query     string   `json:"query,omitempty"`
	DeviceIDs []string `json:"device_ids,omitempty"`
	Status    string   `json:"status,omitempty"`
	Cursor    string   `json:"cursor,omitempty"`
	Limit     int      `json:"limit,omitempty"`
	Refresh   bool     `json:"refresh,omitempty"`
}

type taskCredentialKey struct{}

func (r *Router) SetTaskDirectory(directory *peer.Service) {
	r.taskDirectory = directory
}

func (r *Router) QueryTasks(ctx context.Context, subject string, query TaskQuery) (Response, error) {
	if query.Limit < 0 || query.Limit > 100 || query.Cursor != "" &&
		(query.Query != "" || query.Status != "" || query.DeviceIDs != nil || query.Refresh) {
		return Response{}, ErrInvalidTaskQuery
	}
	if r.store == nil {
		var result Response
		err := r.remote(ctx, http.MethodPost, "/task-queries", nil, query, "", &result)
		return result, err
	}
	access, pageSize, err := r.taskDirectoryAccess(ctx, subject, query.Refresh)
	if err != nil {
		return Response{}, err
	}
	access.Selection = query.DeviceIDs
	limit := query.Limit
	if limit == 0 {
		limit = pageSize
	}
	if limit == 0 {
		limit = config.DefaultRecallTaskPageSize
	}
	result, err := r.taskDirectory.BrowseTaskSources(ctx, access, query.Query, query.Status, query.Cursor, limit)
	return r.taskDirectoryResponse(ctx, result, err)
}

func (r *Router) TaskCoverage(ctx context.Context, subject, queryID string) (Response, error) {
	if r.store == nil {
		var result Response
		err := r.remote(ctx, http.MethodGet, "/task-queries/"+url.PathEscape(queryID)+"/coverage", nil, nil, "", &result)
		return result, err
	}
	access, _, err := r.taskDirectoryAccess(ctx, subject, false)
	if err != nil {
		return Response{}, err
	}
	result, err := r.taskDirectory.TaskSourceCoverage(ctx, access, queryID)
	return r.taskDirectoryResponse(ctx, result, err)
}

func taskRequester(subject, token string) string {
	identity := sha256.Sum256([]byte(subject + "\x00" + token))
	return "client:" + hex.EncodeToString(identity[:])
}

func (r *Router) taskDirectoryAccess(ctx context.Context, subject string, refresh bool) (peer.DirectoryAccess, int, error) {
	settings := r.runtimeSettings().Recall
	if !settings.TaskDirectory.Enabled || r.taskDirectory == nil {
		return peer.DirectoryAccess{}, 0, ErrTaskDirectoryUnavailable
	}
	policy := settings.TaskDirectory
	sources := slices.Clone(policy.Sources)
	if len(sources) == 0 {
		sources = []string{peer.LocalTaskSource}
	}
	requester := "local-management"
	if subject != "" {
		index := slices.IndexFunc(settings.Credentials, func(credential config.RecallCredential) bool { return credential.ID == subject })
		if index < 0 {
			return peer.DirectoryAccess{}, 0, errScopeRequired
		}
		credential := settings.Credentials[index]
		secret, err := r.credential(credential.TokenFile)
		requester = taskRequester(subject, secret)
		if err != nil || secret == "" || ctx.Value(taskCredentialKey{}) != requester || !slices.Contains(credential.Scopes, ScopeTasksQuery) ||
			!credential.ValidAt(time.Now()) ||
			refresh && !slices.Contains(credential.Scopes, ScopeTasksRefresh) {
			return peer.DirectoryAccess{}, 0, errScopeRequired
		}
		sources = slices.DeleteFunc(sources, func(id string) bool { return !slices.Contains(credential.TaskSources, id) })
	}
	slices.Sort(sources)
	sources = slices.Compact(sources)
	retention := time.Duration(policy.IndexRetentionDays) * 24 * time.Hour
	return peer.DirectoryAccess{
		Requester: requester, Sources: sources,
		Concurrency: policy.SourceConcurrency, TTL: time.Duration(policy.QueryTTLSeconds) * time.Second,
		Cache: taskDirectoryCache{db: r.store.db, retention: retention}, Retention: retention,
	}, policy.PageSize, nil
}

func (r *Router) taskDirectoryResponse(ctx context.Context, result wire.DirectoryPage, err error) (Response, error) {
	if errors.Is(err, peer.ErrDirectoryCursor) {
		return Response{}, ErrTaskDirectoryCursor
	}
	if err != nil {
		return Response{}, err
	}
	for index := range result.Tasks {
		if result.Tasks[index].SourceID == "" {
			result.Tasks[index].SourceID = peer.LocalTaskSource
		}
	}
	for index := range result.Coverage {
		item := &result.Coverage[index]
		if item.SourceID == "" {
			item.SourceID = peer.LocalTaskSource
		}
		switch item.State {
		case "completed":
			result.CoverageTotals.Completed++
		case "denied":
			result.CoverageTotals.Denied++
			item.Reason, item.NextStep = "credential_denied", "check_source_permission"
		case "partial":
			result.CoverageTotals.Partial++
		case "cached":
			result.CoverageTotals.Cached++
			result.CoverageTotals.Unavailable++
			item.Reason, item.NextStep = "using_last_available_page", "query_when_source_is_online"
		case "unavailable":
			result.CoverageTotals.Unavailable++
			item.Reason, item.NextStep = "source_unavailable", "query_when_source_is_online"
		}
	}
	result.CoverageTotals.Requested = len(result.Coverage)
	status, err := r.Status(ctx)
	status.TaskDirectory = &result
	return status, err
}

func ParseTaskQuery(params url.Values) (TaskQuery, error) {
	result := TaskQuery{Query: params.Get("query"), Status: params.Get("status"), Cursor: params.Get("cursor"), DeviceIDs: params["device"]}
	if result.Cursor != "" && (params.Has("query") || params.Has("status") || params.Has("device")) {
		return TaskQuery{}, ErrInvalidTaskQuery
	}
	if params.Has("limit") {
		limit, err := strconv.Atoi(params.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return TaskQuery{}, ErrInvalidTaskQuery
		}
		result.Limit = limit
	}
	return result, nil
}

func (r *Router) runtimeSettings() config.Config {
	if !r.reloadSettings {
		return r.config
	}
	file, err := (config.FileService{Path: r.config.SettingsFile}).Load()
	if err != nil {
		return config.Config{}
	}
	active := r.config
	active.Recall = file.Recall
	active.PeerMonitor = file.PeerMonitor
	return active
}
