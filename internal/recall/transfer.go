package recall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

var ErrAuthorityFrozen = errors.New("RECALL_AUTHORITY_FROZEN")

type snapshotFile struct {
	Path   string `json:"path"`
	Digest string `json:"sha256"`
}

type snapshotManifest struct {
	Snapshot
	Transfer bool           `json:"transfer"`
	Files    []snapshotFile `json:"files"`
}

type Transfer struct {
	Snapshot
	ManifestDigest string `json:"manifest_sha256"`
}

type ImportOptions struct {
	ManifestDigest string
	PrivateKeyFile string
	Recovery       bool
}

func (s *Store) frozenTransfer() (*Transfer, error) {
	raw, err := os.ReadFile(filepath.Join(s.root, "frozen-transfer.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var transfer Transfer
	if err := json.Unmarshal(raw, &transfer); err != nil {
		return nil, err
	}
	if !validRecallID(transfer.ID) || transfer.Authority != s.Authority || transfer.ManifestDigest == "" {
		return nil, errors.New("invalid Recall transfer record")
	}
	return &transfer, nil
}

func (s *Store) requireWritable() error {
	transfer, err := s.frozenTransfer()
	if err != nil {
		return err
	}
	if transfer != nil {
		return ErrAuthorityFrozen
	}
	return nil
}

// FreezeForTransfer serializes with writers in every Core and leaves an archive readable.
func (s *Store) FreezeForTransfer(ctx context.Context) (*Transfer, error) {
	resolve, err := filelock.Acquire(ctx, filepath.Join(s.root, "inbox-resolution.lock"))
	if err != nil {
		return nil, err
	}
	defer resolve()
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := filelock.Acquire(ctx, filepath.Join(s.root, "write.lock"))
	if err != nil {
		return nil, err
	}
	defer release()
	if current, err := s.frozenTransfer(); err != nil || current != nil {
		return current, err
	}
	snapshot, err := s.snapshotLocked(ctx, filepath.Join(s.root, "snapshots"), true)
	if err != nil {
		return nil, err
	}
	manifest, err := os.ReadFile(filepath.Join(s.root, "snapshots", snapshot.ID, "manifest.json"))
	if err != nil {
		return nil, err
	}
	result := &Transfer{Snapshot: *snapshot, ManifestDigest: fmt.Sprintf("%x", sha256.Sum256(manifest))}
	if err := writeJSON(filepath.Join(s.root, "frozen-transfer.json"), result); err != nil {
		return nil, err
	}
	return result, nil
}

func snapshotContents(ctx context.Context, root string) ([]snapshotFile, error) {
	files := []snapshotFile{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		file, err := os.Open(name)
		if err != nil {
			return err
		}
		digest := sha256.New()
		_, readErr := io.Copy(digest, file)
		if err := errors.Join(readErr, file.Close()); err != nil {
			return err
		}
		files = append(files, snapshotFile{Path: filepath.ToSlash(rel), Digest: hex.EncodeToString(digest.Sum(nil))})
		return nil
	})
	return files, err
}

// ImportSnapshot publishes a validated new authority only after content and index verification.
func ImportSnapshot(ctx context.Context, stateRoot, snapshotPath string, options ImportOptions) (Snapshot, error) {
	return importSnapshot(ctx, stateRoot, snapshotPath, options, false, false)
}

func importSnapshot(ctx context.Context, stateRoot, snapshotPath string, options ImportOptions, backup, preview bool) (Snapshot, error) {
	source, err := os.OpenRoot(snapshotPath)
	if err != nil {
		return Snapshot{}, err
	}
	defer source.Close()
	file, err := source.Open("manifest.json")
	if err != nil {
		return Snapshot{}, err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, 32<<20))
	if err := errors.Join(readErr, file.Close()); err != nil {
		return Snapshot{}, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	if !strings.EqualFold(options.ManifestDigest, digest) {
		return Snapshot{}, errors.New("Recall manifest digest differs from the supplied digest")
	}
	var manifest snapshotManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Snapshot{}, err
	}
	if manifest.SchemaVersion < 0 || manifest.SchemaVersion > 1 || !validRecallID(manifest.ID) || !validRecallID(manifest.Authority.ID) ||
		manifest.Epoch == 0 || manifest.Epoch == math.MaxUint64 || !backup && !options.Recovery && !manifest.Transfer {
		return Snapshot{}, errors.New("invalid Recall migration snapshot")
	}
	destination := filepath.Join(stateRoot, "recall")
	stageRoot := ""
	if !preview {
		unlock, err := filelock.Acquire(ctx, filepath.Join(stateRoot, "recall-initialize.lock"))
		if err != nil {
			return Snapshot{}, err
		}
		defer unlock()
		if _, err := os.Lstat(destination); err == nil {
			return Snapshot{}, errors.New("destination already contains a Recall store")
		} else if !errors.Is(err, os.ErrNotExist) {
			return Snapshot{}, err
		}
		stageRoot = stateRoot
	}
	stage, err := os.MkdirTemp(stageRoot, ".recall-import-")
	if err != nil {
		return Snapshot{}, err
	}
	defer os.RemoveAll(stage)
	if err := stageSnapshot(ctx, source, stage, manifest); err != nil {
		return Snapshot{}, err
	}
	if preview {
		err := verifyImportedStore(ctx, stage, manifest.Snapshot, options.PrivateKeyFile)
		return manifest.Snapshot, err
	}
	name, _ := os.Hostname()
	result := manifest.Snapshot
	result.Epoch++
	result.DeviceName = name
	if options.Recovery {
		result.Authority.ID, err = randomID()
		if err != nil {
			return Snapshot{}, err
		}
	}
	if err := verifyImportedStore(ctx, stage, result, options.PrivateKeyFile); err != nil {
		return Snapshot{}, err
	}
	if err := writeJSON(filepath.Join(stage, "authority.json"), result.Authority); err != nil {
		return Snapshot{}, err
	}
	return result, os.Rename(stage, destination)
}

