package office

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// StructuredQueryRequest 描述对本地 CSV/TSV/JSON/JSONL 文件的只读查询条件。
type StructuredQueryRequest struct {
	Path        string            `json:"path"`
	Select      []string          `json:"select,omitempty"`
	WhereEquals map[string]string `json:"where_equals,omitempty"`
	Contains    map[string]string `json:"contains,omitempty"`
	Limit       int               `json:"limit,omitempty"`
	MaxBytes    int               `json:"max_bytes,omitempty"`
}

// StructuredQueryResult 返回受行数与字节上限保护的表格查询结果。
type StructuredQueryResult struct {
	Path        string           `json:"path"`
	Format      string           `json:"format"`
	Columns     []string         `json:"columns"`
	TotalRows   int              `json:"total_rows"`
	MatchedRows int              `json:"matched_rows"`
	Rows        []map[string]any `json:"rows"`
	Truncated   bool             `json:"truncated"`
}

// QueryStructuredData 对 CSV/TSV/JSON/JSONL 执行流式只读过滤与字段投影，控制输出体积不超过 MaxBytes。
func QueryStructuredData(req StructuredQueryRequest) (StructuredQueryResult, error) {
	if strings.TrimSpace(req.Path) == "" {
		return StructuredQueryResult{}, errors.New("path is required")
	}
	f, err := os.Open(req.Path)
	if err != nil {
		return StructuredQueryResult{}, err
	}
	defer f.Close()
	return ReadStructuredData(req, f)
}

// ReadStructuredData 从已打开的工作区文件读取数据，文件名只用于识别格式。
func ReadStructuredData(req StructuredQueryRequest, f io.Reader) (StructuredQueryResult, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 || maxBytes > 64*1024 {
		maxBytes = 4096
	}

	ext := strings.ToLower(filepath.Ext(req.Path))
	switch ext {
	case ".csv":
		return queryDelimited(req, f, ',', "csv", limit, maxBytes)
	case ".tsv":
		return queryDelimited(req, f, '\t', "tsv", limit, maxBytes)
	case ".jsonl", ".ndjson":
		return queryJSONL(req, f, limit, maxBytes)
	case ".json":
		return queryJSONArray(req, f, limit, maxBytes)
	default:
		return StructuredQueryResult{}, fmt.Errorf("unsupported structured data extension %q (supported: .csv, .tsv, .json, .jsonl)", ext)
	}
}

func queryDelimited(req StructuredQueryRequest, f io.Reader, comma rune, format string, limit, maxBytes int) (StructuredQueryResult, error) {
	reader := csv.NewReader(f)
	reader.Comma = comma
	reader.FieldsPerRecord = -1
	headers, err := reader.Read()
	if err != nil {
		return StructuredQueryResult{}, fmt.Errorf("read header: %w", err)
	}
	for i := range headers {
		headers[i] = strings.TrimPrefix(strings.TrimSpace(headers[i]), "\uFEFF")
	}

	res := StructuredQueryResult{
		Path:    req.Path,
		Format:  format,
		Columns: headers,
		Rows:    make([]map[string]any, 0, minInt(limit, 32)),
	}
	usedBytes := 0

	for {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return StructuredQueryResult{}, fmt.Errorf("read row %d: %w", res.TotalRows+1, err)
		}
		res.TotalRows++
		row := make(map[string]any, len(headers))
		for i, col := range headers {
			if i < len(rec) {
				row[col] = parseScalar(rec[i])
			} else {
				row[col] = ""
			}
		}
		if !matchesRow(row, req.WhereEquals, req.Contains) {
			continue
		}
		res.MatchedRows++
		if len(res.Rows) >= limit {
			res.Truncated = true
			continue
		}
		projected := projectRow(row, req.Select)
		encoded, _ := json.Marshal(projected)
		if usedBytes+len(encoded)+len(res.Rows)+2 > maxBytes {
			res.Truncated = true
			continue
		}
		usedBytes += len(encoded)
		res.Rows = append(res.Rows, projected)
	}
	return res, nil
}

func queryJSONL(req StructuredQueryRequest, f io.Reader, limit, maxBytes int) (StructuredQueryResult, error) {
	res := StructuredQueryResult{
		Path:   req.Path,
		Format: "jsonl",
		Rows:   make([]map[string]any, 0, minInt(limit, 32)),
	}
	colSet := map[string]struct{}{}
	usedBytes := 0
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		res.TotalRows++
		for k := range row {
			if _, ok := colSet[k]; !ok {
				colSet[k] = struct{}{}
				res.Columns = append(res.Columns, k)
			}
		}
		if !matchesRow(row, req.WhereEquals, req.Contains) {
			continue
		}
		res.MatchedRows++
		if len(res.Rows) >= limit {
			res.Truncated = true
			continue
		}
		projected := projectRow(row, req.Select)
		encoded, _ := json.Marshal(projected)
		if usedBytes+len(encoded)+len(res.Rows)+2 > maxBytes {
			res.Truncated = true
			continue
		}
		usedBytes += len(encoded)
		res.Rows = append(res.Rows, projected)
	}
	return res, scanner.Err()
}

func queryJSONArray(req StructuredQueryRequest, f io.Reader, limit, maxBytes int) (StructuredQueryResult, error) {
	var items []map[string]any
	decoder := json.NewDecoder(f)
	if err := decoder.Decode(&items); err != nil {
		return StructuredQueryResult{}, fmt.Errorf("json file must contain an array of objects: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return StructuredQueryResult{}, errors.New("json file contains data after the array")
	}
	res := StructuredQueryResult{
		Path:      req.Path,
		Format:    "json",
		TotalRows: len(items),
		Rows:      make([]map[string]any, 0, minInt(limit, 32)),
	}
	colSet := map[string]struct{}{}
	usedBytes := 0
	for _, row := range items {
		for k := range row {
			if _, ok := colSet[k]; !ok {
				colSet[k] = struct{}{}
				res.Columns = append(res.Columns, k)
			}
		}
		if !matchesRow(row, req.WhereEquals, req.Contains) {
			continue
		}
		res.MatchedRows++
		if len(res.Rows) >= limit {
			res.Truncated = true
			continue
		}
		projected := projectRow(row, req.Select)
		encoded, _ := json.Marshal(projected)
		if usedBytes+len(encoded)+len(res.Rows)+2 > maxBytes {
			res.Truncated = true
			continue
		}
		usedBytes += len(encoded)
		res.Rows = append(res.Rows, projected)
	}
	return res, nil
}

func matchesRow(row map[string]any, equals, contains map[string]string) bool {
	for k, want := range equals {
		if fmt.Sprint(row[k]) != want {
			return false
		}
	}
	for k, sub := range contains {
		if !strings.Contains(strings.ToLower(fmt.Sprint(row[k])), strings.ToLower(sub)) {
			return false
		}
	}
	return true
}

func projectRow(row map[string]any, fields []string) map[string]any {
	if len(fields) == 0 {
		return row
	}
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if v, ok := row[f]; ok {
			out[f] = v
		}
	}
	return out
}

func parseScalar(s string) any {
	trimmed := strings.TrimSpace(s)
	if i, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil && strings.Contains(trimmed, ".") {
		return f
	}
	return s
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
