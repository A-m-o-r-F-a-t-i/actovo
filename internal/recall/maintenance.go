package recall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

type MaintenanceRequest struct {
	Action           string  `json:"action"`
	Path             string  `json:"path,omitempty"`
	Revision         uint64  `json:"revision,omitempty"`
	ExpectedRevision *uint64 `json:"expected_revision,omitempty"`
}

type Version struct {
	Entry
	Action string `json:"action"`
}

type Snapshot struct {
	ID            string `json:"id"`
	SchemaVersion int    `json:"schema_version"`
	Authority
	StoreRevision uint64    `json:"store_revision"`
	CreatedAt     time.Time `json:"created_at"`
}

var ErrHostRequired = errors.New("RECALL_HOST_REQUIRED")

func (r *Router) LocalMaintain(ctx context.Context, action string) (Response, error) {
	if r.store == nil {
		return Response{}, ErrHostRequired
	}
	return r.Maintain(ctx, MaintenanceRequest{Action: action}, "")
}

func (r *Router) Maintain(ctx context.Context, input MaintenanceRequest, requestID string) (Response, error) {
	if input.Action == "" || input.Action == "status" {
		return r.Status(ctx)
	}
	if r.store == nil {
		var result Response
		err := r.remote(ctx, http.MethodPost, "/maintain", nil, input, requestID, &result)
		return result, err
	}
	result := Response{Authority: r.store.Authority, Connection: "host"}
	if _, restricted := restrictedEntries(ctx); restricted && (input.Action == "snapshot" || input.Action == "reindex") {
		return Response{}, errScopeRequired
	}
	var err error
	switch input.Action {
	case "versions":
		result.Versions, err = r.store.Versions(ctx, input.Path)
	case "restore":
		result.Write, err = r.store.Restore(ctx, input, requestID)
	case "reindex":
		err = r.store.Reindex(ctx)
	case "snapshot":
		result.Snapshot, err = r.store.Snapshot(ctx)
	default:
		return Response{}, errors.New("unsupported Recall maintenance action")
	}
	if err != nil {
		return Response{}, err
	}
	result.StoreRevision, err = r.store.Revision(ctx)
	return result, err
}

