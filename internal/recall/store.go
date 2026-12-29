package recall

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
	_ "modernc.org/sqlite"
)

const maxEntryBytes = 1 << 20
const maxSearchResults = 100
const maxEntryTags = 32
const maxEntryFacts = 32

var ErrRevisionConflict = errors.New("RECALL_REVISION_CONFLICT")
var ErrEntryNotFound = errors.New("RECALL_ENTRY_NOT_FOUND")
var ErrRequestConflict = errors.New("RECALL_REQUEST_CONFLICT")
var errScopeRequired = errors.New("RECALL_SCOPE_REQUIRED")
var searchWord = regexp.MustCompile(`[\pL\pN_]+`)

type Authority struct {
	ID         string `json:"authority_id"`
	Epoch      uint64 `json:"authority_epoch"`
	DeviceName string `json:"authority_device_name"`
}

type Entry struct {
	EntryMetadata
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Kind      string    `json:"kind"`
	Scope     string    `json:"scope"`
	Title     string    `json:"title"`
	Revision  uint64    `json:"revision"`
	UpdatedAt time.Time `json:"updated_at"`
	Citation  string    `json:"citation"`
	Snippet   string    `json:"snippet,omitempty"`
	Content   string    `json:"content,omitempty"`
}

type EntryMetadata struct {
	Summary      string            `json:"summary,omitempty"`
	Tags         []string          `json:"tags,omitempty"`
	Workspace    string            `json:"workspace,omitempty"`
	Project      string            `json:"project,omitempty"`
	Task         string            `json:"task,omitempty"`
	Agent        string            `json:"agent,omitempty"`
	Facts        map[string]string `json:"facts,omitempty"`
	SupersededBy string            `json:"superseded_by,omitempty"`
	Confidence   float64           `json:"confidence,omitempty"`
}

type SearchRequest struct {
	Query             string     `json:"query"`
	Scope             string     `json:"scope,omitempty"`
	Kind              string     `json:"kind,omitempty"`
	MaxResults        int        `json:"max_results,omitempty"`
	IncludeSnippet    bool       `json:"include_snippet,omitempty"`
	IncludeSuperseded bool       `json:"include_superseded,omitempty"`
	RelatedTo         string     `json:"related_to,omitempty"`
	Tags              []string   `json:"tags,omitempty"`
	Workspace         string     `json:"workspace,omitempty"`
	Project           string     `json:"project,omitempty"`
	Task              string     `json:"task,omitempty"`
	Agent             string     `json:"agent,omitempty"`
	UpdatedFrom       *time.Time `json:"updated_from,omitempty"`
	UpdatedTo         *time.Time `json:"updated_to,omitempty"`
}

type ReadRequest struct {
	Path     string `json:"path,omitempty"`
	EntryID  string `json:"entry_id,omitempty"`
	Revision uint64 `json:"revision,omitempty"`
}

type WriteRequest struct {
	Path               string         `json:"path"`
	Kind               string         `json:"kind,omitempty"`
	Scope              string         `json:"scope,omitempty"`
	Title              string         `json:"title,omitempty"`
	Content            string         `json:"content,omitempty"`
	Old                string         `json:"old,omitempty"`
	New                string         `json:"new,omitempty"`
	Action             string         `json:"action"`
	ExpectedRevision   *uint64        `json:"expected_revision,omitempty"`
	Preview            bool           `json:"preview,omitempty"`
	Metadata           *EntryMetadata `json:"metadata,omitempty"`
	FactKey            string         `json:"fact_key,omitempty"`
	FactValue          *string        `json:"fact_value,omitempty"`
	SupersedeConflicts bool           `json:"supersede_conflicts,omitempty"`
}

type WriteResult struct {
	Entry         Entry  `json:"entry"`
	Action        string `json:"action"`
	Preview       bool   `json:"preview"`
	Duplicate     bool   `json:"duplicate,omitempty"`
	Committed     bool   `json:"committed"`
	StoreRevision uint64 `json:"store_revision"`
}

