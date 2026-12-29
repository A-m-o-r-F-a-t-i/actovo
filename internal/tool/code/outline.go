package code

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// OutlineSymbol 表示源码文件中的单个符号或标题节点。
type OutlineSymbol struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Line      int    `json:"line"`
	Signature string `json:"signature"`
}

// FileOutlineResult 是 get_file_outline 的结构化输出。
type FileOutlineResult struct {
	Path       string          `json:"path"`
	Language   string          `json:"language"`
	TotalLines int             `json:"total_lines"`
	Symbols    []OutlineSymbol `json:"symbols"`
}

var (
	goFuncRe      = regexp.MustCompile(`^\s*func\s+(?:\([^)]+\)\s*)?([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	goTypeRe      = regexp.MustCompile(`^\s*type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(struct|interface)\b`)
	tsClassRe     = regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:abstract\s+)?(class|interface|type|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	tsFuncRe      = regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*\(`)
	tsArrowRe     = regexp.MustCompile(`^\s*(?:export\s+)?const\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*(?:async\s+)?\([^)]*\)\s*=>`)
	pyDefRe       = regexp.MustCompile(`^\s*(?:async\s+)?(def|class)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	rustItemRe    = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(fn|struct|enum|trait|impl)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	cFuncRe       = regexp.MustCompile(`^(?:static\s+|inline\s+|extern\s+|const\s+)*[A-Za-z_][A-Za-z0-9_*\s]+\s+([A-Za-z_][A-Za-z0-9_]*)\s*\([^;]*\)\s*\{?\s*$`)
	mdHeadingRe   = regexp.MustCompile(`^(#{1,6})\s+(.+)$`)
)

// GetFileOutline 提取源码文件的符号大纲（类、函数、结构体、接口或 Markdown 标题及行号）。
func GetFileOutline(path string, maxSymbols int) (FileOutlineResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return FileOutlineResult{}, err
	}
	defer f.Close()
	return ReadFileOutline(path, f, maxSymbols)
}

// ReadFileOutline 支持调用方先通过受限工作区打开文本文件。
func ReadFileOutline(path string, f io.Reader, maxSymbols int) (FileOutlineResult, error) {
	if maxSymbols <= 0 || maxSymbols > 200 {
		maxSymbols = 200
	}
	lang := detectLanguage(path)
	res := FileOutlineResult{
		Path:     path,
		Language: lang,
		Symbols:  make([]OutlineSymbol, 0, 32),
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		if len(res.Symbols) >= maxSymbols {
			continue
		}
		line := scanner.Text()
		if sym, ok := matchOutlineSymbol(lang, line, lineNo); ok {
			res.Symbols = append(res.Symbols, sym)
		}
	}
	res.TotalLines = lineNo
	return res, scanner.Err()
}

func detectLanguage(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return "typescript"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".c", ".h", ".cc", ".cpp", ".hpp":
		return "c"
	case ".md", ".markdown":
		return "markdown"
	default:
		return "text"
	}
}

func matchOutlineSymbol(lang, line string, lineNo int) (OutlineSymbol, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
		return OutlineSymbol{}, false
	}
	switch lang {
	case "go":
		if m := goTypeRe.FindStringSubmatch(line); m != nil {
			return OutlineSymbol{Kind: m[2], Name: m[1], Line: lineNo, Signature: trimmed}, true
		}
		if m := goFuncRe.FindStringSubmatch(line); m != nil {
			return OutlineSymbol{Kind: "function", Name: m[1], Line: lineNo, Signature: trimmed}, true
		}
	case "typescript":
		if m := tsClassRe.FindStringSubmatch(line); m != nil {
			return OutlineSymbol{Kind: m[1], Name: m[2], Line: lineNo, Signature: trimmed}, true
		}
		if m := tsFuncRe.FindStringSubmatch(line); m != nil {
			return OutlineSymbol{Kind: "function", Name: m[1], Line: lineNo, Signature: trimmed}, true
		}
		if m := tsArrowRe.FindStringSubmatch(line); m != nil {
			return OutlineSymbol{Kind: "function", Name: m[1], Line: lineNo, Signature: trimmed}, true
		}
	case "python":
		if m := pyDefRe.FindStringSubmatch(line); m != nil {
			kind := "function"
			if m[1] == "class" {
				kind = "class"
			}
			return OutlineSymbol{Kind: kind, Name: m[2], Line: lineNo, Signature: trimmed}, true
		}
	case "rust":
		if m := rustItemRe.FindStringSubmatch(line); m != nil {
			return OutlineSymbol{Kind: m[1], Name: m[2], Line: lineNo, Signature: trimmed}, true
		}
	case "c":
		if m := cFuncRe.FindStringSubmatch(trimmed); m != nil && !strings.HasPrefix(trimmed, "if") && !strings.HasPrefix(trimmed, "for") && !strings.HasPrefix(trimmed, "while") && !strings.HasPrefix(trimmed, "switch") {
			return OutlineSymbol{Kind: "function", Name: m[1], Line: lineNo, Signature: trimmed}, true
		}
	case "markdown":
		if m := mdHeadingRe.FindStringSubmatch(trimmed); m != nil {
			return OutlineSymbol{Kind: "heading", Name: strings.TrimSpace(m[2]), Line: lineNo, Signature: trimmed}, true
		}
	}
	return OutlineSymbol{}, false
}
