package snapshot

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/securepath"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

const DefaultUndoHistoryLimit = 50
const maxUndoFileBytes = 64 << 20

// UndoFileItem 描述单次操作中涉及的一个文件快照状态。
type UndoFileItem struct {
	Path           string      `json:"path"`
	ExistedBefore  bool        `json:"existed_before"`
	BackupBlobPath string      `json:"backup_blob_path,omitempty"`
	BeforeSHA256   string      `json:"before_sha256,omitempty"`
	AfterSHA256    string      `json:"after_sha256,omitempty"`
	Action         string      `json:"action"` // create | modify | delete | move
	MoveFrom       string      `json:"move_from,omitempty"`
	BeforeMode     os.FileMode `json:"before_mode,omitempty"`
	Restored       bool        `json:"restored,omitempty"`
}

// UndoEntry 描述一次可撤销的文件变更批次。
type UndoEntry struct {
	ID             string         `json:"id"`
	ConversationID string         `json:"conversation_id,omitempty"`
	CallID         string         `json:"call_id,omitempty"`
	WorkspaceRoot  string         `json:"workspace_root"`
	Operation      string         `json:"operation"`
	Timestamp      time.Time      `json:"timestamp"`
	Files          []UndoFileItem `json:"files"`
	Undone         bool           `json:"undone"`
}

// UndoFileInput 是调用方在提交文件变更后传入的原始快照内容。
type UndoFileInput struct {
	Path          string
	ExistedBefore bool
	BeforeContent []byte
	AfterContent  []byte
	Action        string
	MoveFrom      string
	BeforeMode    os.FileMode
}

// UndoStore 管理持久化文件快照栈，采用内容寻址去重与 JSONL 索引。
type UndoStore struct {
	mu       sync.Mutex
	rootDir  string
	blobsDir string
	index    string
	trashDir string
	limit    int
}

func NewUndoStore(coreHome string, limit int) *UndoStore {
	if limit <= 0 {
		limit = DefaultUndoHistoryLimit
	}
	root := filepath.Join(coreHome, "undo")
	return &UndoStore{
		rootDir:  root,
		blobsDir: filepath.Join(root, "blobs"),
		index:    filepath.Join(root, "index.jsonl"),
		trashDir: filepath.Join(coreHome, "trash"),
		limit:    limit,
	}
}

