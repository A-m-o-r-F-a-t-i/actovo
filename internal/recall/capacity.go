package recall

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
)

var ErrStorageQuota = errors.New("RECALL_STORAGE_QUOTA")

// Reserve room for index pages and write-ahead log growth when admitting a write.
const recallIndexWriteReserve = 64 << 10

type StorageStatus struct {
	StorageBytes      int64                   `json:"storage_bytes"`
	MaxBytes          int64                   `json:"max_storage_bytes,omitempty"`
	IndexBytes        int64                   `json:"index_bytes"`
	SnapshotBytes     int64                   `json:"snapshot_bytes"`
	NearLimit         bool                    `json:"near_limit,omitempty"`
	Kinds             map[string]KindCapacity `json:"kind_limits,omitempty"`
	LastSnapshot      *Snapshot               `json:"last_snapshot,omitempty"`
	LastBackup        *Snapshot               `json:"last_backup,omitempty"`
	EmbeddingPending  *int64                  `json:"embedding_pending,omitempty"`
	EmbeddingError    string                  `json:"embedding_error,omitempty"`
	MarkdownSyncError string                  `json:"markdown_sync_error,omitempty"`
}

type KindCapacity struct {
	Bytes    int64 `json:"bytes"`
	MaxBytes int64 `json:"max_bytes"`
}

func (s *Store) checkCapacity(ctx context.Context, kind string, contentGrowth, storageGrowth int64) error {
	kind = canonicalEntryKind(kind)
	if limit := s.capacity.KindBytes[kind]; limit > 0 && contentGrowth > 0 {
		used, err := s.kindContentBytes(ctx, kind)
		if err != nil {
			return err
		}
		if used > limit-contentGrowth {
			return ErrStorageQuota
		}
	}
	if s.capacity.MaxStorageBytes == 0 {
		return nil
	}
	used, err := s.diskUsage(ctx)
	if err != nil {
		return err
	}
	if used.StorageBytes > s.capacity.MaxStorageBytes-storageGrowth {
		return ErrStorageQuota
	}
	return nil
}

func (s *Store) storageStatus(ctx context.Context) (*StorageStatus, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	status, err := s.diskUsage(ctx)
	if err != nil {
		return nil, err
	}
	status.MaxBytes = s.capacity.MaxStorageBytes
	status.NearLimit = nearCapacity(status.StorageBytes, status.MaxBytes)
	if model := s.embedding.model.Load(); model != nil {
		var pending int64
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM entries e LEFT JOIN entry_embeddings m
			ON m.id=e.id AND m.revision=e.revision AND m.model=? WHERE m.id IS NULL`, model.id).Scan(&pending); err != nil {
			return nil, err
		}
		status.EmbeddingPending = &pending
	}
	if issue := s.embedding.issue.Load(); issue != nil {
		status.EmbeddingError = *issue
	}
	if issue := s.markdownIssue.Load(); issue != nil {
		status.MarkdownSyncError = *issue
	}
	if raw, err := os.ReadFile(filepath.Join(s.root, "last-backup.json")); err == nil {
		var backup Snapshot
		if json.Unmarshal(raw, &backup) == nil && backup.Authority == s.Authority && validRecallID(backup.ID) {
			status.LastBackup = &backup
		}
	}
	if len(s.capacity.KindBytes) > 0 {
		status.Kinds = make(map[string]KindCapacity, len(s.capacity.KindBytes))
		for kind, limit := range s.capacity.KindBytes {
			used, err := s.kindContentBytes(ctx, kind)
			if err != nil {
				return nil, err
			}
			status.Kinds[kind] = KindCapacity{Bytes: used, MaxBytes: limit}
			status.NearLimit = status.NearLimit || nearCapacity(used, limit)
		}
	}
	base, err := os.OpenRoot(filepath.Join(s.root, "snapshots"))
	if err != nil {
		return nil, err
	}
	defer base.Close()
	manual, err := s.listSnapshots(ctx, base)
	if err != nil {
		return nil, err
	}
	if len(manual) > 0 {
		status.LastSnapshot = &manual[0]
	}
	scheduled, err := base.OpenRoot("scheduled")
	if errors.Is(err, fs.ErrNotExist) {
		return &status, nil
	}
	if err != nil {
		return nil, err
	}
	defer scheduled.Close()
	snapshots, err := s.listSnapshots(ctx, scheduled)
	if err != nil {
		return nil, err
	}
	if len(snapshots) > 0 && (status.LastSnapshot == nil || snapshots[0].CreatedAt.After(status.LastSnapshot.CreatedAt)) {
		status.LastSnapshot = &snapshots[0]
	}
	return &status, nil
}

func nearCapacity(used, limit int64) bool {
	return limit > 0 && used >= limit-limit/10
}

func (s *Store) kindContentBytes(ctx context.Context, kind string) (int64, error) {
	var used int64
	if kind != mcpcontract.RecallPrivateNoteKind {
		err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(length(CAST(f.body AS BLOB))),0)
			FROM entry_search f JOIN entries e ON e.id=f.id
			WHERE e.kind=? OR (?=? AND e.kind=?)`,
			kind, kind, mcpcontract.RecallDocumentKind, mcpcontract.RecallMarkdownKind).Scan(&used)
		return used, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,revision FROM private_notes WHERE deleted=0")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry PrivateEntry
		if err := rows.Scan(&entry.ID, &entry.Revision); err != nil {
			return 0, err
		}
		size, err := s.privateNoteBytes(entry)
		if err != nil {
			return 0, err
		}
		used += size
	}
	return used, rows.Err()
}

func (s *Store) privateNoteBytes(entry PrivateEntry) (int64, error) {
	info, err := os.Stat(s.privateVersion(entry))
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (s *Store) diskUsage(ctx context.Context) (StorageStatus, error) {
	var usage StorageStatus
	index := filepath.Join(s.root, "index") + string(os.PathSeparator)
	snapshots := filepath.Join(s.root, "snapshots") + string(os.PathSeparator)
	err := filepath.WalkDir(s.root, func(name string, item fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !item.Type().IsRegular() {
			return nil
		}
		info, err := item.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		size := info.Size()
		usage.StorageBytes += size
		switch {
		case strings.HasPrefix(name, index):
			usage.IndexBytes += size
		case strings.HasPrefix(name, snapshots):
			usage.SnapshotBytes += size
		}
		return nil
	})
	return usage, err
}
