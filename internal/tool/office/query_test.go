package office

import (
	"os"
	"path/filepath"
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
