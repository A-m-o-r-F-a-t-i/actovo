package recall

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

type taskDirectoryCache struct {
	db        *sql.DB
	retention time.Duration
}

func (c taskDirectoryCache) Read(ctx context.Context, requester, source, query, status string, minimum time.Time) ([]wire.Task, time.Time, error) {
	rows, err := c.db.QueryContext(ctx, `
SELECT summary,fetch_started FROM task_directory
WHERE requester=? AND src=? AND fetch_started>=? AND instr(title_norm,?)>0 AND (?='' OR status=?)
ORDER BY updated DESC,task`, requester, source, minimum.UnixNano(), strings.ToLower(query), status, status)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rows.Close()
	var tasks []wire.Task
	var oldest time.Time
	for rows.Next() {
		var summary []byte
		var observed int64
		if err := rows.Scan(&summary, &observed); err != nil {
			return nil, time.Time{}, err
		}
		var task wire.Task
		if err := json.Unmarshal(summary, &task); err != nil {
			return nil, time.Time{}, err
		}
		fetchedAt := time.Unix(0, observed).UTC()
		if oldest.IsZero() || fetchedAt.Before(oldest) {
			oldest = fetchedAt
		}
		tasks = append(tasks, task)
	}
	return tasks, oldest, rows.Err()
}

func (c taskDirectoryCache) Store(ctx context.Context, requester, source, queryID string, started time.Time, tasks []wire.Task, complete bool) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	allowed, err := taskQueryCanContinue(ctx, tx, requester, source, started)
	if err != nil || !allowed {
		return err
	}
	statement, err := tx.PrepareContext(ctx, `
INSERT INTO task_directory(requester,src,task,title_norm,status,updated,fetch_started,query_id,summary)
VALUES(?,?,?,?,?,?,?,?,?)
ON CONFLICT(requester,src,task) DO UPDATE SET title_norm=excluded.title_norm,status=excluded.status,updated=excluded.updated,
fetch_started=excluded.fetch_started,query_id=excluded.query_id,summary=excluded.summary
WHERE excluded.fetch_started>=task_directory.fetch_started`)
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, task := range tasks {
		summary, err := json.Marshal(task)
		if err != nil {
			return err
		}
		if _, err := statement.ExecContext(ctx, requester, source, task.TaskID, strings.ToLower(task.Title), task.Status,
			task.UpdatedAt.UnixNano(), started.UnixNano(), queryID, summary); err != nil {
			return err
		}
	}
	if complete {
		if _, err := tx.ExecContext(ctx, "DELETE FROM task_directory WHERE requester=? AND src=? AND fetch_started<? AND query_id<>?",
			requester, source, started.UnixNano(), queryID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM task_directory WHERE fetch_started<?", time.Now().Add(-c.retention).UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}

func (c taskDirectoryCache) Revoke(ctx context.Context, requester, source string) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "REPLACE INTO task_directory_revoked(requester,src,revoked) VALUES(?,?,?)",
		requester, source, time.Now().UnixNano()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM task_directory WHERE requester=? AND src=?", requester, source); err != nil {
		return err
	}
	return tx.Commit()
}

func (c taskDirectoryCache) CanContinue(ctx context.Context, requester, source string, started time.Time) (bool, error) {
	return taskQueryCanContinue(ctx, c.db, requester, source, started)
}

func taskQueryCanContinue(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, requester, source string, started time.Time) (bool, error) {
	var allowed bool
	err := db.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM task_directory_revoked WHERE requester=? AND src=? AND revoked>?)",
		requester, source, started.UnixNano()).Scan(&allowed)
	return allowed, err
}
