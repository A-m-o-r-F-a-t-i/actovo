package peer

import (
	"context"
	"errors"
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
}

type directorySnapshot struct {
	peers         []config.PeerEndpoint
	sources       []directorySource
	query, status string
	expires       time.Time
}

func (s *Service) BrowseTasks(ctx context.Context, query, status, cursor string, limit int) (wire.DirectoryPage, error) {
	now := time.Now()
	peers := s.Peers()
	state := directorySnapshot{peers: peers, query: strings.TrimSpace(query), status: status, expires: now.Add(taskSnapshotTTL)}
	if cursor != "" {
		s.mu.Lock()
		previous, found := s.directory[cursor]
		s.mu.Unlock()
		if !found || now.After(previous.expires) || !slices.Equal(peers, previous.peers) {
			return wire.DirectoryPage{}, ErrDirectoryCursor
		}
		state = previous
		state.sources = slices.Clone(previous.sources)
	} else {
		localName := s.identity.DisplayName
		if localName == "" {
			localName = "This device"
		}
		state.sources = append(state.sources, directorySource{coverage: wire.DirectoryCoverage{SourceName: localName}})
		for _, endpoint := range peers {
			name := endpoint.DisplayName
			if name == "" {
				name = endpoint.ID
			}
			state.sources = append(state.sources, directorySource{coverage: wire.DirectoryCoverage{SourceID: endpoint.ID, SourceName: name}})
		}
	}

	page := wire.DirectoryPage{Tasks: make([]wire.DirectoryTask, 0, limit), Coverage: make([]wire.DirectoryCoverage, 0, len(state.sources))}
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
		page.Tasks = append(page.Tasks, wire.DirectoryTask{Task: source.rows[0], SourceID: source.coverage.SourceID, SourceName: source.coverage.SourceName})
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
			slots = make(chan struct{}, directoryConcurrency)
		}
		group.Go(func() {
			select {
			case <-ctx.Done():
				return
			case slots <- struct{}{}:
			}
			defer func() { <-slots }()
			s.loadDirectorySource(ctx, source, state.query, state.status)
		})
	}
	group.Wait()
}

func (s *Service) loadDirectorySource(ctx context.Context, source *directorySource, query, status string) {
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
		page, err = s.FetchTasks(ctx, source.coverage.SourceID, params)
		if err == nil && page.NextCursor != "" && (page.NextCursor == source.cursor || len(page.Tasks) == 0) {
			err = ErrDirectoryCursor
		}
	}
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
		return
	}
	source.rows, source.snapshot, source.cursor = page.Tasks, page.Snapshot, page.NextCursor
	source.coverage.FetchedAt = time.Now().UTC()
	source.coverage.State = "completed"
	if source.cursor != "" {
		source.coverage.State = "partial"
	}
}
