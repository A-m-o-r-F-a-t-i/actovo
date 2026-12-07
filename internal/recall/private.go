package recall

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"unicode/utf8"

	"filippo.io/age"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
)

var ErrPrivateKeyUnavailable = errors.New("RECALL_PRIVATE_KEY_UNAVAILABLE")

const maxPrivatePageChars = 1800

type PrivateRequest struct {
	Action           string  `json:"action"`
	Path             string  `json:"path,omitempty"`
	Query            string  `json:"query,omitempty"`
	Title            string  `json:"title,omitempty"`
	Content          string  `json:"content,omitempty"`
	Offset           int     `json:"offset,omitempty"`
	ExpectedRevision *uint64 `json:"expected_revision,omitempty"`
}

type PrivateEntry struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Revision uint64 `json:"revision"`
}

type PrivateResult struct {
	Entries    []PrivateEntry `json:"entries,omitempty"`
	Note       *PrivateEntry  `json:"note,omitempty"`
	Title      string         `json:"title,omitempty"`
	Content    string         `json:"content,omitempty"`
	NextOffset int            `json:"next_offset,omitempty"`
}

type privateBody struct {
	Title   string `json:"title,omitempty"`
	Content string `json:"content"`
}

func (r *Router) PrivateNote(ctx context.Context, input PrivateRequest) (Response, error) {
	if r.store == nil {
		var response Response
		err := r.remote(ctx, http.MethodPost, "/private-notes", nil, input, "", &response)
		return response, err
	}
	keyPath := r.config.Recall.PrivateKeyFile
	if keyPath == "" {
		return Response{}, ErrPrivateKeyUnavailable
	}
	key, err := r.credential(keyPath)
	if err != nil {
		return Response{}, ErrPrivateKeyUnavailable
	}
	identity, err := age.ParseX25519Identity(key)
	if err != nil {
		return Response{}, ErrPrivateKeyUnavailable
	}
	result, err := r.store.privateNote(ctx, input, identity)
	if err != nil {
		return Response{}, err
	}
	status, err := r.Status(ctx)
	status.Private = &result
	return status, err
}

func (s *Store) privateNote(ctx context.Context, input PrivateRequest, identity *age.X25519Identity) (PrivateResult, error) {
	switch input.Action {
	case "status":
		return PrivateResult{}, nil
	case "search":
		return s.searchPrivate(ctx, input.Query)
	case "read":
		return s.readPrivate(ctx, input, identity)
	case "write", "delete":
		return s.writePrivate(ctx, input, identity)
	default:
		return PrivateResult{}, errors.New("unsupported private note operation")
	}
}

func (s *Store) searchPrivate(ctx context.Context, query string) (PrivateResult, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,path,revision FROM private_notes WHERE deleted=0 AND instr(lower(path), lower(?)) > 0 ORDER BY path LIMIT 100", query)
	if err != nil {
		return PrivateResult{}, err
	}
	defer rows.Close()
	result := PrivateResult{Entries: []PrivateEntry{}}
	for rows.Next() {
		var item PrivateEntry
		if err := rows.Scan(&item.ID, &item.Path, &item.Revision); err != nil {
			return PrivateResult{}, err
		}
		result.Entries = append(result.Entries, item)
	}
	return result, rows.Err()
}

func (s *Store) readPrivate(ctx context.Context, input PrivateRequest, identity *age.X25519Identity) (PrivateResult, error) {
	var entry PrivateEntry
	err := s.db.QueryRowContext(ctx, "SELECT id,path,revision FROM private_notes WHERE path=? AND deleted=0", input.Path).
		Scan(&entry.ID, &entry.Path, &entry.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return PrivateResult{}, ErrEntryNotFound
	}
	if err != nil {
		return PrivateResult{}, err
	}
	if input.ExpectedRevision != nil && *input.ExpectedRevision != entry.Revision {
		return PrivateResult{}, ErrRevisionConflict
	}
	raw, err := os.Open(s.privateVersion(entry))
	if err != nil {
		return PrivateResult{}, err
	}
	defer raw.Close()
	decoded, err := age.Decrypt(raw, identity)
	if err != nil {
		return PrivateResult{}, errors.New("private note decryption failed")
	}
	var note privateBody
	if err := json.NewDecoder(io.LimitReader(decoded, maxEntryBytes*6+4096)).Decode(&note); err != nil {
		return PrivateResult{}, errors.New("private note content is invalid")
	}
	text := []rune(note.Content)
	if input.Offset < 0 || input.Offset > len(text) {
		return PrivateResult{}, errors.New("private note offset is invalid")
	}
	last := min(input.Offset+maxPrivatePageChars, len(text))
	result := PrivateResult{Note: &entry, Title: note.Title, Content: string(text[input.Offset:last])}
	if last < len(text) {
		result.NextOffset = last
	}
	return result, nil
}