func (s *Store) Versions(ctx context.Context, path string) ([]Version, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	query := "SELECT " + recallVersionWithSupersession + " FROM versions v LEFT JOIN entry_supersessions r ON r.revision=v.revision WHERE v.path=? ORDER BY v.revision DESC"
	access, restricted := restrictedEntries(ctx)
	if !restricted {
		query += " LIMIT 100"
	}
	rows, err := s.db.QueryContext(ctx, query, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []Version{}
	for len(versions) < 100 && rows.Next() {
		var version Version
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &version); err != nil {
			return nil, err
		}
		if restricted && !access.permits(version.Scope, version.Kind) {
			continue
		}
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

func (s *Store) Restore(ctx context.Context, request MaintenanceRequest, requestID string) (*WriteResult, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT version_json FROM versions WHERE path=? AND revision=?", request.Path, request.Revision).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrEntryNotFound
	}
	if err != nil {
		return nil, err
	}
	var version Version
	if err = json.Unmarshal(raw, &version); err != nil {
		return nil, err
	}
	if access, restricted := restrictedEntries(ctx); restricted && !access.permits(version.Scope, version.Kind) {
		return nil, ErrEntryNotFound
	}
	if version.Action == "delete" || !validRecallID(version.ID) {
		return nil, errors.New("select a version with content")
	}
	content, err := os.ReadFile(s.versionPath(version.Entry))
	if err != nil {
		return nil, err
	}
	action := "replace"
	if request.ExpectedRevision == nil {
		return nil, errors.New("restore requires the current revision, or zero if the entry was deleted")
	}
	if *request.ExpectedRevision == 0 {
		action = "create"
	}
	result, err := s.write(ctx, WriteRequest{
		Path: request.Path, Kind: version.Kind, Title: version.Title, Scope: version.Scope,
		Content: string(content), Action: action, ExpectedRevision: request.ExpectedRevision, Metadata: &version.EntryMetadata,
	}, requestID, version.ID)
	return &result, err
}

func (s *Store) Reindex(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := filelock.Acquire(ctx, filepath.Join(s.root, "write.lock"))
	if err != nil {
		return err
	}
	defer release()
	if err := s.requireWritable(); err != nil {
		return err
	}
	if err := s.recover(ctx); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT id,path,title,revision FROM entries ORDER BY id")
	if err != nil {
		return err
	}
	var entries []Entry
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.ID, &entry.Path, &entry.Title, &entry.Revision); err != nil {
			_ = rows.Close()
			return err
		}
		entries = append(entries, entry)
	}
	rowErr := rows.Err()
	_ = rows.Close()
	if rowErr != nil {
		return rowErr
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_search"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_substrings"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_wikilinks"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, createEmbeddingTable); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_embeddings"); err != nil {
		return err
	}
	for _, entry := range entries {
		content, err := os.ReadFile(s.versionPath(entry))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO entry_search VALUES (?,?,?)", entry.ID, entry.Title, string(content)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO entry_substrings VALUES (?,?,?)", entry.ID, entry.Title, string(content)); err != nil {
			return err
		}
		if err := indexWikilinks(ctx, tx, entry.ID, entry.Path, string(content)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Snapshot(ctx context.Context) (*Snapshot, error) {
	return s.snapshot(ctx, filepath.Join(s.root, "snapshots"))
}

func (s *Store) snapshot(ctx context.Context, destination string) (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := filelock.Acquire(ctx, filepath.Join(s.root, "write.lock"))
	if err != nil {
		return nil, err
	}
	defer release()
	return s.snapshotLocked(ctx, destination, false)
}

func (s *Store) snapshotLocked(ctx context.Context, base string, transfer bool) (*Snapshot, error) {
	if err := s.recover(ctx); err != nil {
		return nil, err
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	revision, err := s.Revision(ctx)
	if err != nil {
		return nil, err
	}
	snapshot := Snapshot{ID: id, SchemaVersion: 1, Authority: s.Authority, StoreRevision: revision, CreatedAt: time.Now().UTC()}
	stage, err := os.MkdirTemp(base, ".building-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	if err := os.MkdirAll(filepath.Join(stage, "index"), 0700); err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", filepath.Join(stage, "index", "recall.db")); err != nil {
		return nil, err
	}
	if err := clearTransferredIndex(ctx, filepath.Join(stage, "index", "recall.db")); err != nil {
		return nil, err
	}
	for _, folder := range []string{"documents", "cards", "journal", "private-notes"} {
		source := filepath.Join(s.root, folder)
		info, err := os.Stat(source)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("invalid Recall directory %s", folder)
		}
		if err := copySnapshotTree(ctx, source, filepath.Join(stage, folder)); err != nil {
			return nil, err
		}
	}
	if err := writeJSON(filepath.Join(stage, "authority.json"), s.Authority); err != nil {
		return nil, err
	}
	files, err := snapshotContents(ctx, stage)
	if err != nil {
		return nil, err
	}
	manifest := snapshotManifest{Snapshot: snapshot, Files: files, Transfer: transfer}
	if err := writeJSON(filepath.Join(stage, "manifest.json"), manifest); err != nil {
		return nil, err
	}
	if err := os.Rename(stage, filepath.Join(base, id)); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func copySnapshotTree(ctx context.Context, source, destination string) error {
	files := []string{}
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if filepath.Base(source) == "private-notes" && !entry.IsDir() && filepath.Ext(entry.Name()) != ".age" {
			return nil
		}
		if !entry.IsDir() && entry.Type().IsRegular() && !strings.HasSuffix(entry.Name(), ".lock") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)
	for _, path := range files {
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if err := copySnapshotFile(path, filepath.Join(destination, rel)); err != nil {
			return err
		}
	}
	return nil
}

func copySnapshotFile(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return errors.Join(err, output.Sync(), output.Close())
}
