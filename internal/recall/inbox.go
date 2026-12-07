package recall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

type Capture struct {
	ID        string       `json:"id"`
	State     string       `json:"state"`
	CreatedAt time.Time    `json:"created_at"`
	Draft     WriteRequest `json:"draft"`
}

type CaptureRequest struct {
	Action string        `json:"action"`
	ID     string        `json:"id,omitempty"`
	Draft  *WriteRequest `json:"draft,omitempty"`
}

func (r *Router) Inbox(ctx context.Context, input CaptureRequest, requestID string) (Response, error) {
	if r.store == nil {
		var result Response
		route := "/inbox/review"
		if input.Action == "submit" {
			route = "/inbox/capture"
		}
		err := r.remote(ctx, http.MethodPost, route, nil, input, requestID, &result)
		return result, err
	}
	var err error
	result := Response{Authority: r.store.Authority, Connection: "host"}
	if _, restricted := restrictedEntries(ctx); restricted && input.Action != "submit" {
		return Response{}, errScopeRequired
	}
	switch input.Action {
	case "list":
		result.Inbox, err = r.store.listCaptures(ctx)
	case "submit":
		if input.Draft == nil {
			return Response{}, errors.New("capture requires a draft")
		}
		result.Capture, err = r.store.capture(ctx, *input.Draft, requestID)
	case "read":
		result.Capture, err = r.store.readCapture(ctx, input.ID)
	case "accept", "discard":
		result.Capture, err = r.store.resolveCapture(ctx, input)
	default:
		return Response{}, errors.New("invalid Recall inbox operation")
	}
	if err != nil {
		return Response{}, err
	}
	status, err := r.Status(ctx)
	result.StoreRevision, result.Frozen = status.StoreRevision, status.Frozen
	return result, err
}

func normalizeCapture(input WriteRequest) (WriteRequest, error) {
	if input.Action == "" {
		input.Action = "create"
	}
	if input.Action == "delete" || input.Preview || len(input.Content) > maxEntryBytes {
		return WriteRequest{}, errors.New("invalid capture draft")
	}
	if err := validateWrite(input); err != nil {
		return WriteRequest{}, err
	}
	if err := normalizeWriteMetadata(&input); err != nil {
		return WriteRequest{}, err
	}
	return input, nil
}

func (s *Store) capture(ctx context.Context, input WriteRequest, requestID string) (*Capture, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := filelock.Acquire(ctx, filepath.Join(s.root, "write.lock"))
	if err != nil {
		return nil, err
	}
	defer release()
	if err := s.requireWritable(); err != nil {
		return nil, err
	}
	draft, err := normalizeCapture(input)
	if err != nil {
		return nil, err
	}
	if access, restricted := restrictedEntries(ctx); restricted {
		current, err := s.find(ctx, draft.Path, "")
		if err != nil && !errors.Is(err, ErrEntryNotFound) {
			return nil, err
		}
		scope, kind := proposedEntryScope(draft, current)
		if !access.permits(scope, kind) || err == nil && !access.permits(current.Scope, current.Kind) {
			return nil, errScopeRequired
		}
		draft.Scope, draft.Kind = scope, kind
	}
	raw, err := json.Marshal(draft)
	if err != nil {
		return nil, err
	}
	if requestID == "" {
		requestID, err = randomID()
		if err != nil {
			return nil, err
		}
	} else {
		previous, err := scanCapture(s.db.QueryRowContext(ctx, "SELECT id,state,created_at,draft FROM inbox WHERE request_id=?", requestID))
		if err == nil {
			if !reflect.DeepEqual(previous.Draft, draft) {
				return nil, ErrRequestConflict
			}
			return previous, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if err := s.checkCapacity(ctx, "", 0, int64(len(raw))+recallIndexWriteReserve); err != nil {
		return nil, err
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	created := time.Now().UTC()
	_, err = s.db.ExecContext(ctx, "INSERT INTO inbox VALUES (?,?,?,?,?)", id, requestID, "pending", created.Format(time.RFC3339Nano), raw)
	if err != nil {
		return nil, err
	}
	return &Capture{ID: id, State: "pending", CreatedAt: created, Draft: draft}, nil
}

func (s *Store) listCaptures(ctx context.Context) ([]Capture, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,state,created_at,draft FROM inbox WHERE state='pending' ORDER BY created_at DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Capture{}
	for rows.Next() {
		entry, err := scanCapture(rows)
		if err != nil {
			return nil, err
		}
		entry.Draft.Content, entry.Draft.Old, entry.Draft.New = "", "", ""
		result = append(result, *entry)
	}
	return result, rows.Err()
}

func (s *Store) readCapture(ctx context.Context, id string) (*Capture, error) {
	if !validRecallID(id) {
		return nil, ErrEntryNotFound
	}
	result, err := scanCapture(s.db.QueryRowContext(ctx, "SELECT id,state,created_at,draft FROM inbox WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrEntryNotFound
	}
	return result, err
}

func (s *Store) resolveCapture(ctx context.Context, input CaptureRequest) (*Capture, error) {
	if !validRecallID(input.ID) {
		return nil, ErrEntryNotFound
	}
	unlock, err := filelock.Acquire(ctx, filepath.Join(s.root, "inbox-resolution.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := s.requireWritable(); err != nil {
		return nil, err
	}
	entry, err := s.readCapture(ctx, input.ID)
	if err != nil {
		return nil, err
	}
	state := "discarded"
	if input.Action == "accept" {
		state = "accepted"
	}
	if entry.State != "pending" {
		if entry.State != state {
			return nil, ErrRequestConflict
		}
		return entry, nil
	}
	if state == "accepted" {
		draft := entry.Draft
		if input.Draft != nil {
			draft, err = normalizeCapture(*input.Draft)
			if err != nil {
				return nil, err
			}
		}
		if _, err := s.Write(ctx, draft, "recall-inbox:"+entry.ID); err != nil {
			return nil, err
		}
		entry.Draft = draft
	}
	raw, err := json.Marshal(entry.Draft)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE inbox SET state=?,draft=? WHERE id=?", state, raw, entry.ID); err != nil {
		return nil, err
	}
	entry.State = state
	return entry, nil
}

func scanCapture(row interface{ Scan(...any) error }) (*Capture, error) {
	var entry Capture
	var timestamp string
	var raw []byte
	if err := row.Scan(&entry.ID, &entry.State, &timestamp, &raw); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &entry.Draft); err != nil {
		return nil, err
	}
	entry.CreatedAt, _ = time.Parse(time.RFC3339Nano, timestamp)
	return &entry, nil
}
