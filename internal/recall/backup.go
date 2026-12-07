package recall

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
)

type Backup struct {
	Transfer
	Path string `json:"backup_path"`
}

type BackupRestoreOptions struct {
	ImportOptions
	IdentityFile string
	Preview      bool
}

func (s *Store) ExportBackup(ctx context.Context, directory, recipientKey string) (Backup, error) {
	recipient, err := age.ParseX25519Recipient(recipientKey)
	if err != nil {
		return Backup{}, errors.New("invalid Recall backup recipient")
	}
	directory, err = filepath.Abs(directory)
	if err != nil {
		return Backup{}, err
	}
	staging, err := os.MkdirTemp(filepath.Join(s.root, "exports"), ".backup-")
	if err != nil {
		return Backup{}, err
	}
	defer os.RemoveAll(staging)
	snapshot, err := s.snapshot(ctx, staging)
	if err != nil {
		return Backup{}, err
	}
	return s.encryptSnapshot(ctx, filepath.Join(staging, snapshot.ID), *snapshot, directory, recipient, false)
}

func (s *Store) encryptSnapshot(ctx context.Context, sourcePath string, snapshot Snapshot, directory string, recipient *age.X25519Recipient, scheduled bool) (Backup, error) {
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		return Backup{}, err
	}
	defer source.Close()
	manifestBytes, err := source.ReadFile("manifest.json")
	if err != nil {
		return Backup{}, err
	}
	var manifest snapshotManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return Backup{}, err
	}
	if manifest.Snapshot != snapshot {
		return Backup{}, errors.New("Recall backup snapshot differs from its manifest")
	}
	manifestDigest := fmt.Sprintf("%x", sha256.Sum256(manifestBytes))
	targetPath := filepath.Join(directory, "actovo-recall-"+snapshot.ID+".tar.age")
	digestPath := targetPath + ".manifest-sha256"
	result := Backup{Transfer: Transfer{Snapshot: snapshot, ManifestDigest: manifestDigest}, Path: targetPath}
	if scheduled {
		info, err := os.Stat(targetPath)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			if info, err := os.Stat(digestPath); err == nil && info.Mode().IsRegular() && info.Size() == 65 {
				if digest, err := os.ReadFile(digestPath); err == nil && strings.TrimSpace(string(digest)) == manifestDigest {
					return result, s.rememberBackup(ctx, snapshot)
				}
			}
		}
	}
	target, err := os.CreateTemp(directory, ".actovo-recall-*.age")
	if err != nil {
		return Backup{}, err
	}
	defer os.Remove(target.Name())
	defer target.Close()
	ciphertext, err := age.Encrypt(target, recipient)
	if err != nil {
		return Backup{}, err
	}
	tape := tar.NewWriter(ciphertext)
	for _, file := range append(manifest.Files, snapshotFile{Path: "manifest.json", Digest: manifestDigest}) {
		if err := packSnapshotFile(ctx, source, tape, file); err != nil {
			return Backup{}, err
		}
	}
	if err := errors.Join(tape.Close(), ciphertext.Close(), target.Sync(), target.Close()); err != nil {
		return Backup{}, err
	}
	if err := os.Rename(target.Name(), targetPath); err != nil {
		return Backup{}, err
	}
	if err := atomicfile.Write(digestPath, []byte(manifestDigest+"\n"), 0600); err != nil {
		return result, fmt.Errorf("encrypted backup saved to %s; recording its manifest digest: %w", targetPath, err)
	}
	if err := s.rememberBackup(ctx, snapshot); err != nil {
		return result, fmt.Errorf("encrypted backup saved to %s; recording its status: %w", targetPath, err)
	}
	return result, nil
}

func (s *Store) rememberBackup(ctx context.Context, snapshot Snapshot) error {
	filename := filepath.Join(s.root, "last-backup.json")
	unlock, err := filelock.Acquire(ctx, filename+".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if raw, err := os.ReadFile(filename); err == nil {
		var previous Snapshot
		if json.Unmarshal(raw, &previous) == nil && previous.Authority == snapshot.Authority && !previous.CreatedAt.Before(snapshot.CreatedAt) {
			return nil
		}
	}
	return writeJSON(filename, snapshot)
}

func packSnapshotFile(ctx context.Context, source *os.Root, tape *tar.Writer, entry snapshotFile) error {
	file, err := source.Open(entry.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("Recall snapshot contains a non-regular entry")
	}
	if err := tape.WriteHeader(&tar.Header{Name: entry.Path, Typeflag: tar.TypeReg, Mode: 0600, Size: info.Size()}); err != nil {
		return err
	}
	digest := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tape, digest), backupReader{ctx, file}); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != entry.Digest {
		return errors.New("Recall snapshot changed during backup")
	}
	return nil
}

func RestoreBackup(ctx context.Context, stateRoot, archivePath string, options BackupRestoreOptions) (Snapshot, error) {
	key, err := os.ReadFile(options.IdentityFile)
	if err != nil {
		return Snapshot{}, err
	}
	identity, err := age.ParseX25519Identity(strings.TrimSpace(string(key)))
	if err != nil {
		return Snapshot{}, errors.New("invalid Recall backup identity")
	}
	archive, err := os.Open(archivePath)
	if err != nil {
		return Snapshot{}, err
	}
	defer archive.Close()
	decrypted, err := age.Decrypt(backupReader{ctx, archive}, identity)
	if err != nil {
		return Snapshot{}, err
	}
	stage, err := os.MkdirTemp("", ".actovo-recall-restore-")
	if err != nil {
		return Snapshot{}, err
	}
	defer os.RemoveAll(stage)
	root, err := os.OpenRoot(stage)
	if err != nil {
		return Snapshot{}, err
	}
	err = unpackSnapshot(root, decrypted)
	if err := errors.Join(err, root.Close()); err != nil {
		return Snapshot{}, err
	}
	return importSnapshot(ctx, stateRoot, stage, options.ImportOptions, true, options.Preview)
}

func unpackSnapshot(root *os.Root, decrypted io.Reader) error {
	tape := tar.NewReader(decrypted)
	for {
		header, err := tape.Next()
		if errors.Is(err, io.EOF) {
			// Authenticate the final age chunk even after the tar end marker.
			_, err = io.Copy(io.Discard, decrypted)
			return err
		}
		if err != nil {
			return err
		}
		name, err := filepath.Localize(header.Name)
		if err != nil || header.Typeflag != tar.TypeReg || header.Name != "manifest.json" && !allowedSnapshotFile(header.Name) {
			return errors.New("invalid encrypted Recall snapshot entry")
		}
		if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(file, tape)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
}

type backupReader struct {
	ctx context.Context
	src io.Reader
}

func (r backupReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}
