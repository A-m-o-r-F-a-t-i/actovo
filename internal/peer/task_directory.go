package peer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

const (
	directoryConcurrency = 4
	directorySourcePage  = "100"
	maxDirectoryCursors  = 128
)

var ErrDirectoryCursor = errors.New("task directory cursor is unavailable")

type directorySource struct {
	coverage wire.DirectoryCoverage
	rows     []wire.Task
	snapshot string
	cursor   string
	started  bool
	cacheKey string
}

type DirectoryCache interface {
	Read(context.Context, string, string, string, string, time.Time) ([]wire.Task, time.Time, error)
	Store(context.Context, string, string, string, time.Time, []wire.Task, bool) error
	Revoke(context.Context, string, string) error
	CanContinue(context.Context, string, string, time.Time) (bool, error)
}

type DirectoryAccess struct {
	Cache       DirectoryCache
	Retention   time.Duration
	Requester   string
	Sources     []string
	Selection   []string
	Concurrency int
	TTL         time.Duration
}

const LocalTaskSource = "self"

type directorySnapshot struct {
	access        DirectoryAccess
	queryID       string
	started       time.Time
	network       bool
	peers         []config.PeerEndpoint
	sources       []directorySource
	query, status string
	expires       time.Time
}

func (s *Service) BrowseTasks(ctx context.Context, query, status, cursor string, limit int) (wire.DirectoryPage, error) {
	return s.BrowseTaskSources(ctx, DirectoryAccess{}, query, status, cursor, limit)
}

func (s *Service) BrowseTaskSources(ctx context.Context, access DirectoryAccess, query, status, cursor string, limit int) (wire.DirectoryPage, error) {
	now := time.Now()
	settings := s.currentSettings()
	peers := s.Peers()
	if access.Requester != "" {
		peers = slices.DeleteFunc(slices.Clone(settings.Peers), func(endpoint config.PeerEndpoint) bool {
			return !slices.Contains(access.Sources, endpoint.ID) || endpoint.ID == LocalTaskSource
		})
	}
	if access.TTL <= 0 {
		access.TTL = taskSnapshotTTL
	}
	if access.Concurrency <= 0 {
		access.Concurrency = directoryConcurrency
	}
	state := directorySnapshot{access: access, peers: peers, query: strings.TrimSpace(query), status: status, expires: now.Add(access.TTL), started: now, network: settings.Enabled}
	if cursor != "" {
		s.mu.Lock()
		previous, found := s.directory[cursor]
		s.mu.Unlock()
		if !found || now.After(previous.expires) || !slices.Equal(peers, previous.peers) ||
			previous.network != settings.Enabled || previous.access.Retention != access.Retention || previous.access.Requester != access.Requester || !slices.Equal(previous.access.Sources, access.Sources) {
			return wire.DirectoryPage{}, ErrDirectoryCursor
		}
		if access.Cache != nil {
			for _, source := range previous.sources {
				if source.coverage.SourceID == "" {
					continue
				}
				index := slices.IndexFunc(peers, func(endpoint config.PeerEndpoint) bool { return endpoint.ID == source.coverage.SourceID })
				if index < 0 || s.directorySourceKey(peers[index]) != source.cacheKey {
					return wire.DirectoryPage{}, ErrDirectoryCursor
				}
				ok, err := access.Cache.CanContinue(ctx, access.Requester, source.cacheKey, previous.started)
				if err != nil || !ok {
					return wire.DirectoryPage{}, ErrDirectoryCursor
				}
			}
		}
		state = previous
		state.sources = slices.Clone(previous.sources)
	} else {
		localName := s.identity.DisplayName
		if localName == "" {
			localName = "This device"
		}
		var err error
		state.queryID, err = randomSnapshotID()
		if err != nil {
			return wire.DirectoryPage{}, err
		}
		if access.Requester == "" || slices.Contains(access.Sources, LocalTaskSource) && directorySelected(access, LocalTaskSource) {
			state.sources = append(state.sources, directorySource{coverage: wire.DirectoryCoverage{SourceName: localName}})
		}
		for _, endpoint := range peers {
			if !directorySelected(access, endpoint.ID) {
				continue
			}
			name := endpoint.DisplayName
			if name == "" {
				name = endpoint.ID
			}
			source := directorySource{coverage: wire.DirectoryCoverage{SourceID: endpoint.ID, SourceName: name}}
			if access.Cache != nil {
				source.cacheKey = s.directorySourceKey(endpoint)
			}
			state.sources = append(state.sources, source)
		}
	}

	page := wire.DirectoryPage{QueryRevision: state.queryID, Tasks: make([]wire.DirectoryTask, 0, limit), Coverage: make([]wire.DirectoryCoverage, 0, len(state.sources))}
	for len(page.Tasks) < limit {
		s.loadDirectorySources(ctx, &state)
		if err := ctx.Err(); err != nil {
			return wire.DirectoryPage{}, err
		}
		next := -1
		for index, source := range state.sources {
			if len(source.rows) == 0 {
				continue
			}
			if next < 0 || directoryTaskBefore(source, state.sources[next]) {
				next = index
			}
		}
		if next < 0 {
			break
		}
		source := &state.sources[next]
		task := wire.DirectoryTask{Task: source.rows[0], SourceID: source.coverage.SourceID, SourceName: source.coverage.SourceName}
		if source.coverage.State == "cached" {
			task.Freshness = "cached"
		}
		page.Tasks = append(page.Tasks, task)
		source.rows = source.rows[1:]
	}
	hasMore := false
	for _, source := range state.sources {
		page.Coverage = append(page.Coverage, source.coverage)
		hasMore = hasMore || len(source.rows) > 0 || source.cursor != ""
	}
	if hasMore {
		var err error
		page.NextCursor, err = randomSnapshotID()
		if err != nil {
			return wire.DirectoryPage{}, err
		}
		s.mu.Lock()
		var oldest string
		for key, snapshot := range s.directory {
			if now.After(snapshot.expires) {
				delete(s.directory, key)
			} else if oldest == "" || snapshot.expires.Before(s.directory[oldest].expires) {
				oldest = key
			}
		}
		if len(s.directory) >= maxDirectoryCursors {
			delete(s.directory, oldest)
		}
		s.directory[page.NextCursor] = state
		s.mu.Unlock()
	}
	return page, nil
}