func stageSnapshot(ctx context.Context, source *os.Root, destination string, manifest snapshotManifest) error {
	for _, file := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := filepath.Localize(file.Path)
		if err != nil || !allowedSnapshotFile(file.Path) {
			return errors.New("invalid Recall snapshot path")
		}
		if err := copySnapshotEntry(source, name, filepath.Join(destination, name), file.Digest); err != nil {
			return err
		}
	}
	raw, err := os.ReadFile(filepath.Join(destination, "authority.json"))
	if err != nil {
		return err
	}
	var authority Authority
	if err := json.Unmarshal(raw, &authority); err != nil || authority != manifest.Authority {
		return errors.New("Recall snapshot authority differs from its manifest")
	}
	return nil
}

func allowedSnapshotFile(name string) bool {
	folder, _, nested := strings.Cut(name, "/")
	return name == "authority.json" || name == "index/recall.db" || nested &&
		(folder == "documents" || folder == "cards" || folder == "journal" && name != "journal/pending.json" ||
			folder == "private-notes" && filepath.Ext(name) == ".age")
}

func copySnapshotEntry(source *os.Root, name, destination, expected string) error {
	info, err := source.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("Recall snapshot entry is not a regular file: %s", name)
	}
	input, err := source.Open(name)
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
	digest := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(output, digest), input)
	if err := errors.Join(copyErr, output.Sync(), output.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected {
		return fmt.Errorf("Recall snapshot entry differs from its manifest: %s", name)
	}
	return nil
}

func verifyImportedStore(ctx context.Context, stage string, result Snapshot, key string) (err error) {
	index := filepath.Join(stage, "index", "recall.db")
	if _, err := os.Stat(index); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", index)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	store := &Store{Authority: result.Authority, root: stage, db: db}
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("invalid Recall snapshot index")
	}
	if rev, err := store.Revision(ctx); err != nil || rev != result.StoreRevision {
		return errors.New("Recall snapshot index revision differs from its manifest")
	}
	if err := store.verifyEntries(ctx); err != nil {
		return err
	}
	if err := verifyEncryptedVersions(stage, key); err != nil {
		return err
	}
	return store.Reindex(ctx)
}

func clearTransferredIndex(ctx context.Context, index string) (err error) {
	db, err := sql.Open("sqlite", index)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	// Remote task caches and request receipts belong to credentials on the old host.
	_, err = db.ExecContext(ctx, "DELETE FROM task_directory; DELETE FROM task_directory_revoked; DELETE FROM write_receipts; VACUUM;")
	return err
}

func (s *Store) verifyEntries(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT id,kind,revision FROM entries")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.ID, &entry.Kind, &entry.Revision); err != nil {
			return err
		}
		if !validRecallID(entry.ID) || entry.Revision == 0 {
			return errors.New("invalid Recall entry identity")
		}
		content, err := os.ReadFile(s.contentPath(entry))
		if err != nil {
			return err
		}
		version, err := os.ReadFile(s.versionPath(entry))
		if err != nil || !bytes.Equal(content, version) {
			return errors.New("Recall entry differs from its recorded revision")
		}
	}
	return rows.Err()
}

func verifyEncryptedVersions(stage, key string) error {
	entries, err := os.ReadDir(filepath.Join(stage, "private-notes"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(key)
	if err != nil {
		return ErrPrivateKeyUnavailable
	}
	identity, err := age.ParseX25519Identity(strings.TrimSpace(string(raw)))
	if err != nil {
		return ErrPrivateKeyUnavailable
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(stage, "private-notes", entry.Name()))
		if err != nil {
			return err
		}
		reader, err := age.Decrypt(bytes.NewReader(data), identity)
		if err != nil {
			return errors.New("private note cannot be decrypted on the new Recall host")
		}
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return err
		}
	}
	return nil
}