type pendingWrite struct {
	Result             WriteResult `json:"result"`
	Body               string      `json:"body,omitempty"`
	RequestID          string      `json:"request_id,omitempty"`
	Fingerprint        string      `json:"fingerprint,omitempty"`
	SupersedeConflicts bool        `json:"supersede_conflicts,omitempty"`
}

type Store struct {
	Authority     Authority
	root          string
	db            *sql.DB
	mu            sync.RWMutex
	capacity      config.RecallCapacitySettings
	embedding     embeddingState
	markdownIssue atomic.Pointer[string]
}

type entryAccessKey struct{}

type entryAccess struct {
	scopes []string
	kinds  []string
}

func restrictedEntries(ctx context.Context) (entryAccess, bool) {
	access, restricted := ctx.Value(entryAccessKey{}).(entryAccess)
	return access, restricted
}

func (a entryAccess) permits(scope, kind string) bool {
	return (len(a.scopes) == 0 || slices.Contains(a.scopes, scope)) &&
		(len(a.kinds) == 0 || slices.ContainsFunc(a.kinds, func(allowed string) bool {
			return canonicalEntryKind(allowed) == canonicalEntryKind(kind)
		}))
}

func canonicalEntryKind(kind string) string {
	if kind == mcpcontract.RecallMarkdownKind {
		return mcpcontract.RecallDocumentKind
	}
	return kind
}

func proposedEntryScope(input WriteRequest, current Entry) (string, string) {
	scope, kind := current.Scope, current.Kind
	if scope == "" {
		scope = "global"
	}
	if input.Scope != "" {
		scope = input.Scope
	}
	if kind == "" {
		kind = input.Kind
		if kind == "" {
			kind = mcpcontract.RecallDocumentKind
		}
	}
	return scope, kind
}

