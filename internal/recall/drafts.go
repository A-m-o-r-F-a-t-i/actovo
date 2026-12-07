package recall

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

var ErrDraftNotFound = errors.New("RECALL_DRAFT_NOT_FOUND")
var ErrDraftConflict = errors.New("RECALL_DRAFT_CONFLICT")
var ErrDraftInvalid = errors.New("RECALL_DRAFT_INVALID")
var ErrDraftLimit = errors.New("RECALL_DRAFT_LIMIT")

const (
	maxLocalDrafts     = 64
	maxDraftReceipts   = 128
	maxDraftStoreBytes = 8 << 20
)

type LocalDraft struct {
	ID            string       `json:"id"`
	LocalRevision uint64       `json:"local_revision"`
	State         string       `json:"state"`
	AuthorityID   string       `json:"authority_id"`
	Epoch         uint64       `json:"authority_epoch"`
	UpdatedAt     time.Time    `json:"updated_at"`
	Entry         WriteRequest `json:"entry"`
	StoreRevision uint64       `json:"store_revision,omitempty"`
}

type SaveDraftRequest struct {
	ID               string       `json:"id,omitempty"`
	ExpectedRevision uint64       `json:"expected_local_revision,omitempty"`
	Entry            WriteRequest `json:"entry"`
}

func (r *Router) LocalDrafts(ctx context.Context) ([]LocalDraft, error) {
	drafts, err := readDrafts(ctx, r.draftPath())
	if err != nil {
		return nil, err
	}
	result := make([]LocalDraft, 0, len(drafts))
	for _, draft := range drafts {
		if draft.State == "local_draft" {
			draft.Entry = draftSummary(draft.Entry)
			result = append(result, draft)
		}
	}
	sortDrafts(result)
	return result, nil
}

func (r *Router) LocalDraft(ctx context.Context, id string) (LocalDraft, error) {
	if !validRecallID(id) {
		return LocalDraft{}, ErrDraftNotFound
	}
	drafts, err := readDrafts(ctx, r.draftPath())
	if err != nil {
		return LocalDraft{}, err
	}
	draft, found := drafts[id]
	if !found {
		return LocalDraft{}, ErrDraftNotFound
	}
	return draft, nil
}

func (r *Router) SaveLocalDraft(ctx context.Context, input SaveDraftRequest) (LocalDraft, error) {
	entry := input.Entry
	if entry.Action == "" {
		entry.Action = "create"
	}
	if entry.Preview || (entry.Action != "create" && entry.Action != "replace") ||
		(entry.Action == "replace" && entry.ExpectedRevision == nil) ||
		len(entry.Content) > maxEntryBytes || !utf8.ValidString(entry.Content) ||
		len(entry.Title) > 256 || !utf8.ValidString(entry.Title) ||
		validateWrite(entry) != nil || normalizeWriteMetadata(&entry) != nil {
		return LocalDraft{}, ErrDraftInvalid
	}
	var saved LocalDraft
	err := r.updateDrafts(ctx, func(items map[string]LocalDraft) (bool, error) {
		if input.ID == "" {
			if input.ExpectedRevision != 0 {
				return false, ErrDraftConflict
			}
			active := 0
			for _, draft := range items {
				if draft.State == "local_draft" {
					active++
				}
			}
			if active >= maxLocalDrafts {
				return false, ErrDraftLimit
			}
			target, err := r.draftAuthority(r.runtimeSettings().Recall)
			if err != nil {
				return false, err
			}
			id, err := randomID()
			if err != nil {
				return false, err
			}
			saved = LocalDraft{ID: id, State: "local_draft", AuthorityID: target.ID, Epoch: target.Epoch}
		} else {
			var found bool
			saved, found = items[input.ID]
			if !found {
				return false, ErrDraftNotFound
			}
			if saved.LocalRevision != input.ExpectedRevision || saved.State != "local_draft" {
				return false, ErrDraftConflict
			}
			if reflect.DeepEqual(saved.Entry, entry) {
				return false, nil
			}
		}
		saved.Entry = entry
		saved.LocalRevision++
		saved.UpdatedAt = time.Now().UTC()
		items[saved.ID] = saved
		return true, nil
	})
	if err != nil {
		return LocalDraft{}, err
	}
	return saved, nil
}

