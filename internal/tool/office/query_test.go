package office

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueryStructuredDataCSVFilterProjectionAndTruncation(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "sales.csv")
	content := "id,region,amount\n1,tokyo,120\n2,osaka,80\n3,tokyo,240\n"
	if err := os.WriteFile(csvPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := QueryStructuredData(StructuredQueryRequest{
		Path:        csvPath,
		Select:      []string{"id", "amount"},
		WhereEquals: map[string]string{"region": "tokyo"},
		Limit:       10,
	})
	if err != nil {
		t.Fatalf("QueryStructuredData failed: %v", err)
	}
	if res.TotalRows != 3 || res.MatchedRows != 2 || len(res.Rows) != 2 {
		t.Fatalf("unexpected query result: %+v", res)
	}
	if _, hasRegion := res.Rows[0]["region"]; hasRegion {
		t.Fatalf("Select projection should omit region column: %+v", res.Rows[0])
	}
}

func TestQueryStructuredDataAggregatesAllMatchingRows(t *testing.T) {
	const rows = 100_000
	const wanted = "east,120," + "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz\n"
	const ignored = "west,300,ignored\n"
	content := "region,amount,note\n" + strings.Repeat(wanted+ignored, rows)
	req := StructuredQueryRequest{
		Path: "sales.csv", Aggregate: &QueryAggregate{Op: "sum", Column: "amount"},
		WhereEquals: map[string]string{"region": "east"}, Limit: 1, MaxBytes: 4096,
	}
	got, err := ReadStructuredData(t.Context(), req, strings.NewReader(content))
	if err != nil || got.TotalRows != 2*rows || got.MatchedRows != rows || got.Truncated ||
		len(got.Rows) != 1 || got.Rows[0]["sum"] != float64(120*rows) {
		t.Fatalf("聚合结果错误: %+v, %v", got, err)
	}
	encoded, err := json.Marshal(got)
	if err != nil || len(encoded) > 4096 {
		t.Fatalf("聚合结果超过 4 KiB: %d 字节, %v", len(encoded), err)
	}
	t.Logf("实际输入 %d 字节，结果 %d 字节", len(content), len(encoded))
	req.WhereEquals = nil
	if _, err := ReadStructuredData(t.Context(), req, strings.NewReader("region,amount\neast,unknown\n")); err == nil {
		t.Fatal("数值聚合接受了非法数据")
	}
}

func TestQueryStructuredDataReadsOnlySQLiteTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sales.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(context.Background(), `
		CREATE TABLE "Q""1" (region TEXT, amount INTEGER);
		INSERT INTO "Q""1" VALUES ('east', 30), ('east', 50), ('west', 10);
		CREATE VIEW report AS SELECT * FROM "Q""1";
	`)
	if closeErr := db.Close(); err != nil || closeErr != nil {
		t.Fatalf("创建 SQLite 样本: %v, %v", err, closeErr)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	req := StructuredQueryRequest{Path: path, Table: `Q"1`, WhereEquals: map[string]string{"region": "east"}, Aggregate: &QueryAggregate{Op: "avg", Column: "amount"}}
	got, err := QueryStructuredData(req)
	if err != nil || got.Format != "sqlite" || got.MatchedRows != 2 || len(got.Rows) != 1 || got.Rows[0]["avg"] != float64(40) {
		t.Fatalf("SQLite 聚合结果错误: %+v, %v", got, err)
	}
	req.Table = "report"
	if _, err := QueryStructuredData(req); err == nil {
		t.Fatal("SQLite 视图被当作普通表执行")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("SQLite 查询改写了源文件: %v", err)
	}
}
