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
)

const (
	ScopeTasksQuery   = "recall.tasks.query"
	ScopeTasksRefresh = "recall.tasks.refresh"
)

var (
	ErrTaskDirectoryUnavailable = errors.New("RECALL_TASK_DIRECTORY_UNAVAILABLE")
	ErrTaskDirectoryCursor      = errors.New("RECALL_TASK_CURSOR_UNAVAILABLE")
	ErrInvalidTaskQuery         = errors.New("RECALL_INVALID_TASK_QUERY")
	errTaskScope                = errors.New("RECALL_SCOPE_REQUIRED")
)

type TaskQuery struct {
	Query     string   `json:"query,omitempty"`
	DeviceIDs []string `json:"device_ids,omitempty"`
	Status    string   `json:"status,omitempty"`
	Cursor    string   `json:"cursor,omitempty"`
	Limit     int      `json:"limit,omitempty"`
	Refresh   bool     `json:"refresh,omitempty"`
}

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
	settings := r.runtimeSettings().Recall
	if !settings.TaskDirectory.Enabled || r.taskDirectory == nil {
		return Response{}, ErrTaskDirectoryUnavailable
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
			return Response{}, errTaskScope
		}
		credential := settings.Credentials[index]
		secret, err := r.credential(credential.TokenFile)
		if err != nil || secret == "" {
			return Response{}, errTaskScope
		}
		identity := sha256.Sum256([]byte(subject + "\x00" + secret))
		requester = "client:" + hex.EncodeToString(identity[:])
		if query.Refresh && !slices.Contains(credential.Scopes, ScopeTasksRefresh) {
			return Response{}, errTaskScope
		}
		sources = slices.DeleteFunc(sources, func(id string) bool { return !slices.Contains(credential.TaskSources, id) })
	}
	slices.Sort(sources)
	sources = slices.Compact(sources)
	retention := time.Duration(policy.IndexRetentionDays) * 24 * time.Hour
	cache := taskDirectoryCache{db: r.store.db, retention: retention}
	limit := query.Limit
	if limit == 0 {
		limit = policy.PageSize
	}
	result, err := r.taskDirectory.BrowseTaskSources(ctx, peer.DirectoryAccess{
		Requester: requester, Sources: sources, Selection: query.DeviceIDs,
		Concurrency: policy.SourceConcurrency, TTL: time.Duration(policy.QueryTTLSeconds) * time.Second,
		Cache: cache, Retention: retention,
	}, query.Query, query.Status, query.Cursor, limit)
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
		if result.Coverage[index].SourceID == "" {
			result.Coverage[index].SourceID = peer.LocalTaskSource
		}
	}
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
