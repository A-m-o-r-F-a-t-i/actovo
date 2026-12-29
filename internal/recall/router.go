package recall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/peer"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

var ErrHostUnavailable = errors.New("RECALL_HOST_UNAVAILABLE")
var ErrAuthorityChanged = errors.New("RECALL_AUTHORITY_CHANGED")
var ErrDisabled = errors.New("RECALL_DISABLED")

type Router struct {
	config         config.Config
	store          *Store
	taskDirectory  *peer.Service
	reloadSettings bool
	stopSnapshots  func()
	stopEmbeddings func()
	stopMarkdown   func()
	knowledge      knowledgeCache
	accessLog      credentialAccessLog
}

type Response struct {
	Authority
	TaskDirectory *wire.DirectoryPage `json:"task_directory,omitempty"`
	StoreRevision uint64              `json:"store_revision"`
	Connection    string              `json:"connection"`
	CachedAt      *time.Time          `json:"cached_at,omitempty"`
	Frozen        bool                `json:"frozen,omitempty"`
	Storage       *StorageStatus      `json:"storage,omitempty"`
	Entries       []Entry             `json:"entries,omitempty"`
	Entry         *Entry              `json:"entry,omitempty"`
	Write         *WriteResult        `json:"write,omitempty"`
	Versions      []Version           `json:"versions,omitempty"`
	Snapshot      *Snapshot           `json:"snapshot,omitempty"`
	Private       *PrivateResult      `json:"private,omitempty"`
	Capture       *Capture            `json:"capture,omitempty"`
	Inbox         []Capture           `json:"inbox,omitempty"`
}

func NewRouter(ctx context.Context, config config.Config) (*Router, error) {
	_, settingsErr := os.Stat(config.SettingsFile)
	r := &Router{config: config, reloadSettings: settingsErr == nil}
	if config.Recall.Mode != "host" {
		return r, nil
	}
	if buildinfo.EmbeddedAndroid {
		return nil, errors.New("Android is a Recall client")
	}
	var err error
	r.store, err = Open(ctx, config.AgentDockHome)
	if err != nil {
		return nil, err
	}
	r.store.capacity = config.Recall.Capacity
	if endpoint := config.Recall.EmbeddingURL; endpoint != "" || config.Recall.EmbeddingModel != "" {
		model, err := newLocalEmbeddingModel(endpoint, config.Recall.EmbeddingModel)
		if err != nil {
			message := err.Error()
			r.store.embedding.issue.Store(&message)
		} else {
			r.stopEmbeddings = r.store.scheduleEmbeddings(ctx, func(context.Context) (*embeddingModel, error) { return model, nil })
		}
	} else if model := config.Recall.EmbeddingModelFile; model != "" {
		if !filepath.IsAbs(model) {
			model = filepath.Join(filepath.Dir(config.SettingsFile), model)
		}
		r.stopEmbeddings = r.store.scheduleEmbeddings(ctx, func(ctx context.Context) (*embeddingModel, error) {
			return loadEmbeddingModel(ctx, model)
		})
	}
	if directory := config.Recall.MarkdownDirectory; directory != "" {
		if !filepath.IsAbs(directory) {
			directory = filepath.Join(filepath.Dir(config.SettingsFile), directory)
		}
		r.stopMarkdown = r.store.scheduleMarkdownMirror(ctx, directory)
	}
	if policy := config.Recall.Snapshots; policy.IntervalHours > 0 && policy.Keep > 0 {
		if policy.BackupDirectory != "" && !filepath.IsAbs(policy.BackupDirectory) {
			policy.BackupDirectory = filepath.Join(filepath.Dir(config.SettingsFile), policy.BackupDirectory)
		}
		r.stopSnapshots = r.store.scheduleSnapshots(ctx, policy)
	}
	return r, nil
}

func (r *Router) Close() error {
	if r.store == nil {
		return nil
	}
	if r.stopSnapshots != nil {
		r.stopSnapshots()
	}
	if r.stopEmbeddings != nil {
		r.stopEmbeddings()
	}
	if r.stopMarkdown != nil {
		r.stopMarkdown()
	}
	return r.store.Close()
}

func (r *Router) Status(ctx context.Context) (Response, error) {
	if r.store == nil {
		var result Response
		err := r.remote(ctx, http.MethodGet, "/status", nil, nil, "", &result)
		return result, err
	}
	revision, err := r.store.Revision(ctx)
	if err != nil {
		return Response{}, err
	}
	transfer, err := r.store.frozenTransfer()
	return Response{Authority: r.store.Authority, StoreRevision: revision, Connection: "host", Frozen: transfer != nil}, err
}

func (r *Router) LocalStatus(ctx context.Context) (Response, error) {
	result, err := r.Status(ctx)
	if err != nil || r.store == nil {
		return result, err
	}
	result.Storage, err = r.store.storageStatus(ctx)
	return result, err
}

func (r *Router) Search(ctx context.Context, input SearchRequest) (Response, error) {
	return r.search(ctx, input, false)
}

func (r *Router) search(ctx context.Context, input SearchRequest, allowOffline bool) (Response, error) {
	if r.store == nil {
		var result Response
		err := r.remoteRequest(ctx, r.runtimeSettings().Recall, http.MethodPost, "/search", nil, input, "", &result, allowOffline)
		return result, err
	}
	entries, err := r.store.Search(ctx, input)
	if err != nil {
		return Response{}, err
	}
	result, err := r.Status(ctx)
	result.Entries = entries
	return result, err
}

func (r *Router) Read(ctx context.Context, input ReadRequest) (Response, error) {
	return r.read(ctx, input, false)
}

