package office

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite"
)

func querySQLite(ctx context.Context, req StructuredQueryRequest, source io.Reader, limit, maxBytes int) (StructuredQueryResult, error) {
	if req.Table == "" {
		return StructuredQueryResult{}, errors.New("a SQLite table name is required")
	}
	// 从已验证的文件句柄复制独立快照，SQLite 不会自行重新打开工作区路径。
	const maxDatabaseBytes = 64 << 20
	var header [100]byte
	if _, err := io.ReadFull(source, header[:]); err != nil || string(header[:16]) != "SQLite format 3\x00" {
		return StructuredQueryResult{}, errors.New("invalid SQLite database header")
	}
	if header[18] != 1 || header[19] != 1 {
		return StructuredQueryResult{}, errors.New("export a standalone SQLite snapshot before querying a WAL-mode database")
	}
	snapshotDir, err := os.MkdirTemp("", "actovo-sqlite-")
	if err != nil {
		return StructuredQueryResult{}, err
	}
	defer os.RemoveAll(snapshotDir)
	path := filepath.Join(snapshotDir, "snapshot.sqlite")
	snapshot, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return StructuredQueryResult{}, err
	}
	if _, err := snapshot.Write(header[:]); err != nil {
		_ = snapshot.Close()
		return StructuredQueryResult{}, err
	}
	written, err := io.Copy(snapshot, io.LimitReader(source, maxDatabaseBytes-int64(len(header))+1))
	if err := errors.Join(err, snapshot.Close()); err != nil {
		return StructuredQueryResult{}, err
	}
	if written+int64(len(header)) > maxDatabaseBytes {
		return StructuredQueryResult{}, errors.New("SQLite snapshot exceeds 64 MiB")
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&immutable=1"}
	if runtime.GOOS == "windows" && !strings.HasPrefix(uri.Path, "/") {
		uri.Path = "/" + uri.Path
	}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return StructuredQueryResult{}, err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return StructuredQueryResult{}, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA trusted_schema=OFF; PRAGMA query_only=ON"); err != nil {
		return StructuredQueryResult{}, err
	}
	var table string
	err = conn.QueryRowContext(ctx, "SELECT name FROM main.sqlite_schema WHERE type='table' AND rootpage > 0 AND name = ? COLLATE NOCASE", req.Table).Scan(&table)
	if errors.Is(err, sql.ErrNoRows) {
		return StructuredQueryResult{}, fmt.Errorf("ordinary SQLite table %q was not found", req.Table)
	}
	if err != nil {
		return StructuredQueryResult{}, err
	}
	rows, err := conn.QueryContext(ctx, `SELECT * FROM main."`+strings.ReplaceAll(table, `"`, `""`)+`"`)
	if err != nil {
		return StructuredQueryResult{}, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return StructuredQueryResult{}, err
	}
	result := StructuredQueryResult{
		Path: req.Path, Format: "sqlite", Columns: columns,
		Rows: make([]map[string]any, 0, min(limit, 32)),
	}
	collector := queryRows{request: req, result: &result, limit: limit, maxBytes: maxBytes}
	values, destinations := make([]any, len(columns)), make([]any, len(columns))
	for i := range destinations {
		destinations[i] = &values[i]
	}
	row := make(map[string]any, len(columns))
	for rows.Next() {
		if err := rows.Scan(destinations...); err != nil {
			return StructuredQueryResult{}, err
		}
		for i, column := range columns {
			row[column] = values[i]
		}
		if err := collector.add(row); err != nil {
			return StructuredQueryResult{}, err
		}
	}
	if err := rows.Err(); err != nil {
		return StructuredQueryResult{}, err
	}
	return collector.finish()
}
