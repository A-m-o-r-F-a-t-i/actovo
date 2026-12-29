package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUndoStoreRejectsPathsOutsideWorkspace(t *testing.T) {
	workspace := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewUndoStore(t.TempDir(), 50)
	if _, err := store.Record("conv", "call", workspace, "apply_patch", []UndoFileInput{
		{Path: outside, Action: "create", AfterContent: []byte("untouched")},
	}); err == nil {
		t.Fatal("撤销历史接受了工作区外的路径")
	}
	entries, err := store.List("", 50)
	if err != nil || len(entries) != 0 {
		t.Fatalf("工作区外的路径进入了撤销历史: %+v, %v", entries, err)
	}
}

func TestUndoStoreRecordPreviewRollbackAndTrash(t *testing.T) {
	coreHome := t.TempDir()
	ws := t.TempDir()
	store := NewUndoStore(coreHome, 50)

	target := filepath.Join(ws, "app.txt")
	if err := os.WriteFile(target, []byte("v1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("v2\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	entry, err := store.Record("conv1", "call1", ws, "edit_file", []UndoFileInput{
		{
			Path:          target,
			ExistedBefore: true,
			BeforeContent: []byte("v1\nline2\n"),
			AfterContent:  []byte("v2\nline2\n"),
			Action:        "modify",
		},
	})
	if err != nil {
		t.Fatalf("Record failed: %v", err)
	}

	list, err := store.List(ws, 10)
	if err != nil || len(list) != 1 || list[0].ID != entry.ID {
		t.Fatalf("List unexpected: len=%d err=%v", len(list), err)
	}

	diff, err := store.PreviewDiff(entry.ID)
	if err != nil || !strings.Contains(diff, "-v1") || !strings.Contains(diff, "+v2") {
		t.Fatalf("PreviewDiff unexpected: %q err=%v", diff, err)
	}

	// 手工修改后非强制回滚应报冲突
	if err := os.WriteFile(target, []byte("manual-edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Rollback(entry.ID, nil, false); err == nil {
		t.Fatal("expected conflict error when file was modified after snapshot")
	}

	// 强制回滚应恢复为 v1
	updated, restored, err := store.Rollback(entry.ID, nil, true)
	if err != nil || !updated.Undone || len(restored) != 1 {
		t.Fatalf("force Rollback failed: undone=%v restored=%v err=%v", updated.Undone, restored, err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "v1\nline2\n" {
		t.Fatalf("restored content = %q, want v1\\nline2\\n", string(got))
	}

	// 软删除应移入 trash 目录并移除原文件
	trashed, err := store.MoveToTrash(target)
	if err != nil {
		t.Fatalf("MoveToTrash failed: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("original file still exists after MoveToTrash")
	}
	if _, err := os.Stat(trashed); err != nil {
		t.Fatalf("trashed file missing at %s: %v", trashed, err)
	}
}
