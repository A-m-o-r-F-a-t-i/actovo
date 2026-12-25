package recall

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
	"github.com/pelletier/go-toml/v2"
)

var ErrCredentialInvalid = errors.New("RECALL_CREDENTIAL_INVALID")
var ErrCredentialExists = errors.New("RECALL_CREDENTIAL_EXISTS")
var ErrCredentialMissing = errors.New("RECALL_CREDENTIAL_NOT_FOUND")

var recallCredentialID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var managedRecallCredential = regexp.MustCompile(`^recall-[0-9a-f]{32}\.key$`)

type CredentialDescriptor struct {
	ID          string   `json:"id"`
	Scopes      []string `json:"scopes"`
	TaskSources []string `json:"task_sources,omitempty"`
	EntryScopes []string `json:"entry_scopes,omitempty"`
	EntryKinds  []string `json:"entry_kinds,omitempty"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
}

type CredentialRequest struct {
	CredentialDescriptor
	Action           string `json:"action"`
	ExpectedRevision string `json:"expected_revision"`
}

type CredentialResponse struct {
	Revision    string                 `json:"revision"`
	Credentials []CredentialDescriptor `json:"credentials"`
	Token       string                 `json:"token,omitempty"`
	Recent      []CredentialAccess     `json:"recent_access,omitempty"`
}

type CredentialAccess struct {
	ID        string    `json:"credential_id"`
	Scope     string    `json:"scope"`
	Status    int       `json:"status"`
	ElapsedMS int64     `json:"elapsed_ms"`
	At        time.Time `json:"at"`
}

type credentialAccessLog struct {
	mu     sync.Mutex
	recent []CredentialAccess
}

func (l *credentialAccessLog) add(id, scope string, status int, started time.Time) {
	item := CredentialAccess{ID: id, Scope: scope, Status: status, At: started.UTC(), ElapsedMS: time.Since(started).Milliseconds()}
	l.mu.Lock()
	if len(l.recent) >= 64 {
		l.recent = slices.Delete(l.recent, 0, 1)
	}
	l.recent = append(l.recent, item)
	l.mu.Unlock()
	slog.Info("Recall credential access", "credential", item.ID, "scope", scope, "status", status, "elapsed_ms", item.ElapsedMS)
}

type credentialAccessWriter struct {
	http.ResponseWriter
	status int
}

func (w *credentialAccessWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func credentialsForDisplay(settings config.FileSettings, revision string) CredentialResponse {
	result := CredentialResponse{Revision: revision, Credentials: make([]CredentialDescriptor, 0, len(settings.Recall.Credentials))}
	for _, item := range settings.Recall.Credentials {
		result.Credentials = append(result.Credentials, CredentialDescriptor{ID: item.ID, Scopes: item.Scopes,
			TaskSources: item.TaskSources, EntryScopes: item.EntryScopes, EntryKinds: item.EntryKinds, ExpiresAt: item.ExpiresAt})
	}
	slices.SortFunc(result.Credentials, func(a, b CredentialDescriptor) int { return strings.Compare(a.ID, b.ID) })
	return result
}

func (r *Router) LocalCredentials() (CredentialResponse, error) {
	if r.store == nil {
		return CredentialResponse{}, ErrHostRequired
	}
	service := config.FileService{Path: r.config.SettingsFile}
	document, err := service.Document()
	if err != nil {
		return CredentialResponse{}, err
	}
	settings, err := service.DecodeDocument(document)
	result := credentialsForDisplay(settings, document.Revision)
	r.accessLog.mu.Lock()
	result.Recent = slices.Clone(r.accessLog.recent)
	r.accessLog.mu.Unlock()
	slices.Reverse(result.Recent)
	return result, err
}

func (r *Router) ChangeLocalCredential(ctx context.Context, input CredentialRequest) (CredentialResponse, error) {
	if r.store == nil {
		return CredentialResponse{}, ErrHostRequired
	}
	if !recallCredentialID.MatchString(input.ID) || input.ExpectedRevision == "" ||
		!slices.Contains([]string{"create", "rotate", "revoke"}, input.Action) {
		return CredentialResponse{}, ErrCredentialInvalid
	}
	service := config.FileService{Path: r.config.SettingsFile}
	document, err := service.Document()
	if err != nil {
		return CredentialResponse{}, err
	}
	if document.Revision != input.ExpectedRevision {
		return CredentialResponse{}, config.ErrSettingsConflict
	}
	settings, err := service.DecodeDocument(document)
	if err != nil {
		return CredentialResponse{}, err
	}
	items := settings.Recall.Credentials
	index := slices.IndexFunc(items, func(item config.RecallCredential) bool { return item.ID == input.ID })
	var credential config.RecallCredential
	if input.Action == "create" {
		if index >= 0 {
			return CredentialResponse{}, ErrCredentialExists
		}
		credential, err = newRecallCredential(input.CredentialDescriptor)
		if err != nil {
			return CredentialResponse{}, err
		}
	} else {
		if index < 0 {
			return CredentialResponse{}, ErrCredentialMissing
		}
		credential = items[index]
	}
	dir := filepath.Join(r.config.AgentDockHome, "recall-credentials")
	previous := credential.TokenFile
	var token string
	if input.Action == "revoke" {
		settings.Recall.Credentials = slices.Delete(items, index, index+1)
	} else {
		credential.TokenFile, token, err = createRecallToken(dir)
		if err != nil {
			return CredentialResponse{}, err
		}
		if input.Action == "create" {
			settings.Recall.Credentials = append(items, credential)
		} else {
			settings.Recall.Credentials[index] = credential
		}
	}
	encoded, err := toml.Marshal(settings)
	if err == nil {
		document, err = service.SaveDocument(ctx, input.ExpectedRevision, string(encoded))
	}
	if err != nil {
		if token != "" {
			removeManagedRecallToken(dir, credential.TokenFile)
		}
		return CredentialResponse{}, err
	}
	if !slices.ContainsFunc(settings.Recall.Credentials, func(item config.RecallCredential) bool { return item.TokenFile == previous }) {
		removeManagedRecallToken(dir, previous)
	}
	result := credentialsForDisplay(settings, document.Revision)
	result.Token = token
	return result, nil
}

func newRecallCredential(input CredentialDescriptor) (config.RecallCredential, error) {
	if len(input.Scopes) == 0 || len(input.Scopes) > 7 || len(input.EntryScopes) > 8 || len(input.EntryKinds) > 12 || len(input.TaskSources) > 128 {
		return config.RecallCredential{}, ErrCredentialInvalid
	}
	for _, scope := range input.Scopes {
		if !slices.Contains([]string{"read", "write", "capture", "private-notes", "maintain", ScopeTasksQuery, ScopeTasksRefresh}, scope) {
			return config.RecallCredential{}, ErrCredentialInvalid
		}
	}
	for _, scope := range input.EntryScopes {
		if !slices.Contains(mcpcontract.RecallEntryScopes(), scope) {
			return config.RecallCredential{}, ErrCredentialInvalid
		}
	}
	for _, kind := range input.EntryKinds {
		if !slices.Contains(mcpcontract.RecallIndexedKinds(), kind) {
			return config.RecallCredential{}, ErrCredentialInvalid
		}
	}
	item := config.RecallCredential{ID: input.ID, Scopes: input.Scopes, TaskSources: input.TaskSources,
		EntryScopes: input.EntryScopes, EntryKinds: input.EntryKinds, ExpiresAt: input.ExpiresAt}
	if !item.ValidAt(time.Now()) {
		return config.RecallCredential{}, ErrCredentialInvalid
	}
	return item, nil
}

func createRecallToken(directory string) (string, string, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", "", err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", "", err
	}
	defer root.Close()
	id, err := randomID()
	if err != nil {
		return "", "", err
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", "", err
	}
	name, token := "recall-"+id+".key", hex.EncodeToString(key[:])
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", "", err
	}
	_, err = io.WriteString(file, token+"\n")
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		_ = root.Remove(name)
		return "", "", err
	}
	return filepath.Join(directory, name), token, nil
}

func removeManagedRecallToken(directory, filename string) {
	if filepath.Dir(filename) != directory || !managedRecallCredential.MatchString(filepath.Base(filename)) {
		return
	}
	root, err := os.OpenRoot(directory)
	if err == nil {
		err = root.Remove(filepath.Base(filename))
		_ = root.Close()
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("Removing an inactive managed Recall credential failed", "error", err)
	}
}
