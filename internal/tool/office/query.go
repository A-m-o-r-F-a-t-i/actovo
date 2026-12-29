package office

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// StructuredQueryRequest 描述对本地 CSV/TSV/JSON/JSONL 文件的只读查询条件。
type StructuredQueryRequest struct {
	Path        string            `json:"path"`
	Table       string            `json:"table,omitempty"`
	Select      []string          `json:"select,omitempty"`
	WhereEquals map[string]string `json:"where_equals,omitempty"`
	Contains    map[string]string `json:"contains,omitempty"`
	Aggregate   *QueryAggregate   `json:"aggregate,omitempty"`
	Limit       int               `json:"limit,omitempty"`
	MaxBytes    int               `json:"max_bytes,omitempty"`
}

type QueryAggregate struct {
	Op     string `json:"op"`
	Column string `json:"column,omitempty"`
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
	return ReadStructuredData(context.Background(), req, f)
}

// ReadStructuredData 从已打开的工作区文件读取数据，文件名只用于识别格式。
func ReadStructuredData(ctx context.Context, req StructuredQueryRequest, f io.Reader) (StructuredQueryResult, error) {
	if req.Aggregate != nil {
		if len(req.Select) != 0 {
			return StructuredQueryResult{}, errors.New("select cannot be combined with aggregate")
		}
		switch req.Aggregate.Op {
		case "count":
		case "sum", "avg", "min", "max":
			if strings.TrimSpace(req.Aggregate.Column) == "" {
				return StructuredQueryResult{}, errors.New("aggregate column is required for numeric operations")
			}
		default:
			return StructuredQueryResult{}, fmt.Errorf("unsupported aggregate operation %q", req.Aggregate.Op)
		}
	}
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
	if req.Table != "" && ext != ".sqlite" && ext != ".sqlite3" && ext != ".db" {
		return StructuredQueryResult{}, errors.New("table is only available for SQLite databases")
	}
	switch ext {
	case ".csv":
		return queryDelimited(req, f, ',', "csv", limit, maxBytes)
	case ".tsv":
		return queryDelimited(req, f, '\t', "tsv", limit, maxBytes)
	case ".jsonl", ".ndjson":
		return queryJSONL(req, f, limit, maxBytes)
	case ".json":
		return queryJSONArray(req, f, limit, maxBytes)
	case ".sqlite", ".sqlite3", ".db":
		return querySQLite(ctx, req, f, limit, maxBytes)
	default:
		return StructuredQueryResult{}, fmt.Errorf("unsupported structured data extension %q", ext)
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
	collector := queryRows{request: req, result: &res, limit: limit, maxBytes: maxBytes}
	reader.ReuseRecord = true
	row := make(map[string]any, len(headers))

	for {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return StructuredQueryResult{}, fmt.Errorf("read row %d: %w", res.TotalRows+1, err)
		}
		for i, col := range headers {
			if i < len(rec) {
				row[col] = parseScalar(rec[i])
			} else {
				row[col] = ""
			}
		}
		if err := collector.add(row); err != nil {
			return StructuredQueryResult{}, err
		}
	}
	return collector.finish()
}

func queryJSONL(req StructuredQueryRequest, f io.Reader, limit, maxBytes int) (StructuredQueryResult, error) {
	res := StructuredQueryResult{
		Path:   req.Path,
		Format: "jsonl",
		Rows:   make([]map[string]any, 0, minInt(limit, 32)),
	}
	colSet := map[string]struct{}{}
	collector := queryRows{request: req, result: &res, limit: limit, maxBytes: maxBytes}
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
		for k := range row {
			if _, ok := colSet[k]; !ok {
				colSet[k] = struct{}{}
				res.Columns = append(res.Columns, k)
			}
		}
		if err := collector.add(row); err != nil {
			return StructuredQueryResult{}, err
		}
	}
	if err := scanner.Err(); err != nil {
		return StructuredQueryResult{}, err
	}
	return collector.finish()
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
		Path:   req.Path,
		Format: "json",
		Rows:   make([]map[string]any, 0, minInt(limit, 32)),
	}
	colSet := map[string]struct{}{}
	collector := queryRows{request: req, result: &res, limit: limit, maxBytes: maxBytes}
	for _, row := range items {
		for k := range row {
			if _, ok := colSet[k]; !ok {
				colSet[k] = struct{}{}
				res.Columns = append(res.Columns, k)
			}
		}
		if err := collector.add(row); err != nil {
			return StructuredQueryResult{}, err
		}
	}
	return collector.finish()
}

type queryRows struct {
	request   StructuredQueryRequest
	result    *StructuredQueryResult
	limit     int
	maxBytes  int
	usedBytes int
	count     int
	sum       float64
	minimum   float64
	maximum   float64
}

func (q *queryRows) add(row map[string]any) error {
	q.result.TotalRows++
	if !matchesRow(row, q.request.WhereEquals, q.request.Contains) {
		return nil
	}
	q.result.MatchedRows++
	aggregate := q.request.Aggregate
	if aggregate == nil {
		q.append(projectRow(row, q.request.Select))
		return nil
	}
	value := row[aggregate.Column]
	if aggregate.Op == "count" {
		if aggregate.Column == "" || value != nil {
			q.count++
		}
		return nil
	}
	if value == nil || value == "" {
		return nil
	}
	var number float64
	switch typed := value.(type) {
	case int64:
		number = float64(typed)
	case float64:
		number = typed
	default:
		return fmt.Errorf("aggregate column %q contains non-numeric data in row %d", aggregate.Column, q.result.TotalRows)
	}
	if q.count == 0 {
		q.minimum, q.maximum = number, number
	} else {
		q.minimum = min(q.minimum, number)
		q.maximum = max(q.maximum, number)
	}
	q.count++
	q.sum += number
	return nil
}

func (q *queryRows) append(row map[string]any) {
	if len(q.result.Rows) >= q.limit {
		q.result.Truncated = true
		return
	}
	encoded, err := json.Marshal(row)
	if err != nil || q.usedBytes+len(encoded)+len(q.result.Rows)+2 > q.maxBytes {
		q.result.Truncated = true
		return
	}
	q.usedBytes += len(encoded)
	// CSV 读取复用行对象，仅复制实际保留的结果。
	q.result.Rows = append(q.result.Rows, maps.Clone(row))
}

func (q *queryRows) finish() (StructuredQueryResult, error) {
	aggregate := q.request.Aggregate
	if aggregate == nil {
		return *q.result, nil
	}
	if aggregate.Column != "" && !slices.Contains(q.result.Columns, aggregate.Column) {
		return StructuredQueryResult{}, fmt.Errorf("unknown aggregate column %q", aggregate.Column)
	}
	var result any
	if aggregate.Op == "count" {
		result = q.count
	} else if q.count != 0 {
		switch aggregate.Op {
		case "sum":
			result = q.sum
		case "avg":
			result = q.sum / float64(q.count)
		case "min":
			result = q.minimum
		case "max":
			result = q.maximum
		}
		if number := result.(float64); math.IsInf(number, 0) || math.IsNaN(number) {
			return StructuredQueryResult{}, errors.New("aggregate result exceeds the numeric range")
		}
	}
	q.result.Columns = []string{aggregate.Op}
	q.append(map[string]any{aggregate.Op: result})
	return *q.result, nil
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
	if f, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsInf(f, 0) && strings.Contains(trimmed, ".") {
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
