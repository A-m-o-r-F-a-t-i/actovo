package app

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/browser"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/office"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
	"github.com/xuri/excelize/v2"
)

func TestChromiumAccessibilitySnapshotAndDiagnostics(t *testing.T) {
	binary := os.Getenv("ACTOVO_TEST_CHROMIUM")
	if binary == "" && goruntime.GOOS != "windows" {
		t.Skip("设置 ACTOVO_TEST_CHROMIUM 以使用可用的 Chromium 沙箱")
	}
	if binary == "" {
		for _, candidate := range []string{"chromium", "chromium-browser", "google-chrome", "chrome",
			filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe")} {
			if found, err := exec.LookPath(candidate); err == nil {
				binary = found
				break
			}
		}
	}
	if binary == "" {
		t.Skip("没有可用的 Chromium")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><title>Browser fixture</title><h1>Local preview</h1>
<button onclick="this.textContent='Saved'">Save preview</button>
<img src="/missing.png?fixture=query-value"><script>console.error('preview fixture error')</script>`)
	}))
	defer server.Close()
	request := browser.Request{URL: server.URL}
	snapshot, err := browser.Inspect(t.Context(), binary, request)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Title != "Browser fixture" || !strings.Contains(fmt.Sprint(snapshot.Console), "preview fixture error") ||
		!strings.Contains(fmt.Sprint(snapshot.Failures), "/missing.png HTTP 404") ||
		strings.Contains(fmt.Sprint(snapshot.Failures), "query-value") {
		t.Fatalf("浏览器诊断不完整: %+v", snapshot)
	}
	for _, item := range snapshot.Elements {
		if item.Role == "button" && item.Name == "Save preview" {
			request.ClickRef = item.Ref
		}
	}
	if request.ClickRef == 0 {
		t.Fatalf("按钮没有可操作的无障碍引用: %+v", snapshot.Elements)
	}
	request.SnapshotDigest = snapshot.Digest
	clicked, err := browser.Inspect(t.Context(), binary, request)
	if err != nil || !strings.Contains(fmt.Sprint(clicked.Elements), "Saved") {
		t.Fatalf("浏览器引用点击失败: %+v %v", clicked, err)
	}
	var result Result
	if err := remarshal(clicked, &result); err != nil {
		t.Fatal(err)
	}
	assertToolResultMatchestestOutputSchema(t, "browser_inspect", result)
}

func executionTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	root := t.TempDir()
	cfg := config.Config{AgentDockDefaultDir: root, AgentDockHome: filepath.Join(root, ".actovo")}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	r, err := NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}
func TestExecutionConversationAllReadToolsWithoutTask(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := activity.WithSource(context.Background(), activity.Source{Principal: "test", Namespace: "chatgpt", HostConversationID: "chat-a"})
	if err := os.WriteFile(filepath.Join(r.cfg.AgentDockDefaultDir, "sample.txt"), []byte("example needle\n"), 0600); err != nil {
		t.Fatal(err)
	}
	boot, err := r.Call(ctx, "agentdock_context", nil)
	if err != nil {
		t.Fatal(err)
	}
	id := stringArg(boot, "conversation_id")
	if id == "" {
		t.Fatal("context did not return conversation")
	}
	for _, call := range []struct {
		name string
		args map[string]any
	}{{"read_file", map[string]any{"path": "sample.txt"}}, {"list_dir", map[string]any{"path": "."}}, {"search_text", map[string]any{"path": ".", "query": "needle"}}} {
		result, err := r.Call(ctx, call.name, call.args)
		if err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
		if result["conversation_id"] != id || stringArg(result, "call_id") == "" {
			t.Fatalf("lost binding %+v", result)
		}
	}
	page, err := r.activity.Calls(ctx, activity.CallQuery{ConversationID: id})
	if err != nil || len(page.Calls) != 4 {
		t.Fatalf("read calls: %d %v", len(page.Calls), err)
	}
	for _, c := range page.Calls {
		if c.TaskID != "" || c.Status != "succeeded" || c.OutputPreview != "" {
			t.Fatalf("invalid read projection %+v", c)
		}
	}
}
func TestWorkspaceAnalysisToolsAreReadOnlyAndConfined(t *testing.T) {
	r := executionTestRuntime(t)
	root := r.cfg.AgentDockDefaultDir
	if err := os.WriteFile(filepath.Join(root, "outline.go"), []byte("package gofile\n\nfunc Example() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data.csv"), []byte("name,value\nfirst,12\nsecond,20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.SetEmergencyReadOnly(true)
	ctx := context.Background()
	outline, err := r.Call(ctx, "get_file_outline", map[string]any{"path": "outline.go"})
	if err != nil || !strings.Contains(fmt.Sprint(outline["symbols"]), "Example") {
		t.Fatalf("符号大纲调用失败: %+v, %v", outline, err)
	}
	assertToolResultMatchestestOutputSchema(t, "get_file_outline", outline)
	data, err := r.Call(ctx, "query_structured_data", map[string]any{"path": "data.csv", "where_equals": map[string]any{"name": "second"}})
	if err != nil || fmt.Sprint(data["matched_rows"]) != "1" {
		t.Fatalf("结构化查询调用失败: %+v, %v", data, err)
	}
	assertToolResultMatchestestOutputSchema(t, "query_structured_data", data)
	aggregate, err := r.Call(ctx, "query_structured_data", map[string]any{
		"path": "data.csv", "aggregate": map[string]any{"op": "sum", "column": "value"},
	})
	if err != nil || !strings.Contains(fmt.Sprint(aggregate["rows"]), "sum:32") {
		t.Fatalf("结构化聚合调用失败: %+v, %v", aggregate, err)
	}
	assertToolResultMatchestestOutputSchema(t, "query_structured_data", aggregate)
	files, err := r.Call(ctx, "find_files", map[string]any{"query": "LINE.GO"})
	if err != nil || fmt.Sprint(files["paths"]) != "[outline.go]" {
		t.Fatalf("工作区文件名检索失败: %+v, %v", files, err)
	}
	assertToolResultMatchestestOutputSchema(t, "find_files", files)
	outside := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(outside, []byte("package outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Call(ctx, "get_file_outline", map[string]any{"path": outside}); err == nil {
		t.Fatal("符号大纲读取了工作区外的文件")
	}
	if _, err := r.Call(ctx, "find_files", map[string]any{"query": "outside", "path": filepath.Dir(outside)}); err == nil {
		t.Fatal("文件名检索访问了工作区外的目录")
	}
}

func TestCompoundToolRunsConfiguredStepsAndStopsOnFailure(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".actovo")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{AgentDockDefaultDir: root, AgentDockHome: home}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sample.go"), []byte("package sample\nfunc Read() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(home, compoundFilename)
	const recipes = `recipes:
  - name: inspect
    steps:
      - tool: find_files
        arguments: {query: sample.go}
        fields: [paths]
      - tool: get_file_outline
        arguments: {path: sample.go}
        fields: [symbols]
  - name: missing
    steps:
      - tool: get_file_outline
        arguments: {path: missing.go}
      - tool: read_file
        arguments: {path: sample.go}
`
	if err := os.WriteFile(configPath, []byte(recipes), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := t.Context()
	list, err := r.Call(ctx, runCompoundTool, nil)
	if err != nil || fmt.Sprint(list["recipes"]) != "[inspect missing]" {
		t.Fatalf("读取复合工具目录: %v %v", list, err)
	}
	assertToolResultMatchestestOutputSchema(t, runCompoundTool, list)
	result, err := r.Call(ctx, runCompoundTool, map[string]any{"name": "inspect"})
	if err != nil || result["state"] != "completed" || !strings.Contains(fmt.Sprint(result["steps"]), "sample.go") ||
		!strings.Contains(fmt.Sprint(result["steps"]), "Read") {
		t.Fatalf("执行复合工具: %v %v", result, err)
	}
	assertToolResultMatchestestOutputSchema(t, runCompoundTool, result)
	_, err = r.Call(ctx, runCompoundTool, map[string]any{"name": "missing"})
	var failure *ToolError
	if !errors.As(err, &failure) || failure.Code != "COMPOUND_STEP_FAILED" {
		t.Fatalf("复合工具未因第一步失败停止: %v", err)
	}
}

func TestOfficeEditsPreserveWorkbookAndWordFormattingWithUndo(t *testing.T) {
	r, ctx := profileRuntime(t, permission.DefaultSettings(), permission.Full)
	root := r.cfg.AgentDockDefaultDir
	book := excelize.NewFile()
	t.Cleanup(func() { _ = book.Close() })
	style, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		t.Fatal(err)
	}
	setup := []error{
		book.SetCellInt("Sheet1", "A1", 3), book.SetCellStyle("Sheet1", "A1", "A1", style),
		book.SetCellFormula("Sheet1", "B1", "=A1*2"),
		book.SaveAs(filepath.Join(root, "test.xlsx")),
	}
	for _, err := range setup {
		if err != nil {
			t.Fatal(err)
		}
	}
	const wordMain = `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:tbl><w:tr><w:tc><w:p><w:r><w:rPr><w:b/></w:rPr><w:t>Hello</w:t></w:r><w:r><w:t xml:space="preserve"> world</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>`
	var word bytes.Buffer
	archive := zip.NewWriter(&word)
	for part, content := range map[string]string{"word/document.xml": wordMain, "word/styles.xml": "<styles/>"} {
		file, err := archive.Create(part)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "test.docx"), word.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		file    string
		read    map[string]any
		edit    map[string]any
		inspect func(string)
	}{
		{"test.xlsx", map[string]any{"sheet": "Sheet1", "range": "A1:B1"}, map[string]any{
			"sheet": "Sheet1", "cells": []any{map[string]any{"cell": "A1", "number": 5}},
		}, func(path string) {
			modified, err := excelize.OpenFile(path)
			if err != nil {
				t.Fatal(err)
			}
			defer modified.Close()
			value, valErr := modified.GetCellValue("Sheet1", "A1")
			formula, formErr := modified.GetCellFormula("Sheet1", "B1")
			actualStyle, styleErr := modified.GetCellStyle("Sheet1", "A1")
			if valErr != nil || formErr != nil || styleErr != nil || value != "5" || strings.TrimPrefix(formula, "=") != "A1*2" || actualStyle != style {
				t.Fatalf("XLSX 编辑丢失值、公式或样式: %q %q %d, %v %v %v", value, formula, actualStyle, valErr, formErr, styleErr)
			}
		}},
		{"test.docx", map[string]any{}, map[string]any{
			"paragraphs": []any{map[string]any{"paragraph": 1, "old": "Hello world", "text": "你好"}},
		}, func(path string) {
			modified, err := zip.OpenReader(path)
			if err != nil {
				t.Fatal(err)
			}
			defer modified.Close()
			document, err := modified.Open("word/document.xml")
			if err != nil {
				t.Fatal(err)
			}
			defer document.Close()
			body, err := io.ReadAll(document)
			if err != nil || !bytes.Contains(body, []byte(`<w:rPr><w:b/></w:rPr><w:t>你好</w:t>`)) {
				t.Fatalf("DOCX 跨运行替换丢失格式: %s, %v", body, err)
			}
		}},
	} {
		t.Run(test.file, func(t *testing.T) {
			path := filepath.Join(root, test.file)
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			test.read["path"], test.edit["path"] = test.file, test.file
			before, err := r.Call(ctx, office.ToolReadDocument, test.read)
			if err != nil {
				t.Fatal(err)
			}
			assertToolResultMatchestestOutputSchema(t, office.ToolReadDocument, before)
			test.edit["expected_revision"] = before["revision"]
			r.SetEmergencyReadOnly(true)
			if _, err := r.Call(ctx, office.ToolEditDocument, test.edit); err == nil {
				t.Fatal("急停期间允许编辑 Office 文档")
			}
			r.SetEmergencyReadOnly(false)
			edited, err := r.Call(ctx, office.ToolEditDocument, test.edit)
			if err != nil || edited["changed"] != true || stringArg(edited, "undo_id") == "" {
				t.Fatalf("Office 编辑未写入撤销快照: %+v, %v", edited, err)
			}
			assertToolResultMatchestestOutputSchema(t, office.ToolEditDocument, edited)
			test.inspect(path)
			if _, err := r.Call(ctx, office.ToolEditDocument, test.edit); err == nil {
				t.Fatal("过期的 Office 文档修订仍可修改")
			}
			undoID := stringArg(edited, "undo_id")
			if preview, err := r.UndoStore().PreviewDiff(undoID); err != nil || !strings.Contains(preview, "Binary content") {
				t.Fatalf("二进制文档撤销无法预览: %q, %v", preview, err)
			}
			if _, _, err := r.UndoStore().Rollback(undoID, nil, false); err != nil {
				t.Fatal(err)
			}
			restored, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(restored, original) {
				t.Fatalf("Office 撤销未恢复原始文件: %v", err)
			}
		})
	}
}

func TestPDFReadToolReturnsPageTextAndPNG(t *testing.T) {
	for _, binary := range []string{"pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("缺少 PDF 测试工具 %s", binary)
		}
	}
	r := executionTestRuntime(t)
	stream := "BT /F1 24 Tf 24 120 Td (ACTOVO PDF page) Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 320 180] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := []int{}
	for index, body := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", index+1, body)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	if err := os.WriteFile(filepath.Join(r.cfg.AgentDockDefaultDir, "test.pdf"), pdf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	r.SetEmergencyReadOnly(true)
	result, err := r.Call(t.Context(), office.ToolReadPDF, map[string]any{"path": "test.pdf", "page": 1, "render": true})
	if err != nil || result["text"] != "ACTOVO PDF page" || result["text_source"] != "embedded" ||
		result["_mcp_image_mime_type"] != "image/png" || !strings.HasPrefix(stringArg(result, "_mcp_image_base64"), "iVBORw0KGgo") {
		t.Fatalf("PDF 文本或 PNG 预览不匹配: text=%v source=%v mime=%v err=%v", result["text"], result["text_source"], result["_mcp_image_mime_type"], err)
	}
	assertToolResultMatchestestOutputSchema(t, office.ToolReadPDF, result)
	if _, err := r.Call(t.Context(), office.ToolReadPDF, map[string]any{"path": "test.pdf", "page": 2}); err == nil {
		t.Fatal("PDF 工具接受了超出文档范围的页码")
	}
}

func TestGitInspectReadsRepositoryDuringEmergencyReadOnly(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git 未安装")
	}
	r := executionTestRuntime(t)
	root := r.cfg.AgentDockDefaultDir
	ctx := context.Background()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, git, append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	runGit("init")
	for name, contents := range map[string]string{".gitattributes": "tracked.txt filter=inspect-test\n", "tracked.txt": "before\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".gitattributes", "tracked.txt")
	runGit("-c", "user.name=ACTOVO Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "initial")
	runGit("config", "filter.inspect-test.clean", "actovo-git-filter-must-not-run")
	runGit("config", "filter.inspect-test.required", "true")
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("after and modified\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.SetEmergencyReadOnly(true)
	for _, call := range []struct {
		action, expected string
	}{
		{"status", " M tracked.txt"},
		{"diff", "+after and modified"},
		{"log", "initial"},
		{"branches", "initial"},
		{"show", "+before"},
		{"blame", "before"},
	} {
		args := map[string]any{"action": call.action}
		if call.action == "blame" {
			args["path"] = "tracked.txt"
		}
		result, err := r.Call(ctx, "git_inspect", args)
		if err != nil || result["read_only"] != true || !strings.Contains(stringArg(result, "output"), call.expected) {
			t.Fatalf("%s: %+v, %v", call.action, result, err)
		}
		assertToolResultMatchestestOutputSchema(t, "git_inspect", result)
	}
	for _, args := range []map[string]any{
		{"action": "diff", "path": "../outside"},
		{"action": "show", "ref": "--format=raw"},
	} {
		if _, err := r.Call(ctx, "git_inspect", args); err == nil {
			t.Fatalf("接受了受限的 Git 参数: %v", args)
		}
	}
}

func TestTaskWorktreeBindsIsolatedWorkspaceAndReviewsExactCommit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git 未安装")
	}
	parent := t.TempDir()
	root := filepath.Join(parent, "repo")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), git, append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	commit := func(dir, message string) {
		t.Helper()
		runGit(dir, "add", "sample.txt")
		runGit(dir, "-c", "user.name=ACTOVO Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", message)
	}
	runGit(root, "init")
	if err := os.WriteFile(filepath.Join(root, "sample.txt"), []byte("before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commit(root, "initial")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTOVO_TEST_WORKTREE_ACP_HOST", "1")
	r, err := newUnrestrictedTestRuntime(config.Config{
		AgentDockDefaultDir: root, AgentDockHome: filepath.Join(parent, "state"),
		ACPEnabled: true, ACPDefaultProfile: "fixture",
		ACPProfiles: []config.ACPProfile{{ID: "fixture", Kind: "custom", Command: executable,
			Args: []string{"-test.run=^TestWorktreeACPFixture$"}, Enabled: true,
			EnvFromEnv: map[string]string{"ACTOVO_TEST_WORKTREE_ACP": "ACTOVO_TEST_WORKTREE_ACP_HOST"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	ctx := scopeHost("worktree-task")
	base, err := r.workspaceRegistry.Register(ctx, workspace.RegisterInput{Root: root, Name: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	taskID := scopeTask(t, r, ctx, "Isolated task")
	if _, err := r.tasks.SetWorkspace(taskID, base.ID); err != nil {
		t.Fatal(err)
	}
	created, err := r.Call(ctx, worktreeTaskTool, map[string]any{"action": "create"})
	if err != nil || created["binding_updated"] != true {
		t.Fatalf("创建隔离任务工作区: %+v, %v", created, err)
	}
	assertToolResultMatchestestOutputSchema(t, worktreeTaskTool, created)
	wt := created["worktree"].(workspace.TaskWorktree)
	if err := os.WriteFile(filepath.Join(wt.Path, "sample.txt"), []byte("isolated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := r.Call(ctx, "read_file", map[string]any{"path": "sample.txt"})
	if err != nil || !strings.Contains(stringArg(read, "content"), "isolated") {
		t.Fatalf("后续读取未进入隔离工作区: %+v, %v", read, err)
	}
	commit(wt.Path, "isolated change")
	review, err := r.Call(ctx, worktreeTaskTool, map[string]any{"action": "diff"})
	if err != nil || review["dirty"] != false || !strings.Contains(stringArg(review, "diff"), "+isolated") {
		t.Fatalf("隔离任务审阅失败: %+v, %v", review, err)
	}
	if _, err := r.Call(ctx, worktreeTaskTool, map[string]any{"action": "merge", "reviewed_commit": wt.BaseCommit}); err == nil {
		t.Fatal("合并接受了与审阅结果不同的提交")
	}
	if _, err := r.Call(ctx, worktreeTaskTool, map[string]any{"action": "merge", "reviewed_commit": review["head_commit"]}); err != nil {
		t.Fatal(err)
	}
	cleaned, err := r.Call(ctx, worktreeTaskTool, map[string]any{"action": "cleanup"})
	if err != nil || cleaned["binding_updated"] != true || cleaned["task_workspace_id"] != base.ID {
		t.Fatalf("清理未恢复主工作区: %+v, %v", cleaned, err)
	}
	original, err := os.ReadFile(filepath.Join(root, "sample.txt"))
	if err != nil {
		t.Fatal(err)
	}
	worker := scopeHost("background-worktree-task")
	launchedTask := scopeTask(t, r, worker, "Background task")
	if _, err := r.tasks.SetWorkspace(launchedTask, base.ID); err != nil {
		t.Fatal(err)
	}
	launchArgs := map[string]any{"action": "launch", "profile_id": "fixture", "prompt": "Edit the test workspace"}
	launch, err := r.Call(worker, worktreeTaskTool, launchArgs)
	if err != nil || launch["binding_updated"] != true {
		t.Fatalf("启动后台任务失败: %+v %v", launch, err)
	}
	background, ok := launch["background"].(worktreeBackgroundRun)
	if !ok || background.RunID == "" {
		t.Fatalf("后台任务没有返回 run ID: %+v", launch)
	}
	retry, err := r.Call(worker, worktreeTaskTool, launchArgs)
	if err != nil || retry["background"].(worktreeBackgroundRun).RunID != background.RunID {
		t.Fatalf("后台任务重试启动了另一个 run: %+v %v", retry, err)
	}
	after := 0
	for attempts := 0; attempts < 4; attempts++ {
		events, err := r.Call(worker, "acp_prompt", map[string]any{
			"action": "events", "profile_id": "fixture", "run_id": background.RunID, "after_seq": after, "wait_ms": 2000,
		})
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(events["status"]) == "completed" {
			break
		}
		after, _ = strconv.Atoi(fmt.Sprint(events["next_seq"]))
	}
	draft, err := r.Call(worker, worktreeTaskTool, map[string]any{"action": "diff"})
	if err != nil || draft["review_required"] != true || !strings.Contains(stringArg(draft, "diff"), "+background edit") {
		t.Fatalf("后台任务完成后没有进入 Diff 审阅: %+v %v", draft, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "sample.txt")); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("后台任务修改了主工作区: %q %v", data, err)
	}
}

func TestWorktreeACPFixture(t *testing.T) {
	if os.Getenv("ACTOVO_TEST_WORKTREE_ACP") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	var workspaceDir string
	for scanner.Scan() {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				CWD string `json:"cwd"`
			} `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &request) != nil {
			os.Exit(2)
		}
		if len(request.ID) == 0 {
			continue
		}
		result := map[string]any{}
		switch request.Method {
		case "initialize":
			result["protocolVersion"] = 1
		case "session/new":
			workspaceDir = request.Params.CWD
			result["sessionId"] = "worktree-fixture"
		case "session/prompt":
			if err := os.WriteFile(filepath.Join(workspaceDir, "sample.txt"), []byte("background edit\n"), 0o600); err != nil {
				os.Exit(3)
			}
			result["stopReason"] = "end_turn"
		}
		if encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}) != nil {
			os.Exit(4)
		}
	}
	os.Exit(0)
}

