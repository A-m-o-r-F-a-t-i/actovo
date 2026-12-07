package peer

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

const taskSnapshotTTL = 30 * time.Second
const maxPeerRequestBytes = 24 << 10

type Provider interface {
	PeerTasks(context.Context) ([]wire.Task, error)
	PeerConversation(context.Context, string) (wire.Conversation, error)
	PeerConversationCalls(context.Context, string, uint64) (wire.ConversationCalls, error)
	PeerInsertionEligible(context.Context, string) (bool, error)
	PeerInsert(context.Context, string, string, wire.Insertion) (wire.InsertionReceipt, error)
	PeerInsertionStatus(context.Context, string, string, string, string) (wire.InsertionReceipt, error)
}

type Service struct {
	settings          config.PeerMonitorSettings
	identity          wire.Identity
	private           ed25519.PrivateKey
	settingsDirectory string
	settingsFile      string
	mcpToken          string
	provider          Provider
	mu                sync.Mutex
	snapshots         map[string]taskSnapshot
	directory         map[string]directorySnapshot
	directoryCoverage map[string]directorySnapshot
}

type taskSnapshot struct {
	rows                   []wire.Task
	subject, query, status string
	expires                time.Time
}

type authorizationKey struct{}

type authorization struct {
	credential  config.PeerCredential
	fingerprint [32]byte
}

func AllowsWorkspace(ctx context.Context, workspaceID string) bool {
	access, _ := ctx.Value(authorizationKey{}).(authorization)
	ids := access.credential.WorkspaceIDs
	return len(ids) == 0 || workspaceID != "" && slices.Contains(ids, workspaceID)
}

func New(ctx context.Context, cfg config.Config, provider Provider) (*Service, error) {
	s := &Service{
		settings: cfg.PeerMonitor, settingsDirectory: filepath.Dir(cfg.SettingsFile), settingsFile: cfg.SettingsFile,
		identity: wire.Identity{Platform: runtime.GOOS, Architecture: runtime.GOARCH, ProtocolVersion: wire.Version},
		mcpToken: cfg.AuthToken, provider: provider, snapshots: make(map[string]taskSnapshot), directory: make(map[string]directorySnapshot),
		directoryCoverage: make(map[string]directorySnapshot),
	}
	if _, err := os.Stat(s.settingsFile); errors.Is(err, os.ErrNotExist) {
		s.settingsFile = ""
	}
	if !s.settings.Enabled && s.settingsFile == "" {
		return s, nil
	}
	keyFile := filepath.Join(cfg.AgentDockHome, "peer", "identity.key")
	release, err := filelock.Acquire(ctx, keyFile+".lock")
	if err != nil {
		return nil, err
	}
	defer release()
	raw, err := os.ReadFile(keyFile)
	if errors.Is(err, os.ErrNotExist) {
		_, generated, generateErr := ed25519.GenerateKey(nil)
		if generateErr != nil {
			return nil, generateErr
		}
		raw = generated
		err = atomicfile.Write(keyFile, raw, 0600)
	}
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid ACTOVO peer identity key")
	}
	s.private = ed25519.PrivateKey(raw)
	public := s.private.Public().(ed25519.PublicKey)
	fingerprint := sha256.Sum256(public)
	name := strings.TrimSpace(s.settings.DisplayName)
	if name == "" {
		name, _ = os.Hostname()
	}
	s.identity.DeviceID = hex.EncodeToString(fingerprint[:])
	s.identity.PublicKey = base64.StdEncoding.EncodeToString(public)
	s.identity.DisplayName = name
	return s, nil
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/peer/v1/identity", s.protected(wire.ScopeMonitor, func(w http.ResponseWriter, _ *http.Request, _ string) {
		write(w, s.identity)
	}))
	mux.HandleFunc("GET /api/peer/v1/summary", s.protected(wire.ScopeMonitor, s.summary))
	mux.HandleFunc("GET /api/peer/v1/devices/self/tasks", s.protected(wire.ScopeMonitor, s.tasks))
	mux.HandleFunc("GET /api/peer/v1/conversations/{id}", s.protected(wire.ScopeDetail, s.conversation))
	mux.HandleFunc("GET /api/peer/v1/conversations/{id}/calls", s.protected(wire.ScopeDetail, s.calls))
	mux.HandleFunc("POST /api/peer/v1/tasks/{id}/insertions", s.protected(wire.ScopeInsert, s.insert))
	mux.HandleFunc("GET /api/peer/v1/tasks/{id}/insertions", s.protected(wire.ScopeInsert, s.insertionStatus))
	mux.HandleFunc("GET /api/peer/v1/stream", s.protected(wire.ScopeDetail, s.stream))
}

