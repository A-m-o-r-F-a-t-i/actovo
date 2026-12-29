package code

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/c"
	"github.com/odvcencio/gotreesitter/grammars/cpp"
	golang "github.com/odvcencio/gotreesitter/grammars/go"
	"github.com/odvcencio/gotreesitter/grammars/javascript"
	"github.com/odvcencio/gotreesitter/grammars/markdown"
	"github.com/odvcencio/gotreesitter/grammars/python"
	"github.com/odvcencio/gotreesitter/grammars/rust"
	"github.com/odvcencio/gotreesitter/grammars/tsx"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
)

const maxOutlineBytes = 8 << 20

// OutlineSymbol 表示源码符号或 Markdown 标题的起止行和声明。
type OutlineSymbol struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Line      int    `json:"line"`
	EndLine   int    `json:"end_line"`
	Signature string `json:"signature"`
}

type FileOutlineResult struct {
	Path       string          `json:"path"`
	Language   string          `json:"language"`
	TotalLines int             `json:"total_lines"`
	Symbols    []OutlineSymbol `json:"symbols"`
}

func GetFileOutline(path string, maxSymbols int) (FileOutlineResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return FileOutlineResult{}, err
	}
	defer f.Close()
	return ReadFileOutline(context.Background(), path, f, maxSymbols)
}

// ReadFileOutline 解析调用方已验证的文件句柄，支持不完整源码中的可识别声明。
func ReadFileOutline(ctx context.Context, path string, f io.Reader, maxSymbols int) (FileOutlineResult, error) {
	if maxSymbols <= 0 || maxSymbols > 200 {
		maxSymbols = 200
	}
	source, err := io.ReadAll(io.LimitReader(f, maxOutlineBytes+1))
	if err != nil {
		return FileOutlineResult{}, err
	}
	if len(source) > maxOutlineBytes {
		return FileOutlineResult{}, errors.New("file outline input exceeds 8 MiB")
	}
	language, grammar := outlineGrammar(filepath.Ext(path))
	result := FileOutlineResult{Path: path, Language: language, TotalLines: bytes.Count(source, []byte{'\n'}), Symbols: []OutlineSymbol{}}
	if len(source) > 0 && source[len(source)-1] != '\n' {
		result.TotalLines++
	}
	if grammar == nil || len(source) == 0 {
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return FileOutlineResult{}, err
	}
	lang := grammar()
	parser := ts.NewParser(lang)
	parser.SetTimeoutMicros(3_000_000)
	parser.SetMemoryBudgetBytes(128 << 20)
	var cancelled uint32
	parser.SetCancellationFlag(&cancelled)
	stop := context.AfterFunc(ctx, func() { atomic.StoreUint32(&cancelled, 1) })
	tree, err := parser.Parse(source)
	stop()
	if tree != nil {
		defer tree.Release()
	}
	if ctx.Err() != nil {
		return FileOutlineResult{}, ctx.Err()
	}
	if err != nil {
		return FileOutlineResult{}, err
	}
	if reason := tree.ParseStopReason(); reason != ts.ParseStopAccepted {
		return FileOutlineResult{}, fmt.Errorf("file outline parse stopped: %s", reason)
	}
	cursor := ts.NewTreeCursorFromTree(tree)
	for len(result.Symbols) < maxSymbols {
		if err := ctx.Err(); err != nil {
			return FileOutlineResult{}, err
		}
		node := cursor.CurrentNode()
		if node == nil {
			break
		}
		if symbol, ok := readOutlineSymbol(lang, node, source); ok {
			result.Symbols = append(result.Symbols, symbol)
		}
		if cursor.GotoFirstChild() {
			continue
		}
		for !cursor.GotoNextSibling() {
			if !cursor.GotoParent() {
				return result, nil
			}
		}
	}
	return result, nil
}

func outlineGrammar(extension string) (string, func() *ts.Language) {
	switch strings.ToLower(extension) {
	case ".go":
		return "go", golang.Language
	case ".ts", ".mts", ".cts":
		return "typescript", typescript.Language
	case ".tsx":
		return "typescript", tsx.Language
	case ".js", ".jsx", ".mjs", ".cjs":
		return "typescript", javascript.Language
	case ".py":
		return "python", python.Language
	case ".rs":
		return "rust", rust.Language
	case ".c", ".h":
		return "c", c.Language
	case ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx":
		return "c", cpp.Language
	case ".md", ".markdown":
		return "markdown", markdown.Language
	default:
		return "text", nil
	}
}

func readOutlineSymbol(lang *ts.Language, node *ts.Node, source []byte) (OutlineSymbol, bool) {
	name := node.ChildByFieldName("name", lang)
	var kind string
	switch node.Type(lang) {
	case "function_declaration", "function_definition", "generator_function_declaration", "method_declaration", "method_definition":
		kind = "function"
		for declarator := node.ChildByFieldName("declarator", lang); name == nil && declarator != nil; declarator = declarator.ChildByFieldName("declarator", lang) {
			switch declarator.Type(lang) {
			case "identifier", "field_identifier", "qualified_identifier", "operator_name", "destructor_name":
				name = declarator
			}
		}
	case "function_item":
		kind = "fn"
	case "class_declaration", "abstract_class_declaration", "class_definition", "class_specifier":
		kind = "class"
	case "type_spec":
		kind = "type"
		if declared := node.ChildByFieldName("type", lang); declared != nil {
			switch declared.Type(lang) {
			case "struct_type":
				kind = "struct"
			case "interface_type":
				kind = "interface"
			}
		}
	case "struct_item", "struct_specifier":
		kind = "struct"
	case "enum_item", "enum_declaration", "enum_specifier":
		kind = "enum"
	case "trait_item":
		kind = "trait"
	case "impl_item":
		kind, name = "impl", node.ChildByFieldName("type", lang)
	case "interface_declaration":
		kind = "interface"
	case "type_alias_declaration", "type_alias", "type_item":
		kind = "type"
	case "variable_declarator":
		value := node.ChildByFieldName("value", lang)
		if value != nil {
			switch value.Type(lang) {
			case "arrow_function", "function_expression", "generator_function":
				kind = "function"
			}
		}
	case "atx_heading", "setext_heading":
		kind, name = "heading", node.ChildByFieldName("heading_content", lang)
	}
	if kind == "" || name == nil || name.IsMissing() {
		return OutlineSymbol{}, false
	}
	start, end := node.StartPoint(), node.EndPoint()
	last := int(end.Row) + 1
	if end.Column == 0 && end.Row > start.Row {
		last--
	}
	signature, _, _ := strings.Cut(node.Text(source), "\n")
	return OutlineSymbol{Kind: kind, Name: outlineLine(name.Text(source)), Line: int(start.Row) + 1, EndLine: last, Signature: outlineLine(signature)}, true
}

func outlineLine(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > 400 {
		length := 400
		for !utf8.RuneStart(text[length]) {
			length--
		}
		text = text[:length]
	}
	return text
}