func TestExecutionApprovalNoWriteUntilFixedRequestApproved(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := activity.WithSource(context.Background(), activity.Source{Principal: "test", Provider: "openai", Namespace: "mcp", HostConversationID: "approval-fixture"})
	boot, err := r.Call(ctx, "agentdock_context", nil)
	if err != nil {
		t.Fatal(err)
	}
	id := stringArg(boot, "conversation_id")
	if id == "" {
		t.Fatal("missing trusted conversation binding")
	}
	args := patchAddRequest("fixed.txt", "original")
	result, err := r.Call(ctx, "apply_patch", args)
	if err != nil {
		t.Fatal(err)
	}
	if result["status"] != "pending_approval" || result["executed"] != false {
		t.Fatalf("not pending: %+v", result)
	}
	target := filepath.Join(r.cfg.AgentDockDefaultDir, "fixed.txt")
	if _, err = os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("write happened before approval")
	}
	args["patch"] = patchAddRequest("other.txt", "modified after approval snapshot")["patch"]
	approvalID := stringArg(result, "approval_id")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.RuntimeApprovalDecision(ctx, approvalID, "approve", false); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	waitExecutionTerminal(t, r, stringArg(result, "call_id"))
	data, err := os.ReadFile(target)
	if err != nil || normalizePatchText(data) != "original\n" {
		t.Fatalf("request was not immutable %q %v", data, err)
	}
	saved, err := r.permissions.Approval(ctx, approvalID)
	if err != nil || saved.DispatchCount != 1 {
		t.Fatalf("duplicate dispatch %+v %v", saved, err)
	}
}
func TestEmergencyReadOnlyBlocksApprovalDispatchAndNewWrites(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := activity.WithSource(context.Background(), activity.Source{Principal: "test", Provider: "openai", Namespace: "mcp", HostConversationID: "emergency-fixture"})
	result, err := r.Call(ctx, "apply_patch", patchAddRequest("emergency.txt", "pending"))
	if err != nil || result["status"] != "pending_approval" {
		t.Fatalf("预期写请求进入审批: %+v, %v", result, err)
	}
	r.SetEmergencyReadOnly(true)
	approvalID := stringArg(result, "approval_id")
	settled, err := r.RuntimeApprovalDecision(ctx, approvalID, "approve", false)
	if err != nil || settled["dispatched"] != false || settled["executed"] != false || settled["code"] != "READ_ONLY_MODE" {
		t.Fatalf("旧审批未按急停规则关闭: %+v, %v", settled, err)
	}
	if _, err := r.Call(ctx, "apply_patch", patchAddRequest("emergency.txt", "new")); err == nil {
		t.Fatal("急停后仍可发起新写请求")
	}
	if _, err := r.Call(ctx, "list_dir", map[string]any{"path": "."}); err != nil {
		t.Fatalf("急停阻止了只读请求: %v", err)
	}
	target := filepath.Join(r.cfg.AgentDockDefaultDir, "emergency.txt")
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("急停期间写入了文件: %v", err)
	}
}