func (s *Service) Credential(filename string) (string, error) {
	if !filepath.IsAbs(filename) {
		filename = filepath.Join(s.settingsDirectory, filename)
	}
	secret, err := os.ReadFile(filename)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(secret)), nil
}

func (s *Service) protected(scope string, action func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		access, status := s.authorize(r, scope)
		if status != http.StatusOK {
			http.Error(w, http.StatusText(status), status)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		action(w, r.WithContext(context.WithValue(r.Context(), authorizationKey{}, access)), access.credential.ID)
	}
}

func (s *Service) authorize(r *http.Request, scope string) (authorization, int) {
	settings := s.currentSettings()
	if !settings.Enabled {
		return authorization{}, http.StatusNotFound
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if r.TLS == nil && !net.ParseIP(host).IsLoopback() {
		return authorization{}, http.StatusForbidden
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || s.mcpToken != "" && hmac.Equal([]byte(token), []byte(s.mcpToken)) {
		return authorization{}, http.StatusUnauthorized
	}
	for _, credential := range settings.Credentials {
		key, err := s.Credential(credential.TokenFile)
		if err != nil || key == "" || !hmac.Equal([]byte(token), []byte(key)) {
			continue
		}
		if !slices.Contains(credential.Scopes, scope) {
			return authorization{}, http.StatusForbidden
		}
		encoded, _ := json.Marshal(credential)
		fingerprint := sha256.Sum256(append(append(encoded, 0), key...))
		return authorization{credential: credential, fingerprint: fingerprint}, http.StatusOK
	}
	return authorization{}, http.StatusUnauthorized
}

func (s *Service) summary(w http.ResponseWriter, r *http.Request, _ string) {
	rows, err := s.provider.PeerTasks(r.Context())
	if err != nil {
		http.Error(w, "Task summary unavailable", http.StatusServiceUnavailable)
		return
	}
	result := wire.Summary{Identity: s.identity, CoreVersion: buildinfo.Version, UpdatedAt: time.Now().UTC()}
	for _, task := range rows {
		if !AllowsWorkspace(r.Context(), task.WorkspaceID) {
			continue
		}
		result.TaskCount++
		if task.Status == "active" {
			result.ActiveCount++
		}
	}
	write(w, result)
}

func (s *Service) tasks(w http.ResponseWriter, r *http.Request, _ string) {
	access, _ := r.Context().Value(authorizationKey{}).(authorization)
	subject := hex.EncodeToString(access.fingerprint[:])
	params := r.URL.Query()
	limit := 50
	if value := params.Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 100 {
			http.Error(w, "Invalid page limit", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	id, cursor := params.Get("snapshot"), params.Get("cursor")
	query, status := params.Get("query"), params.Get("status")
	offset := 0
	var rows []wire.Task
	now := time.Now()
	if cursor != "" || id != "" {
		s.mu.Lock()
		page, exists := s.snapshots[id]
		s.mu.Unlock()
		var ok bool
		offset, ok = s.readPageCursor(id, cursor)
		if !exists || !ok || now.After(page.expires) || page.subject != subject || page.query != query || page.status != status || offset > len(page.rows) {
			http.Error(w, "Peer task snapshot unavailable", http.StatusGone)
			return
		}
		rows = page.rows
	} else {
		tasks, err := s.provider.PeerTasks(r.Context())
		if err != nil {
			http.Error(w, "Task directory unavailable", http.StatusServiceUnavailable)
			return
		}
		rows = s.filterTasks(r.Context(), tasks, query, status)
		if len(rows) > limit {
			id, err = randomSnapshotID()
			if err != nil {
				http.Error(w, "Task directory unavailable", http.StatusServiceUnavailable)
				return
			}
			s.mu.Lock()
			for key, item := range s.snapshots {
				if now.After(item.expires) {
					delete(s.snapshots, key)
				}
			}
			if len(s.snapshots) >= maxDirectoryCursors {
				var oldest string
				for key, item := range s.snapshots {
					if oldest == "" || item.expires.Before(s.snapshots[oldest].expires) {
						oldest = key
					}
				}
				delete(s.snapshots, oldest)
			}
			s.snapshots[id] = taskSnapshot{rows: rows, subject: subject, query: query, status: status, expires: now.Add(taskSnapshotTTL)}
			s.mu.Unlock()
		}
	}
	end := min(offset+limit, len(rows))
	result := wire.TaskPage{Tasks: rows[offset:end], Snapshot: id, Platform: s.identity.Platform}
	if end < len(rows) {
		result.NextCursor = s.pageCursor(id, end)
	}
	write(w, result)
}

func (s *Service) filterTasks(ctx context.Context, tasks []wire.Task, query, status string) []wire.Task {
	rows := make([]wire.Task, 0, len(tasks))
	query = strings.ToLower(query)
	for _, task := range tasks {
		if !AllowsWorkspace(ctx, task.WorkspaceID) || status != "" && status != task.Status {
			continue
		}
		if !strings.Contains(strings.ToLower(task.Title), query) && !strings.Contains(strings.ToLower(task.Project), query) {
			continue
		}
		task.DeviceID = s.identity.DeviceID
		rows = append(rows, task)
	}
	return rows
}

func (s *Service) pageCursor(id string, offset int) string {
	payload := strconv.Itoa(offset)
	signature := hmac.New(sha256.New, s.private.Seed())
	_, _ = io.WriteString(signature, id+":"+payload)
	return payload + "." + hex.EncodeToString(signature.Sum(nil))
}

func (s *Service) readPageCursor(id, cursor string) (int, bool) {
	position, _, found := strings.Cut(cursor, ".")
	offset, err := strconv.Atoi(position)
	return offset, id != "" && found && err == nil && offset >= 0 && hmac.Equal([]byte(cursor), []byte(s.pageCursor(id, offset)))
}

func randomSnapshotID() (string, error) {
	var id [16]byte
	_, err := rand.Read(id[:])
	return hex.EncodeToString(id[:]), err
}

func (s *Service) conversation(w http.ResponseWriter, r *http.Request, _ string) {
	view, err := s.provider.PeerConversation(r.Context(), r.PathValue("id"))
	if err != nil || !AllowsWorkspace(r.Context(), view.WorkspaceID) {
		http.Error(w, "Conversation unavailable", http.StatusNotFound)
		return
	}
	access, _ := r.Context().Value(authorizationKey{}).(authorization)
	view.DeviceID = s.identity.DeviceID
	view.CanCheckInsertion = slices.Contains(access.credential.Scopes, wire.ScopeInsert)
	if view.CanCheckInsertion && view.TaskID != "" && view.ThreadID != "" {
		view.CanInsert, _ = s.provider.PeerInsertionEligible(r.Context(), view.ID)
	}
	write(w, view)
}

func (s *Service) calls(w http.ResponseWriter, r *http.Request, _ string) {
	var before uint64
	if value := r.URL.Query().Get("before"); value != "" {
		var err error
		before, err = strconv.ParseUint(value, 10, 64)
		if err != nil {
			http.Error(w, "Invalid conversation cursor", http.StatusBadRequest)
			return
		}
	}
	view, err := s.provider.PeerConversation(r.Context(), r.PathValue("id"))
	if err != nil || !AllowsWorkspace(r.Context(), view.WorkspaceID) {
		http.Error(w, "Conversation calls unavailable", http.StatusNotFound)
		return
	}
	result, err := s.provider.PeerConversationCalls(r.Context(), r.PathValue("id"), before)
	if err != nil {
		http.Error(w, "Conversation calls unavailable", http.StatusNotFound)
		return
	}
	write(w, result)
}

func (s *Service) insert(w http.ResponseWriter, r *http.Request, subject string) {
	var request wire.Insertion
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPeerRequestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		request.SubmissionID == "" || len(request.SubmissionID) > 80 || request.ConversationID == "" ||
		request.ThreadID == "" || strings.TrimSpace(request.Text) == "" {
		http.Error(w, "Invalid insertion request", http.StatusBadRequest)
		return
	}
	if request.TargetDeviceID != "" && request.TargetDeviceID != s.identity.DeviceID {
		http.Error(w, "The target device changed", http.StatusConflict)
		return
	}
	view, err := s.provider.PeerConversation(r.Context(), request.ConversationID)
	if err != nil || !AllowsWorkspace(r.Context(), view.WorkspaceID) {
		http.Error(w, "Conversation unavailable", http.StatusNotFound)
		return
	}
	result, err := s.provider.PeerInsert(r.Context(), subject, r.PathValue("id"), request)
	if err != nil {
		http.Error(w, "The target rejected the insertion", http.StatusConflict)
		return
	}
	write(w, result)
}

func (s *Service) insertionStatus(w http.ResponseWriter, r *http.Request, subject string) {
	params := r.URL.Query()
	if device := params.Get("target_device_id"); device != "" && device != s.identity.DeviceID {
		http.Error(w, "The target device changed", http.StatusConflict)
		return
	}
	conversation, submission := params.Get("conversation_id"), params.Get("submission_id")
	if conversation == "" || submission == "" || len(submission) > 80 {
		http.Error(w, "Invalid insertion status request", http.StatusBadRequest)
		return
	}
	result, err := s.provider.PeerInsertionStatus(r.Context(), subject, r.PathValue("id"), conversation, submission)
	if err != nil {
		http.Error(w, "Insertion status unavailable", http.StatusNotFound)
		return
	}
	write(w, result)
}

func (s *Service) stream(w http.ResponseWriter, r *http.Request, _ string) {
	if r.URL.Query().Get("scope") != "conversation" || r.URL.Query().Get("id") == "" {
		http.Error(w, "A conversation scope is required", http.StatusBadRequest)
		return
	}
	id := r.URL.Query().Get("id")
	initial, err := s.provider.PeerConversation(r.Context(), id)
	if err != nil || !AllowsWorkspace(r.Context(), initial.WorkspaceID) {
		http.Error(w, "Conversation unavailable", http.StatusNotFound)
		return
	}
	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := r.Header.Get("Last-Event-ID")
	access, _ := r.Context().Value(authorizationKey{}).(authorization)
	view := initial
	for {
		version := strconv.FormatInt(view.UpdatedAt.UnixNano(), 10)
		if version != last {
			data, _ := json.Marshal(view)
			if _, err := fmt.Fprintf(w, "id: %s\nevent: conversation\ndata: %s\n\n", version, data); err != nil {
				return
			}
			last = version
			if err := controller.Flush(); err != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			current, status := s.authorize(r, wire.ScopeDetail)
			if status != http.StatusOK || current.fingerprint != access.fingerprint {
				return
			}
			view, err = s.provider.PeerConversation(r.Context(), id)
			if err != nil || !AllowsWorkspace(r.Context(), view.WorkspaceID) {
				return
			}
		}
	}
}

func write(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
