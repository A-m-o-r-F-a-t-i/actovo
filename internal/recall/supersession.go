package recall

import (
	"context"
	"database/sql"
)

const recallVersionWithSupersession = `CASE WHEN r.revision IS NULL THEN v.version_json
	ELSE json_set(CAST(v.version_json AS TEXT), '$.superseded_by', r.superseded_by) END`

// supersedeConflictingFacts 保留旧修订及其正文，只为同一主题的结构化事实记录替代关系。
func supersedeConflictingFacts(ctx context.Context, tx *sql.Tx, current Entry, version []byte) error {
	_, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO entry_supersessions(revision,superseded_by,replacing_revision)
		SELECT e.revision, ?, ? FROM entries e JOIN versions v ON v.path=e.path AND v.revision=e.revision
		WHERE e.id<>? AND e.scope=? AND trim(e.title)=trim(?)
			AND (CASE e.kind WHEN 'markdown' THEN 'document' ELSE e.kind END)=?
			AND COALESCE(json_extract(CAST(v.version_json AS TEXT), '$.superseded_by'), '')=''
			AND COALESCE(json_extract(CAST(v.version_json AS TEXT), '$.workspace'), '')=?
			AND COALESCE(json_extract(CAST(v.version_json AS TEXT), '$.project'), '')=?
			AND COALESCE(json_extract(CAST(v.version_json AS TEXT), '$.task'), '')=?
			AND EXISTS (SELECT 1 FROM json_each(CAST(v.version_json AS TEXT), '$.facts') old
				JOIN json_each(?, '$.facts') incoming ON old.key=incoming.key WHERE old.value<>incoming.value)`,
		current.ID, current.Revision, current.ID, current.Scope, current.Title, canonicalEntryKind(current.Kind),
		current.Workspace, current.Project, current.Task, string(version))
	return err
}