func Open(ctx context.Context, stateRoot string) (*Store, error) {
	root := filepath.Join(stateRoot, "recall")
	unlock, err := filelock.Acquire(ctx, filepath.Join(stateRoot, "recall-initialize.lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	for _, directory := range []string{"documents", "cards", "index", "journal", "snapshots", "exports"} {
		if err := os.MkdirAll(filepath.Join(root, directory), 0700); err != nil {
			return nil, err
		}
	}
	release, err := filelock.Acquire(ctx, filepath.Join(root, "write.lock"))
	if err != nil {
		return nil, err
	}
	defer release()
	authority, err := loadAuthority(root)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "index", "recall.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	store := &Store{Authority: authority, root: root, db: db}
	if err := store.initialize(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func loadAuthority(root string) (Authority, error) {
	filename := filepath.Join(root, "authority.json")
	raw, err := os.ReadFile(filename)
	if errors.Is(err, os.ErrNotExist) {
		id, randomErr := randomID()
		if randomErr != nil {
			return Authority{}, randomErr
		}
		name, _ := os.Hostname()
		authority := Authority{ID: id, Epoch: 1, DeviceName: name}
		if err := writeJSON(filename, authority); err != nil {
			return Authority{}, err
		}
		return authority, nil
	}
	if err != nil {
		return Authority{}, err
	}
	var authority Authority
	if err := json.Unmarshal(raw, &authority); err != nil {
		return Authority{}, err
	}
	if authority.ID == "" || authority.Epoch == 0 {
		return Authority{}, errors.New("invalid Recall authority")
	}
	return authority, nil
}

func (s *Store) initialize(ctx context.Context) error {
	for _, statement := range []string{
		"PRAGMA busy_timeout=5000",
		"PRAGMA journal_mode=WAL",
		"CREATE TABLE IF NOT EXISTS entries (id TEXT PRIMARY KEY, path TEXT NOT NULL UNIQUE, kind TEXT NOT NULL, scope TEXT NOT NULL, title TEXT NOT NULL, revision INTEGER NOT NULL, updated_at TEXT NOT NULL)",
		"CREATE TABLE IF NOT EXISTS inbox (id TEXT PRIMARY KEY, request_id TEXT NOT NULL UNIQUE, state TEXT NOT NULL, created_at TEXT NOT NULL, draft BLOB NOT NULL)",
		"CREATE TABLE IF NOT EXISTS private_notes (id TEXT PRIMARY KEY, path TEXT NOT NULL UNIQUE, revision INTEGER NOT NULL, deleted BOOLEAN NOT NULL)",
		"CREATE TABLE IF NOT EXISTS versions (path TEXT NOT NULL, revision INTEGER NOT NULL, version_json BLOB NOT NULL, PRIMARY KEY(path,revision))",
		"CREATE INDEX IF NOT EXISTS versions_revision ON versions(revision)",
		"CREATE TABLE IF NOT EXISTS entry_supersessions (revision INTEGER PRIMARY KEY, superseded_by TEXT NOT NULL, replacing_revision INTEGER NOT NULL)",
		"CREATE VIRTUAL TABLE IF NOT EXISTS entry_search USING fts5(id UNINDEXED, title, body, tokenize='unicode61')",
		createEmbeddingTable,
		"CREATE TABLE IF NOT EXISTS store_state (id INTEGER PRIMARY KEY CHECK (id=1), revision INTEGER NOT NULL)",
		"INSERT OR IGNORE INTO store_state VALUES (1, 0)",
		"CREATE TABLE IF NOT EXISTS task_directory (requester TEXT NOT NULL, src TEXT NOT NULL, task TEXT NOT NULL, title_norm TEXT NOT NULL, status TEXT NOT NULL, updated INTEGER NOT NULL, fetch_started INTEGER NOT NULL, query_id TEXT NOT NULL, summary BLOB NOT NULL, PRIMARY KEY(requester,src,task))",
		"CREATE INDEX IF NOT EXISTS task_directory_age ON task_directory(fetch_started)",
		"CREATE TABLE IF NOT EXISTS task_directory_revoked (requester TEXT NOT NULL, src TEXT NOT NULL, revoked INTEGER NOT NULL, PRIMARY KEY(requester,src))",
		"CREATE TABLE IF NOT EXISTS write_receipts (request_id TEXT PRIMARY KEY, fingerprint TEXT NOT NULL, result_json BLOB NOT NULL)",
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := s.initializeSubstringSearch(ctx); err != nil {
		return err
	}
	if err := s.initializeWikilinks(ctx); err != nil {
		return err
	}
	return s.recover(ctx)
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Revision(ctx context.Context) (uint64, error) {
	var revision uint64
	err := s.db.QueryRowContext(ctx, "SELECT revision FROM store_state WHERE id=1").Scan(&revision)
	return revision, err
}

func (s *Store) Search(ctx context.Context, input SearchRequest) ([]Entry, error) {
	if input.Kind != "" && input.Kind != "all" && !slices.Contains(mcpcontract.RecallIndexedKinds(), input.Kind) {
		return nil, errors.New("unsupported Recall entry type")
	}
	if input.Scope != "" && !slices.Contains(mcpcontract.RecallEntryScopes(), input.Scope) {
		return nil, errors.New("unsupported Recall entry scope")
	}
	tags, err := normalizeEntryTags(input.Tags)
	if err != nil {
		return nil, err
	}
	if input.UpdatedFrom != nil && input.UpdatedTo != nil && input.UpdatedFrom.After(*input.UpdatedTo) {
		return nil, errors.New("Recall search start time must precede its end time")
	}
	words := searchWord.FindAllString(input.Query, 24)
	model := s.embedding.model.Load()
	var vector []float64
	if model != nil && len(words) > 0 {
		batch, err := model.encodeBatch(ctx, []string{input.Query})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			vector = batch[0]
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	limit := input.MaxResults
	if limit <= 0 {
		limit = 20
	}
	limit = min(limit, maxSearchResults)
	const kindColumn = "CASE e.kind WHEN 'markdown' THEN 'document' ELSE e.kind END"
	cond := "WHERE (? = '' OR e.scope=?) AND (? = '' OR ? = 'all' OR (" + kindColumn + ")=?)"
	kind := canonicalEntryKind(input.Kind)
	args := []any{input.Scope, input.Scope, kind, kind, kind}
	if !input.IncludeSuperseded {
		cond += " AND r.revision IS NULL AND COALESCE(json_extract(CAST(v.version_json AS TEXT), '$.superseded_by'), '') = ''"
	}
	access, _ := restrictedEntries(ctx)
	if input.RelatedTo != "" {
		if !validRecallPath(input.RelatedTo) {
			return nil, errors.New("related_to must be a relative Recall document path")
		}
		anchor, err := s.find(ctx, input.RelatedTo, "")
		if errors.Is(err, ErrEntryNotFound) || err == nil && !access.permits(anchor.Scope, anchor.Kind) {
			return []Entry{}, nil
		}
		if err != nil {
			return nil, err
		}
		cond += ` AND e.id<>? AND (
			e.path IN (SELECT target FROM entry_wikilinks WHERE source=?) OR
			e.id IN (SELECT source FROM entry_wikilinks WHERE target=?))`
		args = append(args, anchor.ID, anchor.ID, anchor.Path)
	}
	kinds := slices.Clone(access.kinds)
	for i, allowed := range kinds {
		kinds[i] = canonicalEntryKind(allowed)
	}
	for _, filter := range []struct {
		column string
		values []string
	}{{"e.scope", access.scopes}, {"(" + kindColumn + ")", kinds}} {
		if len(filter.values) == 0 {
			continue
		}
		cond += " AND " + filter.column + " IN (" + strings.Repeat("?,", len(filter.values)-1) + "?)"
		for _, value := range filter.values {
			args = append(args, value)
		}
	}
	for _, selector := range []struct{ field, value string }{
		{"workspace", input.Workspace}, {"project", input.Project}, {"task", input.Task}, {"agent", input.Agent},
	} {
		if selector.value != "" {
			cond += " AND json_extract(CAST(v.version_json AS TEXT), '$." + selector.field + "') = ?"
			args = append(args, selector.value)
		}
	}
	for _, tag := range tags {
		cond += " AND EXISTS (SELECT 1 FROM json_each(CAST(v.version_json AS TEXT), '$.tags') WHERE value=?)"
		args = append(args, tag)
	}
	for _, bound := range []struct {
		operator string
		value    *time.Time
	}{{">=", input.UpdatedFrom}, {"<=", input.UpdatedTo}} {
		if bound.value != nil {
			// The stored UTC fraction is optional and variable-width. Removing Z
			// preserves timestamp ordering for both whole and fractional seconds.
			cond += " AND rtrim(e.updated_at, 'Z') " + bound.operator + " ?"
			args = append(args, strings.TrimSuffix(bound.value.UTC().Format(time.RFC3339Nano), "Z"))
		}
	}
	const columns = "SELECT e.id,e.path,e.kind,e.scope,e.title,e.revision,e.updated_at," + recallVersionWithSupersession + ","
	const metadata = " LEFT JOIN versions v ON v.path=e.path AND v.revision=e.revision LEFT JOIN entry_supersessions r ON r.revision=v.revision "
	query := columns + "'' FROM entries e" + metadata + cond + " ORDER BY e.revision DESC LIMIT ?"
	if len(words) > 0 {
		for i := range words {
			words[i] = "\"" + words[i] + "\""
		}
		query = columns + "snippet(entry_search,2,'[',']',' … ',24) FROM entry_search JOIN entries e ON e.id=entry_search.id" +
			metadata + cond + " AND entry_search MATCH ? ORDER BY bm25(entry_search), e.revision DESC LIMIT ?"
		args = append(args, strings.Join(words, " AND "))
	}
	rows, err := s.db.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Entry{}
	for rows.Next() {
		entry, err := s.scanSearchEntry(rows, input.IncludeSnippet)
		if err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(words) == 0 {
		return result, nil
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	filterArgs := args[:len(args)-1]
	if len(vector) > 0 {
		embeddingQuery := columns + "'',m.vector FROM entries e JOIN entry_embeddings m ON m.id=e.id AND m.revision=e.revision" +
			metadata + cond + " AND m.model=? AND length(m.vector)>1 ORDER BY e.revision DESC LIMIT 4096"
		ranks, err := s.semanticRanks(ctx, embeddingQuery, append(filterArgs, model.id), vector)
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(ranks) > 0 {
			return combineSearchRanks(result, ranks, limit), nil
		}
	}
	substringQuery := columns + "snippet(entry_substrings,2,'[',']',' … ',24) FROM entry_substrings " +
		"JOIN entries e ON e.id=entry_substrings.id" + metadata + cond +
		" AND entry_substrings MATCH ? ORDER BY bm25(entry_substrings), e.revision DESC, e.id LIMIT ?"
	return s.substringSearch(ctx, substringQuery, filterArgs, input, result, limit)
}

func (s *Store) scanSearchEntry(rows *sql.Rows, includeSnippet bool, extra ...any) (Entry, error) {
	var entry Entry
	var updated string
	var version []byte
	fields := []any{&entry.ID, &entry.Path, &entry.Kind, &entry.Scope, &entry.Title, &entry.Revision, &updated, &version, &entry.Snippet}
	if err := rows.Scan(append(fields, extra...)...); err != nil {
		return Entry{}, err
	}
	if len(version) != 0 {
		if err := json.Unmarshal(version, &entry.EntryMetadata); err != nil {
			return Entry{}, err
		}
	}
	entry.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	entry.Citation = s.citation(entry)
	entry.Facts = nil
	if !includeSnippet {
		entry.Snippet = ""
	}
	return entry, nil
}

func (s *Store) Read(ctx context.Context, input ReadRequest) (Entry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var entry Entry
	var err error
	if input.Revision == 0 {
		entry, err = s.find(ctx, input.Path, input.EntryID)
	} else {
		entry, err = s.findRevision(ctx, input)
	}
	if err != nil {
		return Entry{}, err
	}
	if access, restricted := restrictedEntries(ctx); restricted && !access.permits(entry.Scope, entry.Kind) {
		return Entry{}, ErrEntryNotFound
	}
	var replacement string
	err = s.db.QueryRowContext(ctx, "SELECT superseded_by FROM entry_supersessions WHERE revision=?", entry.Revision).Scan(&replacement)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Entry{}, err
	}
	if replacement != "" {
		entry.SupersededBy = replacement
	}
	raw, err := os.ReadFile(s.versionPath(entry))
	if err != nil {
		return Entry{}, err
	}
	entry.Content = string(raw)
	return entry, nil
}

func (s *Store) find(ctx context.Context, name, id string) (Entry, error) {
	var entry Entry
	var updated string
	var version []byte
	err := s.db.QueryRowContext(ctx, "SELECT e.id,e.path,e.kind,e.scope,e.title,e.revision,e.updated_at,v.version_json FROM entries e LEFT JOIN versions v ON v.path=e.path AND v.revision=e.revision WHERE e.path=? OR e.id=?", name, id).
		Scan(&entry.ID, &entry.Path, &entry.Kind, &entry.Scope, &entry.Title, &entry.Revision, &updated, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrEntryNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	if len(version) != 0 {
		if err := json.Unmarshal(version, &entry.EntryMetadata); err != nil {
			return Entry{}, err
		}
	}
	entry.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	entry.Citation = s.citation(entry)
	return entry, nil
}

func (s *Store) findRevision(ctx context.Context, input ReadRequest) (Entry, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT version_json FROM versions WHERE revision=? AND (path=? OR json_extract(CAST(version_json AS TEXT),'$.id')=?)",
		input.Revision, input.Path, input.EntryID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrEntryNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	var version Version
	if err := json.Unmarshal(raw, &version); err != nil {
		return Entry{}, err
	}
	if version.Action == "delete" {
		return Entry{}, ErrEntryNotFound
	}
	version.Citation = s.citation(version.Entry)
	return version.Entry, nil
}

func (s *Store) Write(ctx context.Context, input WriteRequest, requestID string) (WriteResult, error) {
	return s.write(ctx, input, requestID, "")
}

func (s *Store) write(ctx context.Context, input WriteRequest, requestID, restoreID string) (WriteResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := filelock.Acquire(ctx, filepath.Join(s.root, "write.lock"))
	if err != nil {
		return WriteResult{}, err
	}
	defer release()
	if !input.Preview {
		if err := s.requireWritable(); err != nil {
			return WriteResult{}, err
		}
	}
	if err := s.recover(ctx); err != nil {
		return WriteResult{}, err
	}
	if err := validateWrite(input); err != nil {
		return WriteResult{}, err
	}
	if err := normalizeWriteMetadata(&input); err != nil {
		return WriteResult{}, err
	}
	form, err := json.Marshal(input)
	if err != nil {
		return WriteResult{}, err
	}
	if restoreID != "" {
		form = append(form, '\n')
		form = append(form, restoreID...)
	}
	digest := sha256.Sum256(form)
	fingerprint := hex.EncodeToString(digest[:])
	entry, lookupErr := s.find(ctx, input.Path, "")
	exists := lookupErr == nil
	if lookupErr != nil && !errors.Is(lookupErr, ErrEntryNotFound) {
		return WriteResult{}, lookupErr
	}
	scope, kind := proposedEntryScope(input, entry)
	access, restricted := restrictedEntries(ctx)
	if restricted && exists && !access.permits(entry.Scope, entry.Kind) {
		return WriteResult{}, errScopeRequired
	}
	if requestID != "" && !input.Preview {
		previous, found, err := s.receipt(ctx, requestID, fingerprint)
		if restricted && found && !access.permits(previous.Entry.Scope, previous.Entry.Kind) {
			return WriteResult{}, errScopeRequired
		}
		if err != nil || found {
			return previous, err
		}
	}
	if restricted && !access.permits(scope, kind) {
		return WriteResult{}, errScopeRequired
	}
	if (input.Action == "create") == exists || input.ExpectedRevision != nil && entry.Revision != *input.ExpectedRevision {
		return WriteResult{}, ErrRevisionConflict
	}
	if exists && restoreID != "" && restoreID != entry.ID {
		return WriteResult{}, ErrRevisionConflict
	}
	revision, err := s.Revision(ctx)
	if err != nil {
		return WriteResult{}, err
	}
	var previous string
	if exists {
		content, err := os.ReadFile(s.versionPath(entry))
		if err != nil {
			return WriteResult{}, err
		}
		previous = string(content)
	} else {
		id := restoreID
		if id == "" {
			id, err = randomID()
			if err != nil {
				return WriteResult{}, err
			}
		}
		entry = Entry{ID: id, Path: input.Path, Kind: kind, Title: path.Base(input.Path)}
	}
	original := entry
	entry.Scope = scope
	if input.Metadata != nil {
		entry.EntryMetadata = *input.Metadata
	}
	if input.Title != "" {
		entry.Title = input.Title
	}
	body := input.Content
	switch input.Action {
	case "append":
		body = previous + input.Content
	case "patch":
		if input.Old == "" || strings.Count(previous, input.Old) != 1 {
			return WriteResult{}, ErrRevisionConflict
		}
		body = strings.Replace(previous, input.Old, input.New, 1)
	case "update_fact":
		body = previous
		facts := maps.Clone(entry.Facts)
		if facts == nil {
			facts = make(map[string]string, 1)
		}
		facts[input.FactKey] = *input.FactValue
		if len(facts) > maxEntryFacts {
			return WriteResult{}, errors.New("too many Recall facts")
		}
		entry.Facts = facts
	case "delete":
		body = ""
	}
	if len(body) > maxEntryBytes {
		return WriteResult{}, errors.New("Recall entry exceeds its size limit")
	}
	result := WriteResult{Action: input.Action, Preview: input.Preview, StoreRevision: revision, Entry: entry}
	if exists && input.Action != "delete" && !input.SupersedeConflicts && body == previous && entry.Title == original.Title &&
		entry.Scope == original.Scope && reflect.DeepEqual(entry.EntryMetadata, original.EntryMetadata) {
		result.Duplicate = true
		if requestID != "" && !input.Preview {
			raw, err := json.Marshal(result)
			if err != nil {
				return WriteResult{}, err
			}
			if _, err := s.db.ExecContext(ctx, "INSERT INTO write_receipts VALUES (?,?,?)", requestID, fingerprint, raw); err != nil {
				return WriteResult{}, err
			}
		}
		return result, nil
	}
	entry.Revision = revision + 1
	entry.UpdatedAt = time.Now().UTC()
	entry.Citation = s.citation(entry)
	result.Entry = entry
	if input.Preview {
		return result, nil
	}
	if input.Action != "delete" {
		delta := int64(len(body) - len(previous))
		reserve := recallIndexWriteReserve + int64(2*len(body)+len(form)) + max(0, delta)
		if err := s.checkCapacity(ctx, entry.Kind, delta, reserve); err != nil {
			return WriteResult{}, err
		}
	}
	result.Committed, result.StoreRevision = true, entry.Revision
	pending := pendingWrite{Result: result, Body: body, RequestID: requestID, Fingerprint: fingerprint, SupersedeConflicts: input.SupersedeConflicts}
	if err := writeJSON(s.journalPath(), pending); err != nil {
		return WriteResult{}, err
	}
	if err := s.commit(ctx, pending); err != nil {
		return WriteResult{}, err
	}
	return result, nil
}

func validateWrite(input WriteRequest) error {
	if !validRecallPath(input.Path) {
		return errors.New("Recall path must be a relative document path")
	}
	switch input.Action {
	case "create", "replace", "append", "patch", "delete":
	case "update_fact":
		if !validFactKey(input.FactKey) || input.FactValue == nil || len(*input.FactValue) > 512 {
			return errors.New("update_fact requires a fact key and a value of at most 512 bytes")
		}
	default:
		return errors.New("unsupported Recall write action")
	}
	if input.Kind != "" && !slices.Contains(mcpcontract.RecallIndexedKinds(), input.Kind) {
		return errors.New("unsupported Recall entry type")
	}
	if input.Scope != "" && !slices.Contains(mcpcontract.RecallEntryScopes(), input.Scope) {
		return errors.New("unsupported Recall entry scope")
	}
	return nil
}

func validRecallPath(name string) bool {
	return name != "" && name != "." && name != ".." && path.Clean(name) == name &&
		!path.IsAbs(name) && !strings.HasPrefix(name, "../") && !strings.ContainsAny(name, "\\:\x00") && len(name) <= 512
}

func normalizeEntryTags(values []string) ([]string, error) {
	if len(values) > maxEntryTags {
		return nil, errors.New("too many Recall tags")
	}
	var tags []string
	for _, value := range values {
		tag := strings.ToLower(strings.TrimSpace(value))
		if tag == "" || len(tag) > 96 {
			return nil, errors.New("Recall tags must be nonempty and at most 96 bytes")
		}
		tags = append(tags, tag)
	}
	slices.Sort(tags)
	return slices.Compact(tags), nil
}

func validFactKey(key string) bool {
	return key != "" && len(key) <= 96 && strings.TrimSpace(key) == key
}

func normalizeWriteMetadata(input *WriteRequest) error {
	if input.Metadata == nil {
		return nil
	}
	metadata := *input.Metadata
	if len(metadata.SupersededBy) > 128 || !(metadata.Confidence >= 0 && metadata.Confidence <= 1) {
		return errors.New("invalid Recall supersession or confidence metadata")
	}
	tags, err := normalizeEntryTags(metadata.Tags)
	if err != nil {
		return err
	}
	metadata.Tags = tags
	if len(metadata.Summary) > 2048 ||
		len(metadata.Workspace) > 128 || len(metadata.Project) > 128 ||
		len(metadata.Task) > 128 || len(metadata.Agent) > 128 {
		return errors.New("Recall entry metadata exceeds its size limit")
	}
	if len(metadata.Facts) > maxEntryFacts {
		return errors.New("too many Recall facts")
	}
	for key, value := range metadata.Facts {
		if !validFactKey(key) || len(value) > 512 {
			return errors.New("invalid Recall fact key or value")
		}
	}
	if len(metadata.Facts) == 0 {
		metadata.Facts = nil
	}
	input.Metadata = &metadata
	return nil
}

func (s *Store) receipt(ctx context.Context, id, fingerprint string) (WriteResult, bool, error) {
	var recorded string
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT fingerprint,result_json FROM write_receipts WHERE request_id=?", id).Scan(&recorded, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return WriteResult{}, false, nil
	}
	if err != nil {
		return WriteResult{}, false, err
	}
	if recorded != fingerprint {
		return WriteResult{}, false, ErrRequestConflict
	}
	var result WriteResult
	err = json.Unmarshal(raw, &result)
	result.Duplicate = true
	return result, true, err
}

func (s *Store) recover(ctx context.Context) error {
	raw, err := os.ReadFile(s.journalPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var pending pendingWrite
	if err := json.Unmarshal(raw, &pending); err != nil {
		return err
	}
	current, err := s.Revision(ctx)
	if err != nil {
		return err
	}
	if current >= pending.Result.StoreRevision {
		return os.Remove(s.journalPath())
	}
	return s.commit(ctx, pending)
}

func (s *Store) commit(ctx context.Context, pending pendingWrite) error {
	entry := pending.Result.Entry
	filename := s.contentPath(entry)
	deleted := pending.Result.Action == "delete"
	if deleted {
		if err := os.Remove(filename); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if err := atomicfile.Write(filename, []byte(pending.Body), 0600); err != nil {
			return err
		}
		if err := atomicfile.Write(s.versionPath(entry), []byte(pending.Body), 0600); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_search WHERE id=?", entry.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_substrings WHERE id=?", entry.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM entry_wikilinks WHERE source=?", entry.ID); err != nil {
		return err
	}
	if deleted {
		if _, err := tx.ExecContext(ctx, "DELETE FROM entry_embeddings WHERE id=?", entry.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM entries WHERE id=?", entry.ID); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, "INSERT INTO entries VALUES (?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET scope=excluded.scope,title=excluded.title,revision=excluded.revision,updated_at=excluded.updated_at",
			entry.ID, entry.Path, entry.Kind, entry.Scope, entry.Title, entry.Revision, entry.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO entry_search VALUES (?,?,?)", entry.ID, entry.Title, pending.Body); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO entry_substrings VALUES (?,?,?)", entry.ID, entry.Title, pending.Body); err != nil {
			return err
		}
		if err := indexWikilinks(ctx, tx, entry.ID, entry.Path, pending.Body); err != nil {
			return err
		}
	}
	version, err := json.Marshal(Version{Entry: entry, Action: pending.Result.Action})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO versions VALUES (?,?,?)", entry.Path, entry.Revision, version); err != nil {
		return err
	}
	if !deleted && pending.SupersedeConflicts && len(entry.Facts) != 0 {
		if err := supersedeConflictingFacts(ctx, tx, entry, version); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE store_state SET revision=? WHERE id=1", entry.Revision); err != nil {
		return err
	}
	if pending.RequestID != "" {
		raw, err := json.Marshal(pending.Result)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO write_receipts VALUES (?,?,?)", pending.RequestID, pending.Fingerprint, raw); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return os.Remove(s.journalPath())
}

func (s *Store) versionPath(entry Entry) string {
	return filepath.Join(s.root, "journal", fmt.Sprintf("%s-%d.md", entry.ID, entry.Revision))
}

func (s *Store) contentPath(entry Entry) string {
	dir := "documents"
	if entry.Kind == "card" {
		dir = "cards"
	}
	return filepath.Join(s.root, dir, entry.ID+".md")
}

func (s *Store) citation(entry Entry) string {
	return fmt.Sprintf("recall://%s/%s?revision=%d", s.Authority.ID, entry.ID, entry.Revision)
}

func (s *Store) journalPath() string { return filepath.Join(s.root, "journal", "pending.json") }

func writeJSON(filename string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return atomicfile.Write(filename, raw, 0600)
}