func (r *Router) SubmitLocalDraft(ctx context.Context, id string, expected uint64) (LocalDraft, error) {
	draft, err := r.LocalDraft(ctx, id)
	if err != nil {
		return LocalDraft{}, err
	}
	if draft.LocalRevision != expected {
		return LocalDraft{}, ErrDraftConflict
	}
	if draft.State == "submitted" {
		return draft, nil
	}
	if draft.State != "local_draft" {
		return LocalDraft{}, ErrDraftInvalid
	}
	settings := r.runtimeSettings().Recall
	target, err := r.draftAuthority(settings)
	if err != nil {
		return LocalDraft{}, err
	}
	if draft.AuthorityID != target.ID || draft.Epoch != target.Epoch {
		return LocalDraft{}, ErrAuthorityChanged
	}
	requestID := fmt.Sprintf("draft-%s-%d", id, expected)
	var result Response
	if r.store != nil {
		result, err = r.Write(ctx, draft.Entry, requestID)
	} else {
		err = r.remoteAt(ctx, settings, http.MethodPost, "/write", nil, draft.Entry, requestID, &result)
	}
	if err != nil {
		return LocalDraft{}, err
	}
	if result.Write == nil || result.StoreRevision == 0 {
		return LocalDraft{}, ErrHostUnavailable
	}
	draft.Entry = draftSummary(draft.Entry)
	draft.State = "submitted"
	draft.StoreRevision = result.StoreRevision
	draft.UpdatedAt = time.Now().UTC()
	// Preserve the receipt when the request disconnects after the authority commits.
	receiptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err = r.updateDrafts(receiptCtx, func(items map[string]LocalDraft) (bool, error) {
		current, found := items[id]
		if !found || current.LocalRevision != expected || current.State == "submitted" {
			return false, nil
		}
		items[id] = draft
		receipts := make([]LocalDraft, 0)
		for _, item := range items {
			if item.State == "submitted" {
				receipts = append(receipts, item)
			}
		}
		sortDrafts(receipts)
		for _, old := range receipts[min(len(receipts), maxDraftReceipts):] {
			delete(items, old.ID)
		}
		return true, nil
	})
	return draft, err
}

func (r *Router) DiscardLocalDraft(ctx context.Context, id string, expected uint64) error {
	return r.updateDrafts(ctx, func(items map[string]LocalDraft) (bool, error) {
		draft, found := items[id]
		if !found || draft.State != "local_draft" {
			return false, ErrDraftNotFound
		}
		if draft.LocalRevision != expected {
			return false, ErrDraftConflict
		}
		delete(items, id)
		return true, nil
	})
}

func (r *Router) draftAuthority(settings config.RecallSettings) (Authority, error) {
	if r.store != nil {
		return r.store.Authority, nil
	}
	if settings.Mode == "client" && settings.AuthorityID != "" && settings.AuthorityEpoch > 0 {
		return Authority{ID: settings.AuthorityID, Epoch: settings.AuthorityEpoch}, nil
	}
	return Authority{}, ErrHostRequired
}

func (r *Router) draftPath() string {
	return filepath.Join(r.config.AgentDockHome, "recall-local", "drafts.json")
}

func (r *Router) updateDrafts(ctx context.Context, update func(map[string]LocalDraft) (bool, error)) error {
	filename := r.draftPath()
	unlock, err := filelock.Acquire(ctx, filename+".lock")
	if err != nil {
		return err
	}
	defer unlock()
	items, err := readDrafts(ctx, filename)
	if err != nil {
		return err
	}
	changed, err := update(items)
	if err != nil || !changed {
		return err
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	if len(raw) > maxDraftStoreBytes {
		return ErrDraftLimit
	}
	return atomicfile.Write(filename, raw, 0600)
}

func readDrafts(ctx context.Context, filename string) (map[string]LocalDraft, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := make(map[string]LocalDraft)
	file, err := os.Open(filename)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxDraftStoreBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxDraftStoreBytes {
		return nil, ErrDraftLimit
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, ErrDraftInvalid
	}
	return items, nil
}

func draftSummary(entry WriteRequest) WriteRequest {
	return WriteRequest{Path: entry.Path, Title: entry.Title, Kind: entry.Kind, Scope: entry.Scope, Action: entry.Action}
}

func sortDrafts(drafts []LocalDraft) {
	slices.SortFunc(drafts, func(a, b LocalDraft) int {
		if order := b.UpdatedAt.Compare(a.UpdatedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
}