func (r *Router) read(ctx context.Context, input ReadRequest, allowOffline bool) (Response, error) {
	if (input.Path == "") == (input.EntryID == "") || input.EntryID != "" && !validRecallID(input.EntryID) {
		return Response{}, errors.New("select a Recall path or entry ID")
	}
	if input.Revision > math.MaxInt64 {
		return Response{}, errors.New("invalid Recall revision")
	}
	if r.store == nil {
		query := url.Values{"path": {input.Path}, "entry_id": {input.EntryID}}
		if input.Revision != 0 {
			query.Set("revision", strconv.FormatUint(input.Revision, 10))
		}
		var result Response
		err := r.remoteRequest(ctx, r.runtimeSettings().Recall, http.MethodGet, "/entries", query, nil, "", &result, allowOffline)
		return result, err
	}
	entry, err := r.store.Read(ctx, input)
	if err != nil {
		return Response{}, err
	}
	result, err := r.Status(ctx)
	result.Entry = &entry
	return result, err
}

func (r *Router) Write(ctx context.Context, input WriteRequest, requestID string) (Response, error) {
	if r.store == nil {
		var result Response
		err := r.remote(ctx, http.MethodPost, "/write", nil, input, requestID, &result)
		return result, err
	}
	written, err := r.store.Write(ctx, input, requestID)
	if err != nil {
		return Response{}, err
	}
	return Response{Authority: r.store.Authority, StoreRevision: written.StoreRevision, Connection: "host", Write: &written}, nil
}

func (r *Router) credential(filename string) (string, error) {
	if !filepath.IsAbs(filename) {
		filename = filepath.Join(filepath.Dir(r.config.SettingsFile), filename)
	}
	raw, err := os.ReadFile(filename)
	return strings.TrimSpace(string(raw)), err
}

func (r *Router) remote(ctx context.Context, method, route string, query url.Values, body any, requestID string, result *Response) error {
	return r.remoteAt(ctx, r.runtimeSettings().Recall, method, route, query, body, requestID, result)
}

func (r *Router) remoteAt(ctx context.Context, settings config.RecallSettings, method, route string, query url.Values, body any, requestID string, result *Response) error {
	return r.remoteRequest(ctx, settings, method, route, query, body, requestID, result, false)
}

func (r *Router) remoteRequest(ctx context.Context, settings config.RecallSettings, method, route string, query url.Values, body any, requestID string, result *Response, allowOffline bool) error {
	if settings.Mode != "client" {
		return ErrDisabled
	}
	target, err := url.Parse(settings.AuthorityURL)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil {
		return ErrHostUnavailable
	}
	var trustedCertificates []byte
	if settings.AuthorityCertificateFile != "" {
		raw, err := r.credential(settings.AuthorityCertificateFile)
		if err != nil {
			return errors.Join(ErrHostUnavailable, err)
		}
		trustedCertificates = []byte(raw)
	}
	client, err := peer.PinnedHTTPClient(target, settings.AuthorityFingerprint, trustedCertificates)
	if err != nil {
		return errors.Join(ErrHostUnavailable, err)
	}
	defer client.CloseIdleConnections()
	secret, err := r.credential(settings.CredentialFile)
	if err != nil || secret == "" {
		return ErrHostUnavailable
	}
	target.Path = strings.TrimRight(target.Path, "/") + "/api/recall/v1" + route
	target.RawQuery = query.Encode()
	var raw []byte
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Recall-Authority", settings.AuthorityID)
	request.Header.Set("X-Recall-Epoch", fmt.Sprint(settings.AuthorityEpoch))
	if requestID != "" {
		request.Header.Set("Idempotency-Key", requestID)
	}
	var cacheKey [sha256.Size]byte
	if allowOffline {
		profile := fmt.Sprintf("%s\n%d\n%s\n%x\n%x\n", settings.AuthorityID, settings.AuthorityEpoch,
			settings.AuthorityFingerprint, sha256.Sum256(trustedCertificates), sha256.Sum256([]byte(secret)))
		cacheKey = sha256.Sum256([]byte(profile + method + " " + target.String() + "\n" + string(raw)))
	}
	response, err := client.Do(request)
	if err != nil {
		if allowOffline && ctx.Err() == nil && unavailableRecallDial(err) {
			if cached, ok := r.knowledge.read(cacheKey); ok {
				*result = cached
				return nil
			}
		}
		return errors.Join(ErrHostUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			r.knowledge.clear()
		}
		var failure struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 2048)).Decode(&failure)
		if failure.Code != "" {
			if failure.Code == ErrAuthorityChanged.Error() {
				r.knowledge.clear()
			}
			for _, known := range []error{ErrAuthorityChanged, ErrAuthorityFrozen, ErrEntryNotFound, ErrRequestConflict, ErrRevisionConflict, ErrDisabled, ErrPrivateKeyUnavailable, ErrTaskDirectoryCursor, ErrInvalidTaskQuery, ErrTaskDirectoryUnavailable, ErrStorageQuota} {
				if failure.Code == known.Error() {
					return known
				}
			}
			return errors.New(failure.Code)
		}
		return fmt.Errorf("%w: HTTP %d", ErrHostUnavailable, response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(result); err != nil {
		return err
	}
	if result.ID != settings.AuthorityID || result.Epoch != settings.AuthorityEpoch {
		r.knowledge.clear()
		return ErrAuthorityChanged
	}
	result.Connection = "client"
	if allowOffline {
		r.knowledge.save(cacheKey, *result)
	}
	return nil
}