func (s *Service) directorySourceKey(endpoint config.PeerEndpoint) string {
	token, err := s.Credential(endpoint.TokenFile)
	if err != nil || token == "" {
		return ""
	}
	identity := sha256.Sum256([]byte(endpoint.ID + "\x00" + endpoint.URL + "\x00" + endpoint.Fingerprint + "\x00" + token))
	return hex.EncodeToString(identity[:])
}

func directorySelected(access DirectoryAccess, id string) bool {
	return len(access.Selection) == 0 || slices.Contains(access.Selection, id)
}

func directoryTaskBefore(left, right directorySource) bool {
	a, b := left.rows[0], right.rows[0]
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	if left.coverage.SourceID != right.coverage.SourceID {
		return left.coverage.SourceID < right.coverage.SourceID
	}
	return a.TaskID < b.TaskID
}

func (s *Service) loadDirectorySources(ctx context.Context, state *directorySnapshot) {
	var group sync.WaitGroup
	var slots chan struct{}
	for index := range state.sources {
		source := &state.sources[index]
		if len(source.rows) > 0 || source.started && source.cursor == "" {
			continue
		}
		if slots == nil {
			slots = make(chan struct{}, state.access.Concurrency)
		}
		group.Go(func() {
			select {
			case <-ctx.Done():
				return
			case slots <- struct{}{}:
			}
			defer func() { <-slots }()
			s.loadDirectorySource(ctx, source, state)
		})
	}
	group.Wait()
}

func (s *Service) loadDirectorySource(ctx context.Context, source *directorySource, state *directorySnapshot) {
	query, status := state.query, state.status
	var page wire.TaskPage
	var err error
	if source.coverage.SourceID == "" {
		rows, loadErr := s.provider.PeerTasks(ctx)
		err = loadErr
		lowerQuery := strings.ToLower(query)
		for _, task := range rows {
			if (status == "" || task.Status == status) && strings.Contains(strings.ToLower(task.Title), lowerQuery) {
				task.DeviceID = s.identity.DeviceID
				page.Tasks = append(page.Tasks, task)
			}
		}
	} else {
		params := url.Values{"limit": {directorySourcePage}, "query": {query}, "status": {status}}
		if source.cursor != "" {
			params.Set("snapshot", source.snapshot)
			params.Set("cursor", source.cursor)
		}
		if state.network {
			page, err = s.FetchTasks(ctx, source.coverage.SourceID, params)
		} else {
			err = errors.New("peer connection disabled")
		}
		if err == nil && page.NextCursor != "" && (page.NextCursor == source.cursor || len(page.Tasks) == 0) {
			err = ErrDirectoryCursor
		}
	}
	first := !source.started
	source.started = true
	if err != nil {
		source.coverage.State = "unavailable"
		switch {
		case errors.Is(err, responseStatusError(http.StatusUnauthorized)), errors.Is(err, responseStatusError(http.StatusForbidden)):
			source.coverage.State = "denied"
		case source.cursor != "":
			source.coverage.State = "partial"
		}
		source.cursor = ""
		if cache := state.access.Cache; cache != nil && source.cacheKey != "" {
			if source.coverage.State == "denied" {
				if err := cache.Revoke(ctx, state.access.Requester, source.cacheKey); err != nil {
					slog.Warn("remove revoked task directory entries", "peer", source.coverage.SourceID)
				}
			} else if first && state.access.Retention > 0 {
				rows, fetchedAt, readErr := cache.Read(ctx, state.access.Requester, source.cacheKey, query, status, state.started.Add(-state.access.Retention))
				if readErr == nil && len(rows) != 0 {
					source.rows = rows
					source.coverage.State, source.coverage.FetchedAt = "cached", fetchedAt
				}
			}
		}
		return
	}
	source.rows, source.snapshot, source.cursor = page.Tasks, page.Snapshot, page.NextCursor
	source.coverage.FetchedAt = time.Now().UTC()
	source.coverage.State = "completed"
	if cache := state.access.Cache; cache != nil && source.cacheKey != "" && state.access.Retention > 0 {
		complete := query == "" && status == "" && page.NextCursor == ""
		if err := cache.Store(ctx, state.access.Requester, source.cacheKey, state.queryID, state.started, page.Tasks, complete); err != nil {
			slog.Warn("index task directory entries", "peer", source.coverage.SourceID)
		}
	}
	if source.cursor != "" {
		source.coverage.State = "partial"
	}
}
