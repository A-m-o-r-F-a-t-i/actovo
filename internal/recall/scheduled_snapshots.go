package recall

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"filippo.io/age"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

func (s *Store) scheduleSnapshots(ctx context.Context, policy config.RecallSnapshotSettings) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			if err := s.runScheduledSnapshot(ctx, policy, time.Now().UTC()); err != nil && ctx.Err() == nil {
				slog.Warn("Recall scheduled snapshot failed", "error", err)
			}
			if policy.BackupDirectory != "" && ctx.Err() == nil {
				if err := s.backUpLatestSnapshot(ctx, policy); err != nil && !errors.Is(err, ErrAuthorityFrozen) && ctx.Err() == nil {
					slog.Warn("Recall scheduled backup failed", "error", err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func (s *Store) backUpLatestSnapshot(ctx context.Context, policy config.RecallSnapshotSettings) error {
	if err := s.requireWritable(); err != nil {
		return err
	}
	recipient, err := age.ParseX25519Recipient(policy.BackupRecipient)
	if err != nil {
		return errors.New("invalid scheduled Recall backup recipient")
	}
	lockCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	unlock, err := filelock.Acquire(lockCtx, filepath.Join(s.root, "scheduled-backup.lock"))
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	base := filepath.Join(s.root, "snapshots", "scheduled")
	root, err := os.OpenRoot(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	snapshots, err := s.listSnapshots(ctx, root)
	if err != nil || len(snapshots) == 0 {
		return err
	}
	latest := snapshots[0]
	_, err = s.encryptSnapshot(ctx, filepath.Join(base, latest.ID), latest, policy.BackupDirectory, recipient, true)
	return err
}

func (s *Store) runScheduledSnapshot(ctx context.Context, policy config.RecallSnapshotSettings, now time.Time) error {
	if !s.mu.TryLock() {
		return nil
	}
	defer s.mu.Unlock()
	lockCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	release, err := filelock.Acquire(lockCtx, filepath.Join(s.root, "write.lock"))
	cancel()
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	if err := s.requireWritable(); err != nil {
		if errors.Is(err, ErrAuthorityFrozen) {
			return nil
		}
		return err
	}
	revision, err := s.Revision(ctx)
	if err != nil || revision == 0 {
		return err
	}
	base := filepath.Join(s.root, "snapshots", "scheduled")
	if err := os.Mkdir(base, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return err
	}
	defer root.Close()
	scheduled, err := root.OpenRoot(filepath.Join("snapshots", "scheduled"))
	if err != nil {
		return err
	}
	defer scheduled.Close()
	snapshots, err := s.listSnapshots(ctx, scheduled)
	if err != nil {
		return err
	}
	interval := time.Duration(policy.IntervalHours) * time.Hour
	if len(snapshots) == 0 || revision > snapshots[0].StoreRevision && now.Sub(snapshots[0].CreatedAt) >= interval {
		if limit := s.capacity.MaxStorageBytes; limit > 0 {
			used, err := s.diskUsage(ctx)
			if err != nil {
				return err
			}
			snapshotReserve := used.StorageBytes - used.SnapshotBytes + recallIndexWriteReserve
			if used.StorageBytes > limit-snapshotReserve {
				return ErrStorageQuota
			}
		}
		snapshot, err := s.snapshotLocked(ctx, base, false)
		if err != nil {
			return err
		}
		snapshots = append([]Snapshot{*snapshot}, snapshots...)
	}
	for _, snapshot := range snapshots[min(len(snapshots), int(policy.Keep)):] {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := scheduled.RemoveAll(snapshot.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) listSnapshots(ctx context.Context, root *os.Root) ([]Snapshot, error) {
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var snapshots []Snapshot
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() || !validRecallID(entry.Name()) {
			continue
		}
		manifest, err := root.Open(filepath.Join(entry.Name(), "manifest.json"))
		if err != nil {
			return nil, err
		}
		var saved struct {
			Snapshot
			Transfer bool `json:"transfer"`
		}
		err = json.NewDecoder(manifest).Decode(&saved)
		closeErr := manifest.Close()
		if err != nil || closeErr != nil {
			return nil, errors.Join(err, closeErr)
		}
		if saved.ID == entry.Name() && saved.Authority == s.Authority && !saved.Transfer && !saved.CreatedAt.IsZero() {
			snapshots = append(snapshots, saved.Snapshot)
		}
	}
	slices.SortFunc(snapshots, func(a, b Snapshot) int {
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return snapshots, nil
}
