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
	if !validRecallID(snapshot.ID) {
		return Backup{}, errors.New("invalid Recall backup snapshot ID")
	}
	destination, err := os.OpenRoot(directory)
	if err != nil {
		return Backup{}, err
	}
	defer destination.Close()
	manifestDigest := fmt.Sprintf("%x", sha256.Sum256(manifestBytes))
	targetName := "actovo-recall-" + snapshot.ID + ".tar.age"
	digestName := targetName + ".manifest-sha256"
	targetPath := filepath.Join(directory, targetName)
	result := Backup{Transfer: Transfer{Snapshot: snapshot, ManifestDigest: manifestDigest}, Path: targetPath}
	if scheduled {
		info, err := destination.Lstat(targetName)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			if digest, err := readBackupFile(destination, digestName, 65); err == nil &&
				len(digest) == 65 && strings.TrimSpace(string(digest)) == manifestDigest {
				return result, s.rememberBackup(ctx, snapshot)
			}
		}
	}
	temporary, target, err := openBackupTemporary(destination)
	if err != nil {
		return Backup{}, err
	}
	defer destination.Remove(temporary)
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
	if err := destination.Rename(temporary, targetName); err != nil {
		return Backup{}, err
	}
	if err := writeBackupDigest(destination, digestName, manifestDigest); err != nil {
		return result, fmt.Errorf("encrypted backup saved to %s; recording its manifest digest: %w", targetPath, err)
	}
	if err := s.rememberBackup(ctx, snapshot); err != nil {
		return result, fmt.Errorf("encrypted backup saved to %s; recording its status: %w", targetPath, err)
	}
	return result, nil
}

func openBackupTemporary(root *os.Root) (string, *os.File, error) {
	id, err := randomID()
	if err != nil {
		return "", nil, err
	}
	name := ".actovo-recall-" + id + ".partial"
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	return name, file, err
}

func writeBackupDigest(root *os.Root, name, digest string) error {
	temp, file, err := openBackupTemporary(root)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	_, err = io.WriteString(file, digest+"\n")
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return root.Rename(temp, name)
}

func openBackupRegularFile(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("Recall backup input must be a regular file")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	current, err := file.Stat()
	if err == nil && !os.SameFile(info, current) {
		err = errors.New("Recall backup input changed while opening")
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func readBackupFile(root *os.Root, name string, limit int64) ([]byte, error) {
	file, err := openBackupRegularFile(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(data)) > limit {
		return nil, errors.New("Recall backup metadata exceeds its size limit")
	}
	return data, err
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
	keyDirectory, err := os.OpenRoot(filepath.Dir(options.IdentityFile))
	if err != nil {
		return Snapshot{}, err
	}
	key, keyErr := readBackupFile(keyDirectory, filepath.Base(options.IdentityFile), 1024)
	if err := errors.Join(keyErr, keyDirectory.Close()); err != nil {
		return Snapshot{}, err
	}
	identity, err := age.ParseX25519Identity(strings.TrimSpace(string(key)))
	if err != nil {
		return Snapshot{}, errors.New("invalid Recall backup identity")
	}
	archiveDirectory, err := os.OpenRoot(filepath.Dir(archivePath))
	if err != nil {
		return Snapshot{}, err
	}
	defer archiveDirectory.Close()
	archive, err := openBackupRegularFile(archiveDirectory, filepath.Base(archivePath))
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
