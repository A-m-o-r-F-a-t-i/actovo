package recall

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecallMarkdownMirrorImportsEditsAndPreservesConflicts(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	directory := t.TempDir()
	const key = "notes/a.md"
	const linked = "notes/b.md"
	for _, name := range []string{key, linked} {
		if _, err := store.Write(ctx, WriteRequest{Path: name, Action: "create", Content: "原始内容"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	sync := func() error {
		_, err := store.syncMarkdownMirror(ctx, directory, "")
		return err
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(directory, filepath.FromSlash(key))
	edit := func(text string) {
		t.Helper()
		raw, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		header, _, _ := strings.Cut(string(raw), "\n")
		if err := os.WriteFile(filename, []byte(header+"\n"+text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	edit("编辑器写入 [[b]]")
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	found, err := store.Search(ctx, SearchRequest{RelatedTo: linked})
	if err != nil || len(found) != 1 || found[0].Path != key {
		t.Fatalf("编辑器修改没有更新 Recall 链接: %+v %v", found, err)
	}
	if _, err := store.Write(ctx, WriteRequest{Path: key, Action: "replace", Content: "Core 更新"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filename); err != nil || !strings.HasSuffix(string(raw), "\nCore 更新") {
		t.Fatalf("Recall 修改没有导出到编辑器文件: %q %v", raw, err)
	}
	edit("保留编辑器冲突")
	if _, err := store.Write(ctx, WriteRequest{Path: key, Action: "replace", Content: "保留 Core 冲突"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := sync(); err == nil || !strings.Contains(err.Error(), "both the editor and Recall") {
		t.Fatalf("缺少 Markdown 并发修订诊断: %v", err)
	}
	entry, err := store.Read(ctx, ReadRequest{Path: key})
	raw, diskErr := os.ReadFile(filename)
	if err != nil || diskErr != nil || entry.Content != "保留 Core 冲突" || !strings.HasSuffix(string(raw), "\n保留编辑器冲突") {
		t.Fatalf("并发修改时有内容被覆盖: %+v %q %v %v", entry, raw, err, diskErr)
	}
}

func TestSessionCheckpointAndWikilinkExtraction(t *testing.T) {
	ws := t.TempDir()
	path, err := SaveSessionCheckpoint(SessionCheckpoint{
		WorkspaceRoot: ws,
		Summary:       "Completed Phase 0 and Phase 1 upgrades referencing [[OAuth21]] and [[UndoStack|Undo Stack]].",
		ModifiedFiles: []string{"internal/httpx/oauth.go"},
		PendingTasks:  []string{"Run full verification"},
		KeyDecisions:  []string{"Use dual-port isolation"},
	})
	if err != nil || path == "" {
		t.Fatalf("SaveSessionCheckpoint failed: %v", err)
	}

	loaded, err := LoadSessionCheckpoint(ws)
	if err != nil {
		t.Fatalf("LoadSessionCheckpoint failed: %v", err)
	}
	if len(loaded.ModifiedFiles) != 1 || loaded.ModifiedFiles[0] != "internal/httpx/oauth.go" {
		t.Fatalf("unexpected loaded checkpoint: %+v", loaded)
	}

	links := ExtractWikilinks(loaded.Summary)
	if len(links) != 2 || links[0] != "OAuth21" || links[1] != "UndoStack" {
		t.Fatalf("ExtractWikilinks = %v, want [OAuth21 UndoStack]", links)
	}
}

func TestRecallWikilinksMigrateAndFollowCurrentScope(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	store, err := Open(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, input := range []WriteRequest{
		{Path: "security/oauth.md", Action: "create", Content: "[[clients#settings|配置]] [[../protocol.md]] [[../../outside]]"},
		{Path: "security/clients.md", Action: "create", Content: "客户端配置"},
		{Path: "protocol.md", Action: "create", Content: "协议版本"},
		{Path: "project.md", Action: "create", Scope: "project", Content: "[[security/oauth]]"},
		{Path: "unrelated.md", Action: "create", Content: "独立条目"},
	} {
		if _, err := store.Write(ctx, input, input.Path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.db.ExecContext(ctx, "DROP TABLE entry_wikilinks"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	assertPaths := func(ctx context.Context, request SearchRequest, expected ...string) {
		t.Helper()
		entries, err := store.Search(ctx, request)
		paths := []string{}
		for _, entry := range entries {
			paths = append(paths, entry.Path)
		}
		slices.Sort(paths)
		if err != nil || !slices.Equal(paths, expected) {
			t.Fatalf("Recall 关联文档 %s = %v, want %v, err=%v", request.RelatedTo, paths, expected, err)
		}
	}
	assertPaths(ctx, SearchRequest{RelatedTo: "security/oauth.md"}, "project.md", "protocol.md", "security/clients.md")
	assertPaths(ctx, SearchRequest{RelatedTo: "security/clients.md"}, "security/oauth.md")
	assertPaths(ctx, SearchRequest{RelatedTo: "security/oauth.md", Query: "协议版本"}, "protocol.md")
	public := context.WithValue(ctx, entryAccessKey{}, entryAccess{scopes: []string{"global"}})
	assertPaths(public, SearchRequest{RelatedTo: "security/oauth.md"}, "protocol.md", "security/clients.md")
	assertPaths(public, SearchRequest{RelatedTo: "project.md"})
	if _, err := store.Write(ctx, WriteRequest{Path: "security/oauth.md", Action: "replace", Content: "[[../protocol.md]]"}, "revision"); err != nil {
		t.Fatal(err)
	}
	assertPaths(ctx, SearchRequest{RelatedTo: "security/clients.md"})
	assertPaths(ctx, SearchRequest{RelatedTo: "security/oauth.md"}, "project.md", "protocol.md")
}

func TestRecallApprovedConflictSupersedesOnlySameSubjectRevision(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	write := func(name, scope, port string) WriteRequest {
		return WriteRequest{
			Path: name, Action: "create", Title: "MCP 配置", Scope: scope, Content: "这份配置用于验证监听端口。",
			Metadata: &EntryMetadata{Project: "actovo", Facts: map[string]string{"mcp.port": port}},
		}
	}
	old, err := store.Write(ctx, write("old.md", "global", "8764"), "old")
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []WriteRequest{write("other-scope.md", "project", "8764"), write("agreement.md", "global", "8765")} {
		if _, err := store.Write(ctx, note, note.Path); err != nil {
			t.Fatal(err)
		}
	}
	proposed := write("new.md", "global", "8765")
	proposed.SupersedeConflicts = true
	draft, err := store.capture(ctx, proposed, "draft")
	if err != nil {
		t.Fatal(err)
	}
	visible, err := store.Search(ctx, SearchRequest{})
	if err != nil || len(visible) != 3 {
		t.Fatalf("待审核候选不应改变现有资料: %+v, %v", visible, err)
	}
	if _, err := store.resolveCapture(ctx, CaptureRequest{Action: "accept", ID: draft.ID}); err != nil {
		t.Fatal(err)
	}
	current, err := store.Read(ctx, ReadRequest{Path: proposed.Path})
	if err != nil {
		t.Fatal(err)
	}
	visible, err = store.Search(ctx, SearchRequest{})
	if err != nil || len(visible) != 3 || slices.ContainsFunc(visible, func(entry Entry) bool { return entry.ID == old.Entry.ID }) {
		t.Fatalf("默认检索应隐藏且仅隐藏同主题的旧矛盾修订: %+v, %v", visible, err)
	}
	audit, err := store.Search(ctx, SearchRequest{IncludeSuperseded: true})
	if err != nil || len(audit) != 4 || !slices.ContainsFunc(audit, func(entry Entry) bool {
		return entry.ID == old.Entry.ID && entry.SupersededBy == current.ID && entry.Citation == old.Entry.Citation
	}) {
		t.Fatalf("审计检索没有保留旧引用和替代关系: %+v, %v", audit, err)
	}
	original, err := store.Read(ctx, ReadRequest{Path: old.Entry.Path, Revision: old.Entry.Revision})
	if err != nil || original.SupersededBy != current.ID || original.Facts["mcp.port"] != "8764" {
		t.Fatalf("旧修订内容或替代关系丢失: %+v, %v", original, err)
	}
}

func TestRecallSubstringSearchMigratesExistingEntriesAndRespectsScope(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	store, err := Open(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []WriteRequest{
		{Path: "auth.md", Scope: "global", Kind: "document", Title: "Auth", Content: "OAuth21 standards", Action: "create"},
		{Path: "other.md", Scope: "project", Kind: "document", Title: "Similar", Content: "OAuth21 standards", Action: "create"},
	} {
		if _, err := store.Write(ctx, input, input.Path); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	if _, err := store.db.ExecContext(ctx, "DROP TABLE entry_substrings"); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	result, err := store.Search(ctx, SearchRequest{Query: "OAuth", Scope: "global", IncludeSnippet: true})
	if err != nil || len(result) != 1 || result[0].Path != "auth.md" || result[0].Snippet == "" {
		t.Fatalf("现有记录的部分词检索失败: %+v, %v", result, err)
	}
}
