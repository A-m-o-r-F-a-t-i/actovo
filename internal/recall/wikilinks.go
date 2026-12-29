package recall

import (
	"context"
	"database/sql"
	"path"
	"strings"
)

func (s *Store) initializeWikilinks(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='entry_wikilinks')").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE entry_wikilinks (source TEXT NOT NULL, target TEXT NOT NULL, PRIMARY KEY(source,target)) WITHOUT ROWID;
		CREATE INDEX entry_wikilinks_target ON entry_wikilinks(target,source)`); err != nil {
		return err
	}
	// 单个事务补录历史正文，并分批释放查询游标，避免高峰内存随知识库增长。
	type document struct {
		rowID          int64
		id, path, body string
	}
	var after int64
	for {
		rows, err := tx.QueryContext(ctx, `SELECT f.rowid,e.id,e.path,f.body FROM entry_search f JOIN entries e ON e.id=f.id
			WHERE f.rowid>? AND instr(f.body,'[[')>0 ORDER BY f.rowid LIMIT 16`, after)
		if err != nil {
			return err
		}
		var batch []document
		for rows.Next() {
			var item document
			if err := rows.Scan(&item.rowID, &item.id, &item.path, &item.body); err != nil {
				_ = rows.Close()
				return err
			}
			batch = append(batch, item)
		}
		rowErr := rows.Err()
		_ = rows.Close()
		if rowErr != nil {
			return rowErr
		}
		if len(batch) == 0 {
			return tx.Commit()
		}
		for _, item := range batch {
			if err := indexWikilinks(ctx, tx, item.id, item.path, item.body); err != nil {
				return err
			}
		}
		after = batch[len(batch)-1].rowID
	}
}

func indexWikilinks(ctx context.Context, tx *sql.Tx, sourceID, sourcePath, body string) error {
	for _, link := range ExtractWikilinks(body) {
		target, _, _ := strings.Cut(link, "#")
		target = strings.TrimSpace(target)
		if target == "" || path.IsAbs(target) {
			continue
		}
		// 短名称和显式相对路径以当前文档为起点，完整路径以 Recall 根目录为起点。
		if !strings.Contains(target, "/") || strings.HasPrefix(target, "./") || strings.HasPrefix(target, "../") {
			target = path.Join(path.Dir(sourcePath), target)
		}
		if path.Ext(target) == "" {
			target += ".md"
		}
		if !validRecallPath(target) || target == sourcePath {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO entry_wikilinks VALUES (?,?)", sourceID, target); err != nil {
			return err
		}
	}
	return nil
}
