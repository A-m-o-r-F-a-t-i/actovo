package snapshot

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const DefaultUndoHistoryLimit = 50

// UndoFileItem 描述单次操作中涉及的一个文件快照状态。
type UndoFileItem struct {
	Path           string `json:"path"`
	ExistedBefore  bool   `json:"existed_before"`
	BackupBlobPath string `json:"backup_blob_path,omitempty"`
	BeforeSHA256   string `json:"before_sha256,omitempty"`
	AfterSHA256    string `json:"after_sha256,omitempty"`
	Action         string `json:"action"` // create | modify | delete | move
	MoveFrom       string `json:"move_from,omitempty"`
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

	if err := os.MkdirAll(s.blobsDir, 0o700); err != nil {
		return UndoEntry{}, fmt.Errorf("create undo blobs dir: %w", err)
	}

	items := make([]UndoFileItem, 0, len(files))
	for _, f := range files {
		item := UndoFileItem{
			Path:          f.Path,
			ExistedBefore: f.ExistedBefore,
			Action:        f.Action,
			MoveFrom:      f.MoveFrom,
		}
		if f.ExistedBefore {
			sum := sha256Hex(f.BeforeContent)
			item.BeforeSHA256 = sum
			blobPath := filepath.Join(s.blobsDir, sum)
			if _, err := os.Stat(blobPath); errors.Is(err, os.ErrNotExist) {
				if writeErr := os.WriteFile(blobPath, f.BeforeContent, 0o600); writeErr != nil {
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
	var b strings.Builder
	for _, f := range entry.Files {
		var before string
		if f.ExistedBefore && f.BackupBlobPath != "" {
			if raw, readErr := os.ReadFile(f.BackupBlobPath); readErr == nil {
				before = string(raw)
			}
		}
		var current string
		if raw, readErr := os.ReadFile(f.Path); readErr == nil {
			current = string(raw)
		}
		fmt.Fprintf(&b, "--- %s (before: %s)\n+++ %s (current)\n", f.Path, f.Action, f.Path)
		b.WriteString(simpleLineDiff(before, current))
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
	entry := entries[idx]

	filter := map[string]struct{}{}
	for _, p := range targetPaths {
		if clean := strings.TrimSpace(p); clean != "" {
			filter[filepath.Clean(clean)] = struct{}{}
		}
	}

	restored := make([]string, 0, len(entry.Files))
	// 逆序回滚以正确还原同一批次内的多步修改。
	for i := len(entry.Files) - 1; i >= 0; i-- {
		item := entry.Files[i]
		if len(filter) > 0 {
			if _, ok := filter[filepath.Clean(item.Path)]; !ok {
				continue
			}
		}
		if !force && item.AfterSHA256 != "" {
			if cur, readErr := os.ReadFile(item.Path); readErr == nil {
				if sha256Hex(cur) != item.AfterSHA256 {
					return UndoEntry{}, restored, fmt.Errorf("file %s was modified after snapshot (use force=true to overwrite)", item.Path)
				}
			}
		}
		if item.Action == "move" && item.MoveFrom != "" {
			if err := os.MkdirAll(filepath.Dir(item.MoveFrom), 0o755); err != nil {
				return UndoEntry{}, restored, err
			}
			if err := os.Rename(item.Path, item.MoveFrom); err != nil {
				return UndoEntry{}, restored, fmt.Errorf("restore moved file %s -> %s: %w", item.Path, item.MoveFrom, err)
			}
			restored = append(restored, item.MoveFrom)
			continue
		}
		if !item.ExistedBefore {
			if err := os.Remove(item.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return UndoEntry{}, restored, fmt.Errorf("remove newly created file %s: %w", item.Path, err)
			}
			restored = append(restored, item.Path)
			continue
		}
		blob, err := os.ReadFile(item.BackupBlobPath)
		if err != nil {
			return UndoEntry{}, restored, fmt.Errorf("read backup blob for %s: %w", item.Path, err)
		}
		if err := os.MkdirAll(filepath.Dir(item.Path), 0o755); err != nil {
			return UndoEntry{}, restored, err
		}
		if err := os.WriteFile(item.Path, blob, 0o644); err != nil {
			return UndoEntry{}, restored, fmt.Errorf("restore file %s: %w", item.Path, err)
		}
		restored = append(restored, item.Path)
	}

	if len(filter) == 0 {
		entries[idx].Undone = true
		entry.Undone = true
		if err := s.saveEntriesLocked(entries); err != nil {
			return entry, restored, err
		}
	}
	return entry, restored, nil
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
	return os.WriteFile(s.index, []byte(b.String()), 0o600)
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