func (s *UndoStore) Record(conversationID, callID, workspaceRoot, operation string, files []UndoFileInput) (UndoEntry, error) {
	if s == nil || len(files) == 0 {
		return UndoEntry{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordLocked(conversationID, callID, workspaceRoot, operation, files)
}

func (s *UndoStore) recordLocked(conversationID, callID, workspaceRoot, operation string, files []UndoFileInput) (UndoEntry, error) {
	if err := os.MkdirAll(s.blobsDir, 0o700); err != nil {
		return UndoEntry{}, fmt.Errorf("create undo blobs dir: %w", err)
	}

	items := make([]UndoFileItem, 0, len(files))
	for _, f := range files {
		if _, err := undoRelativePath(workspaceRoot, f.Path); err != nil {
			return UndoEntry{}, err
		}
		if f.MoveFrom != "" {
			if _, err := undoRelativePath(workspaceRoot, f.MoveFrom); err != nil {
				return UndoEntry{}, err
			}
		}
		item := UndoFileItem{
			Path:          f.Path,
			ExistedBefore: f.ExistedBefore,
			Action:        f.Action,
			MoveFrom:      f.MoveFrom,
			BeforeMode:    f.BeforeMode.Perm(),
		}
		if f.ExistedBefore {
			sum := sha256Hex(f.BeforeContent)
			item.BeforeSHA256 = sum
			blobPath := filepath.Join(s.blobsDir, sum)
			if _, err := os.Stat(blobPath); errors.Is(err, os.ErrNotExist) {
				if writeErr := atomicfile.Write(blobPath, f.BeforeContent, 0o600); writeErr != nil {
					return UndoEntry{}, fmt.Errorf("write undo blob: %w", writeErr)
				}
			}
			item.BackupBlobPath = blobPath
		}
		if len(f.AfterContent) > 0 || f.Action == "create" || f.Action == "modify" {
			item.AfterSHA256 = sha256Hex(f.AfterContent)
		}
		items = append(items, item)
	}

	entry := UndoEntry{
		ID:             newUndoID(),
		ConversationID: conversationID,
		CallID:         callID,
		WorkspaceRoot:  workspaceRoot,
		Operation:      operation,
		Timestamp:      time.Now().UTC(),
		Files:          items,
	}

	entries, err := s.loadEntriesLocked()
	if err != nil {
		return UndoEntry{}, err
	}
	entries = append(entries, entry)
	if len(entries) > s.limit {
		entries = entries[len(entries)-s.limit:]
	}
	if err := s.saveEntriesLocked(entries); err != nil {
		return UndoEntry{}, err
	}
	return entry, nil
}

// ReplaceFile 提交已核对的工作区文件，同时将原始内容写入撤销历史。
func (s *UndoStore) ReplaceFile(ctx context.Context, conversationID, callID, workspaceRoot, operation, relative string, before, after []byte) (UndoEntry, bool, error) {
	if s == nil || len(before) > maxUndoFileBytes || len(after) > maxUndoFileBytes {
		return UndoEntry{}, false, errors.New("document replacement requires a supported undo snapshot")
	}
	if _, err := undoRelativePath(workspaceRoot, filepath.Join(workspaceRoot, relative)); err != nil || !filepath.IsLocal(relative) || relative == "." {
		return UndoEntry{}, false, errors.New("document replacement requires a relative workspace file")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := openUndoRoot(workspaceRoot)
	if err != nil {
		return UndoEntry{}, false, err
	}
	defer root.Close()
	current, exists, err := readUndoTarget(root, relative)
	if err != nil {
		return UndoEntry{}, false, err
	}
	if !exists || !bytes.Equal(current, before) {
		return UndoEntry{}, false, errors.New("document changed after inspection")
	}
	if bytes.Equal(before, after) {
		return UndoEntry{}, false, nil
	}
	info, err := root.Lstat(relative)
	if err != nil {
		return UndoEntry{}, false, err
	}
	if err := ctx.Err(); err != nil {
		return UndoEntry{}, false, err
	}
	if err := restoreUndoFile(ctx, root, relative, before, after, info.Mode().Perm(), true, true); err != nil {
		return UndoEntry{}, false, err
	}
	entry, err := s.recordLocked(conversationID, callID, workspaceRoot, operation, []UndoFileInput{{
		Path: filepath.Join(workspaceRoot, relative), ExistedBefore: true, BeforeContent: before,
		AfterContent: after, Action: "modify", BeforeMode: info.Mode(),
	}})
	return entry, true, err
}

func (s *UndoStore) List(workspaceRoot string, limit int) ([]UndoEntry, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := s.loadEntriesLocked()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > s.limit {
		limit = s.limit
	}
	wsNorm := strings.TrimSpace(workspaceRoot)
	out := make([]UndoEntry, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		if wsNorm != "" && !strings.EqualFold(filepath.Clean(entries[i].WorkspaceRoot), filepath.Clean(wsNorm)) {
			continue
		}
		out = append(out, entries[i])
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *UndoStore) ListJSON(workspaceRoot string, limit int) (any, error) {
	return s.List(workspaceRoot, limit)
}

func (s *UndoStore) RollbackJSON(entryID string, targetPaths []string, force bool) (any, []string, error) {
	return s.Rollback(entryID, targetPaths, force)
}

func (s *UndoStore) PreviewDiff(entryID string) (string, error) {
	if s == nil {
		return "", errors.New("undo store not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, _, err := s.findEntryLocked(entryID)
	if err != nil {
		return "", err
	}
	root, err := openUndoRoot(entry.WorkspaceRoot)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var b strings.Builder
	for _, f := range entry.Files {
		relative, err := undoRelativePath(entry.WorkspaceRoot, f.Path)
		if err != nil {
			return "", err
		}
		before, err := s.readUndoBlob(f)
		if err != nil {
			return "", err
		}
		current, _, err := readUndoTarget(root, relative)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "--- %s (before: %s)\n+++ %s (current)\n", f.Path, f.Action, f.Path)
		if !utf8.Valid(before) || !utf8.Valid(current) || bytes.IndexByte(before, 0) >= 0 || bytes.IndexByte(current, 0) >= 0 {
			fmt.Fprintf(&b, "Binary content: %d → %d bytes\n", len(before), len(current))
			continue
		}
		b.WriteString(simpleLineDiff(string(before), string(current)))
	}
	return b.String(), nil
}

func (s *UndoStore) Rollback(entryID string, targetPaths []string, force bool) (UndoEntry, []string, error) {
	if s == nil {
		return UndoEntry{}, nil, errors.New("undo store not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := s.loadEntriesLocked()
	if err != nil {
		return UndoEntry{}, nil, err
	}
	idx := -1
	for i := range entries {
		if entries[i].ID == entryID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return UndoEntry{}, nil, fmt.Errorf("undo entry not found: %s", entryID)
	}
	entry := &entries[idx]
	if entry.Undone {
		return *entry, nil, nil
	}
	root, err := openUndoRoot(entry.WorkspaceRoot)
	if err != nil {
		return UndoEntry{}, nil, err
	}
	defer root.Close()

	filter := map[string]struct{}{}
	for _, p := range targetPaths {
		if clean := strings.TrimSpace(p); clean != "" {
			filter[filepath.Clean(clean)] = struct{}{}
		}
	}

	type restoration struct {
		index      int
		source     string
		moveTarget string
		before     []byte
		current    []byte
		exists     bool
	}
	var operations []restoration
	// 先核对整批路径和内容，遇到已知冲突时保留全部当前文件。
	for i := len(entry.Files) - 1; i >= 0; i-- {
		item := entry.Files[i]
		if item.Restored {
			continue
		}
		if len(filter) > 0 {
			if _, ok := filter[filepath.Clean(item.Path)]; !ok {
				continue
			}
		}
		relative, err := undoRelativePath(entry.WorkspaceRoot, item.Path)
		if err != nil {
			return *entry, nil, err
		}
		current, exists, err := readUndoTarget(root, relative)
		if err != nil {
			return *entry, nil, err
		}
		if !force && (item.AfterSHA256 != "" && (!exists || sha256Hex(current) != item.AfterSHA256) ||
			item.Action == "delete" && exists) {
			return *entry, nil, fmt.Errorf("file %s was modified after snapshot (use force=true to overwrite)", item.Path)
		}
		step := restoration{index: i, source: relative, current: current, exists: exists}
		if item.Action == "move" && item.MoveFrom != "" {
			step.moveTarget, err = undoRelativePath(entry.WorkspaceRoot, item.MoveFrom)
			if err != nil {
				return *entry, nil, err
			}
			if _, present, err := readUndoTarget(root, step.moveTarget); err != nil || present || !exists {
				return *entry, nil, fmt.Errorf("cannot restore moved file %s", item.Path)
			}
		} else {
			step.before, err = s.readUndoBlob(item)
			if err != nil {
				return *entry, nil, err
			}
		}
		operations = append(operations, step)
	}

	restored := make([]string, 0, len(operations))
	for _, step := range operations {
		item := &entry.Files[step.index]
		current, exists, err := readUndoTarget(root, step.source)
		if err != nil || exists != step.exists || sha256Hex(current) != sha256Hex(step.current) {
			return *entry, restored, fmt.Errorf("file %s changed while preparing undo", item.Path)
		}
		destination := item.Path
		switch {
		case step.moveTarget != "":
			destination = item.MoveFrom
			if err = root.MkdirAll(filepath.Dir(step.moveTarget), 0o755); err == nil {
				err = root.Link(step.source, step.moveTarget)
				if err == nil {
					err = root.Remove(step.source)
				}
			}
		default:
			err = restoreUndoFile(context.Background(), root, step.source, current, step.before, item.BeforeMode, exists, item.ExistedBefore)
		}
		if err != nil {
			return *entry, restored, fmt.Errorf("restore %s: %w", destination, err)
		}
		item.Restored = true
		restored = append(restored, destination)
		entry.Undone = true
		for _, file := range entry.Files {
			entry.Undone = entry.Undone && file.Restored
		}
		if err := s.saveEntriesLocked(entries); err != nil {
			return *entry, restored, err
		}
	}
	return *entry, restored, nil
}

func undoRelativePath(root, path string) (string, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) || workspace.ValidatePathSafety(root) != nil || workspace.ValidatePathSafety(path) != nil {
		return "", errors.New("undo requires absolute local paths")
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("undo target is outside workspace: %s", path)
	}
	return rel, nil
}

func openUndoRoot(path string) (*os.Root, error) {
	if !filepath.IsAbs(path) || workspace.ValidatePathSafety(path) != nil {
		return nil, errors.New("undo workspace must be an absolute local path")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if relative, err := filepath.Rel(path, resolved); err != nil || relative != "." {
		return nil, errors.New("undo workspace no longer resolves to its recorded path")
	}
	return os.OpenRoot(path)
}

func readUndoTarget(root *os.Root, relative string) ([]byte, bool, error) {
	file, info, err := securepath.OpenRegularAt(root, relative)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	if info.Size() > maxUndoFileBytes {
		return nil, false, errors.New("undo target exceeds the snapshot size limit")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxUndoFileBytes+1))
	if len(data) > maxUndoFileBytes {
		return nil, false, errors.New("undo target exceeds the snapshot size limit")
	}
	return data, true, err
}

func (s *UndoStore) readUndoBlob(item UndoFileItem) ([]byte, error) {
	if !item.ExistedBefore {
		return nil, nil
	}
	if raw, err := hex.DecodeString(item.BeforeSHA256); err != nil || len(raw) != sha256.Size {
		return nil, errors.New("invalid undo blob digest")
	}
	data, err := securepath.ReadRegular(s.blobsDir, item.BeforeSHA256, maxUndoFileBytes)
	if err == nil && sha256Hex(data) != item.BeforeSHA256 {
		err = errors.New("undo blob contents do not match the recorded digest")
	}
	return data, err
}

func restoreUndoFile(ctx context.Context, root *os.Root, path string, expected, data []byte, mode os.FileMode, exists, restore bool) error {
	dir := filepath.Dir(path)
	var temporary string
	if restore {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if mode == 0 {
			mode = 0o644
		}
		temporary = filepath.Join(dir, ".actovo-"+newUndoID())
		file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		defer root.Remove(temporary)
		_, writeErr := file.Write(data)
		if err := errors.Join(writeErr, file.Chmod(mode), file.Sync(), file.Close()); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !exists {
		if restore {
			return root.Link(temporary, path)
		}
		return nil
	}

	// 先保留被替换的文件，再核对内容；安装使用不覆盖现有目标的链接操作。
	backup := filepath.Join(dir, ".actovo-undo-original-"+newUndoID())
	if err := root.Rename(path, backup); err != nil {
		return err
	}
	revert := func(cause error) error {
		if err := root.Link(backup, path); err != nil {
			return errors.Join(cause, fmt.Errorf("恢复目标失败，原文件位于 %s: %w", backup, err))
		}
		return errors.Join(cause, root.Remove(backup))
	}
	current, present, err := readUndoTarget(root, backup)
	if err != nil || !present || !bytes.Equal(current, expected) {
		return revert(errors.Join(errors.New("undo target changed before replacement"), err))
	}
	if err := ctx.Err(); err != nil {
		return revert(err)
	}
	if restore {
		if err := root.Link(temporary, path); err != nil {
			return revert(err)
		}
	}
	if err := root.Remove(backup); err != nil {
		slog.Warn("清理撤销操作的临时备份失败", "workspace", root.Name(), "backup", backup, "error", err)
	}
	return nil
}

// MoveToTrash 将待删除文件移入 <core_home>/trash/<timestamp>-<id>/ 隔离区，避免不可逆永久删除。
func (s *UndoStore) MoveToTrash(targetPath string) (string, error) {
	if s == nil {
		return "", errors.New("undo store not initialized")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	bucket := filepath.Join(s.trashDir, time.Now().UTC().Format("20060102-150405")+"-"+newUndoID())
	if err := os.MkdirAll(bucket, 0o700); err != nil {
		return "", fmt.Errorf("create trash bucket: %w", err)
	}
	dest := filepath.Join(bucket, filepath.Base(targetPath))
	if err := os.Rename(targetPath, dest); err != nil {
		// 跨卷移动时回退为复制后删除。
		raw, readErr := os.ReadFile(targetPath)
		if readErr != nil {
			return "", fmt.Errorf("trash read %s: %w", targetPath, readErr)
		}
		if writeErr := os.WriteFile(dest, raw, 0o600); writeErr != nil {
			return "", fmt.Errorf("trash write %s: %w", dest, writeErr)
		}
		if remErr := os.Remove(targetPath); remErr != nil {
			return "", fmt.Errorf("trash remove source %s: %w", targetPath, remErr)
		}
	}
	meta, _ := json.Marshal(map[string]any{
		"original_path": targetPath,
		"trashed_at":    time.Now().UTC().Format(time.RFC3339),
	})
	_ = os.WriteFile(filepath.Join(bucket, "meta.json"), meta, 0o600)
	return dest, nil
}

func (s *UndoStore) findEntryLocked(entryID string) (UndoEntry, int, error) {
	entries, err := s.loadEntriesLocked()
	if err != nil {
		return UndoEntry{}, -1, err
	}
	for i, e := range entries {
		if e.ID == entryID {
			return e, i, nil
		}
	}
	return UndoEntry{}, -1, fmt.Errorf("undo entry not found: %s", entryID)
}

func (s *UndoStore) loadEntriesLocked() ([]UndoEntry, error) {
	f, err := os.Open(s.index)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var entries []UndoEntry
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var e UndoEntry
		if err := json.Unmarshal([]byte(line), &e); err == nil {
			entries = append(entries, e)
		}
	}
	return entries, scanner.Err()
}

func (s *UndoStore) saveEntriesLocked(entries []UndoEntry) error {
	if err := os.MkdirAll(s.rootDir, 0o700); err != nil {
		return err
	}
	var b strings.Builder
	for _, e := range entries {
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	return atomicfile.Write(s.index, []byte(b.String()), 0o600)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func newUndoID() string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return "undo_" + hex.EncodeToString(buf[:])
}

func simpleLineDiff(before, after string) string {
	if before == after {
		return " (no diff)\n"
	}
	bLines := strings.Split(before, "\n")
	aLines := strings.Split(after, "\n")
	var out strings.Builder
	maxLen := len(bLines)
	if len(aLines) > maxLen {
		maxLen = len(aLines)
	}
	for i := 0; i < maxLen; i++ {
		var bl, al string
		hasB, hasA := i < len(bLines), i < len(aLines)
		if hasB {
			bl = bLines[i]
		}
		if hasA {
			al = aLines[i]
		}
		if hasB && hasA && bl == al {
			continue
		}
		if hasB {
			fmt.Fprintf(&out, "-%s\n", bl)
		}
		if hasA {
			fmt.Fprintf(&out, "+%s\n", al)
		}
	}
	return out.String()
}
