package code

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetFileOutlineExtractsGoAndMarkdownSymbols(t *testing.T) {
	dir := t.TempDir()
	goFile := filepath.Join(dir, "sample.go")
	src := "package sample\n\ntype Server struct{}\n\nfunc (s *Server) Start() error {\n\treturn nil\n}\n"
	if err := os.WriteFile(goFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := GetFileOutline(goFile, 50)
	if err != nil {
		t.Fatalf("GetFileOutline go failed: %v", err)
	}
	if res.Language != "go" || len(res.Symbols) != 2 {
		t.Fatalf("unexpected go outline: %+v", res)
	}
	if res.Symbols[0].Name != "Server" || res.Symbols[1].Name != "Start" {
		t.Fatalf("unexpected symbols: %+v", res.Symbols)
	}
	if res.Symbols[1].Line != 5 || res.Symbols[1].EndLine != 7 {
		t.Fatalf("Go 方法起止行错误: %+v", res.Symbols[1])
	}
}

func TestOutlineUsesLanguageGrammarForMultilineDeclarations(t *testing.T) {
	for _, test := range []struct {
		path, source, name, kind string
		start, end               int
	}{
		{"main.ts", "// function fake() {}\nexport const build = (\n a: number\n) => {\n return a + 1\n};\n", "build", "function", 2, 6},
		{"main.tsx", "export function Screen() {\n return <main>hello</main>;\n}\n", "Screen", "function", 1, 3},
		{"main.js", "export function draw(\n input\n) {\n return input;\n}\n", "draw", "function", 1, 5},
		{"main.py", "async def fetch(\n    url: str,\n):\n    return url\n", "fetch", "function", 1, 4},
		{"main.rs", "pub async fn fetch(\n    url: &str,\n) {\n    println!(\"{}\", url);\n}\n", "fetch", "fn", 1, 5},
		{"main.c", "int getValue(\n int value\n) {\n return value;\n}\n", "getValue", "function", 1, 5},
		{"main.cpp", "int Widget::value() const {\n return 42;\n}\n", "Widget::value", "function", 1, 3},
		{"README.md", "# Plan\n\n```markdown\n# Not a heading\n```\n", "Plan", "heading", 1, 1},
		{"README.md", "Plan\n====\n\nDetails\n", "Plan", "heading", 1, 2},
	} {
		t.Run(test.path+"/"+test.name, func(t *testing.T) {
			result, err := ReadFileOutline(t.Context(), test.path, strings.NewReader(test.source), 20)
			if err != nil || len(result.Symbols) != 1 {
				t.Fatalf("大纲提取失败: %+v, %v", result, err)
			}
			symbol := result.Symbols[0]
			if symbol.Name != test.name || symbol.Kind != test.kind || symbol.Line != test.start || symbol.EndLine != test.end {
				t.Fatalf("符号名称、类型或行号不匹配: %+v", symbol)
			}
		})
	}
}