func waitExecutionTerminal(t *testing.T, r *Runtime, id string) activity.ExecutionCall {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		call, err := r.activity.Call(context.Background(), id)
		if err == nil && activity.CallTerminal(call.Status) {
			return call
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("call did not finish")
	return activity.ExecutionCall{}
}
func TestExecutionInvalidParamsAndPolicyRejectionAreRecorded(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := context.Background()
	if _, err := r.Call(ctx, "read_file", map[string]any{"invalid": true}); err == nil {
		t.Fatal("invalid params accepted")
	}
	if _, err := r.permissions.Update(ctx, permission.Change{Scope: "global", Mode: permission.ReadOnly, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Call(ctx, "apply_patch", patchAddRequest("denied.txt", "no")); err == nil {
		t.Fatal("read-only allowed a write")
	}
	page, err := r.activity.Calls(ctx, activity.CallQuery{Unattributed: true})
	if err != nil || len(page.Calls) != 2 {
		t.Fatal("rejected calls are invisible")
	}
	for _, c := range page.Calls {
		if c.Status != "failed" {
			t.Fatalf("rejected call status %s", c.Status)
		}
	}
}
func TestExecutionBatchProtectsPendingTaskAndPreservesWorkspace(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := scopeHost("pending-task-batch")
	create := func(title string) string {
		result, err := r.Call(ctx, "task_manage", map[string]any{"action": "create", "title": title, "goal": "test", "completion_conditions": []any{"verified"}})
		if err != nil {
			t.Fatal(err)
		}
		return stringArg(result, "task_id")
	}
	pendingID := create("pending")
	idleID := create("idle")
	if _, err := r.Call(ctx, "task_manage", map[string]any{"action": "resume", "task_id": pendingID}); err != nil {
		t.Fatal(err)
	}
	result, err := r.Call(ctx, "apply_patch", patchAddRequest("pending.txt", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if result["status"] != "pending_approval" {
		t.Fatal("missing approval")
	}
	page, err := r.RuntimeManagementBatch(ctx, "task", BatchRequest{IDs: []string{pendingID, idleID}, Action: "trash"})
	if err != nil || page.Skipped != 1 || page.Succeeded != 1 {
		t.Fatalf("bad mixed batch %+v %v", page, err)
	}
	sentinel := filepath.Join(r.cfg.AgentDockDefaultDir, "source.c")
	if err = os.WriteFile(sentinel, []byte("source remains"), 0600); err != nil {
		t.Fatal(err)
	}
	removed, err := r.RuntimeManagementBatch(ctx, "task", BatchRequest{IDs: []string{idleID}, Action: "delete", ConfirmPermanent: true})
	if err != nil || removed.Succeeded != 1 {
		t.Fatalf("delete %+v %v", removed, err)
	}
	if _, err = os.Stat(sentinel); err != nil {
		t.Fatal("deleting metadata affected source")
	}
}

// Fixtures exercise the public patch-only request. Execution metadata is selected
// through task/workspace management, just as it is for a real model caller.
func patchAddRequest(path, content string) map[string]any {
	body := strings.ReplaceAll(strings.TrimSuffix(content, "\n"), "\n", "\n+")
	return map[string]any{"patch": "*** Begin Patch\n*** Add File: " + filepath.ToSlash(path) + "\n+" + body + "\n*** End Patch\n"}
}

func normalizePatchText(content []byte) string {
	return strings.ReplaceAll(string(content), "\r\n", "\n")
}