func (s *Store) writePrivate(ctx context.Context, input PrivateRequest, identity *age.X25519Identity) (PrivateResult, error) {
	if err := validateWrite(WriteRequest{Path: input.Path, Action: "create"}); err != nil {
		return PrivateResult{}, err
	}
	if !utf8.ValidString(input.Content) || len(input.Content) > maxEntryBytes || len(input.Title) > 256 {
		return PrivateResult{}, errors.New("private note exceeds the size limit")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := filelock.Acquire(ctx, filepath.Join(s.root, "write.lock"))
	if err != nil {
		return PrivateResult{}, err
	}
	defer release()
	if err := s.requireWritable(); err != nil {
		return PrivateResult{}, err
	}
	if err := s.recover(ctx); err != nil {
		return PrivateResult{}, err
	}
	var entry PrivateEntry
	var deleted bool
	err = s.db.QueryRowContext(ctx, "SELECT id,path,revision,deleted FROM private_notes WHERE path=?", input.Path).
		Scan(&entry.ID, &entry.Path, &entry.Revision, &deleted)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PrivateResult{}, err
	}
	exists := err == nil && !deleted
	if input.Action == "delete" && !exists {
		return PrivateResult{}, ErrEntryNotFound
	}
	current := uint64(0)
	if exists {
		current = entry.Revision
	}
	if input.ExpectedRevision == nil || current != *input.ExpectedRevision {
		return PrivateResult{}, ErrRevisionConflict
	}
	if entry.ID == "" {
		entry.ID, err = randomID()
		if err != nil {
			return PrivateResult{}, err
		}
		entry.Path = input.Path
	}
	revision, err := s.Revision(ctx)
	if err != nil {
		return PrivateResult{}, err
	}
	entry.Revision = revision + 1
	if input.Action == "write" {
		var encoded bytes.Buffer
		ciphertext, err := age.Encrypt(&encoded, identity.Recipient())
		if err != nil {
			return PrivateResult{}, err
		}
		copyErr := json.NewEncoder(ciphertext).Encode(privateBody{Title: input.Title, Content: input.Content})
		if err := errors.Join(copyErr, ciphertext.Close()); err != nil {
			return PrivateResult{}, err
		}
		size := int64(encoded.Len())
		delta := size
		if exists && s.capacity.KindBytes[mcpcontract.RecallPrivateNoteKind] > 0 {
			original := entry
			original.Revision = current
			previousSize, err := s.privateNoteBytes(original)
			if err != nil {
				return PrivateResult{}, err
			}
			delta -= previousSize
		}
		if err := s.checkCapacity(ctx, mcpcontract.RecallPrivateNoteKind, delta, size+recallIndexWriteReserve); err != nil {
			return PrivateResult{}, err
		}
		if err := atomicfile.Write(s.privateVersion(entry), encoded.Bytes(), 0600); err != nil {
			return PrivateResult{}, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PrivateResult{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO private_notes VALUES (?,?,?,?) ON CONFLICT(path) DO UPDATE SET revision=excluded.revision,deleted=excluded.deleted",
		entry.ID, entry.Path, entry.Revision, input.Action == "delete"); err != nil {
		return PrivateResult{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE store_state SET revision=? WHERE id=1", entry.Revision); err != nil {
		return PrivateResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return PrivateResult{}, err
	}
	return PrivateResult{Note: &entry}, nil
}

func (s *Store) privateVersion(entry PrivateEntry) string {
	return filepath.Join(s.root, "private-notes", fmt.Sprintf("%s-%d.age", entry.ID, entry.Revision))
}
