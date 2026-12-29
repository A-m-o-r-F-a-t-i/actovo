package file

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/snapshot"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

func TestV4APatchRecordsRecoverableWorkspaceChanges(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	coreHome := t.TempDir()
	service := New(ws, nil, nil)
	service.SetUndoStore(snapshot.NewUndoStore(coreHome, 50))

	path := filepath.Join(ws.Root(), "original.txt")
	original := []byte("previous\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	request := ApplyPatchRequest{
		Binding: activity.Binding{WorkspaceID: "wsp_fixture", CallID: "call_fixture"},
		Workdir: ws.Root(),
		Patch:   "*** Begin Patch\n*** Update File: original.txt\n@@\n-previous\n+next\n*** Add File: added.txt\n+created\n*** End Patch",
	}
	if _, err := service.ApplyPatch(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	reopened := snapshot.NewUndoStore(coreHome, 50)
	entries, err := reopened.List(ws.Root(), 50)
	if err != nil || len(entries) != 1 || entries[0].CallID != request.CallID || len(entries[0].Files) != 2 {
		t.Fatalf("没有持久化本次写入: %+v, %v", entries, err)
	}
	if err := os.WriteFile(path, []byte("manual"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reopened.Rollback(entries[0].ID, nil, false); err == nil {
		t.Fatal("撤销覆盖了后续手工修改")
	}
	added := filepath.Join(ws.Root(), "added.txt")
	if _, err := os.Stat(added); err != nil {
		t.Fatalf("发现冲突时仍撤销了同批另一个文件: %v", err)
	}
	entry, restored, err := reopened.Rollback(entries[0].ID, nil, true)
	if err != nil || !entry.Undone || len(restored) != 2 {
		t.Fatalf("撤销未完成: %+v, %v, %v", entry, restored, err)
	}
	recovered, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(recovered, original) {
		t.Fatalf("未逐字节恢复原内容: %q, %v", recovered, err)
	}
	if _, err := os.Stat(added); !os.IsNotExist(err) {
		t.Fatalf("撤销后新增文件仍存在: %v", err)
	}
}

func TestV4APatchPreservesBytesAndPreflightsEveryTarget(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	service := New(ws, nil, nil)
	original := []byte("\xef\xbb\xbfstart\r\nold\r\nuntouched\n")
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	request := ApplyPatchRequest{Binding: activity.Binding{WorkspaceID: "wsp_fixture"}, Workdir: root,
		Patch: "*** Begin Patch\n*** Update File: sample.txt\n@@\n-old\n+new\n*** Add File: sample.txt\n+must fail\n*** End Patch"}
	result, err := service.ApplyPatch(context.Background(), request)
	if err == nil || result["effect_state"] != "none" {
		t.Fatalf("preflight result=%#v error=%v", result, err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, original) {
		t.Fatalf("failed preflight mutated original: %q %v", actual, err)
	}
	request.Patch = "*** Begin Patch\r\n*** Update File: sample.txt\r\n@@\r\n-old\r\n+new\r\n*** Add File: added.txt\r\n+created\r\n*** End Patch\r\n"
	result, err = service.ApplyPatch(context.Background(), request)
	if err != nil || result["effect_state"] != "complete" {
		t.Fatalf("apply result=%#v error=%v", result, err)
	}
	actual, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, []byte("\xef\xbb\xbfstart\r\nnew\r\nuntouched\n")) {
		t.Fatalf("BOM or untouched endings changed: %q %v", actual, err)
	}
	if diff, _ := result["diff"].(string); !strings.Contains(diff, "-old") || !strings.Contains(diff, "+new") {
		t.Fatalf("missing actual diff: %#v", result)
	}
	request.Patch = "*** Begin Patch\n*** Update File: added.txt\n*** Move to: moved.txt\n@@\n-created\n+moved\n*** Delete File: sample.txt\n*** End Patch"
	result, err = service.ApplyPatch(context.Background(), request)
	if err != nil || result["effect_state"] != "complete" {
		t.Fatalf("move/delete result=%#v error=%v", result, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("delete not applied: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "added.txt")); !os.IsNotExist(err) {
		t.Fatalf("move retained original target: %v", err)
	}
	actual, err = os.ReadFile(filepath.Join(root, "moved.txt"))
	if err != nil || strings.TrimSpace(string(actual)) != "moved" {
		t.Fatalf("move content=%q error=%v", actual, err)
	}
}

func TestV4APatchApprovalRevisionRejectsChangedFiles(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	service := New(ws, nil, nil)
	path := filepath.Join(root, "sample.txt")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := ApplyPatchRequest{Binding: activity.Binding{WorkspaceID: "wsp_fixture"}, Workdir: root,
		Patch: "*** Begin Patch\n*** Update File: sample.txt\n@@\n-old\n+new\n*** End Patch"}
	preview, err := service.PreviewApplyPatch(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision, _ = preview["source_revision"].(string)
	if request.ExpectedRevision == "" {
		t.Fatal("permission preview missing revision")
	}
	changed := []byte("old\nexternally added\n")
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := service.ApplyPatch(context.Background(), request)
	if err == nil || result["effect_state"] != "none" {
		t.Fatalf("stale approval result=%#v error=%v", result, err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, changed) {
		t.Fatalf("stale approval overwrote external edits: %q %v", actual, err)
	}
}
