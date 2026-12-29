package code

import (
	"os"
	"path/filepath"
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
}
