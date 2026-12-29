package app

import (
	"context"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	toolfile "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/file"
)

const continueResultTool = "continue_tool_result"

type toolResultPermissionRevision struct{}

func (snapshot *structuredOutputSnapshot) retainedSize() int {
	return len(snapshot.Encoded) + len(snapshot.FileText)
}

func continueResultToolSpec() ToolSpec {
	return ToolSpec{
		Name: continueResultTool, DefaultVisible: true,
		Title:       "Continue retained tool result",
		Description: "Read the next page from an immutable retained result. Use the opaque cursor returned in delivery.continuation.",
		Annotations: readOnlyToolAnnotations(false),
		Contract: func(name string, _ config.Config) (ToolContract, bool) {
			input := toolcontract.InputObject(map[string]any{
				"cursor":    map[string]any{"type": "string", "minLength": 1},
				"max_chars": toolcontract.BoundedInteger("Maximum page characters.", 1, toolcontract.ModelVisibleTotalChars),
			}, "cursor")
			return newToolContract(name, input, toolcontract.OpenObject("One retained result page.")), true
		},
		Handler: func(context.Context, *Runtime, map[string]any) (Result, error) {
			return nil, toolError("CURSOR_NOT_FOUND", "The result cursor is unavailable.", "validation")
		},
	}
}

type responseCharacterLimitKey struct{}

func WithResponseCharacterLimit(ctx context.Context, limit int) context.Context {
	return context.WithValue(ctx, responseCharacterLimitKey{}, limit)
}

func (r *Runtime) resultPageLimit(ctx context.Context, requested int) int {
	limit := toolcontract.ModelVisibleTotalChars
	if transportLimit, _ := ctx.Value(responseCharacterLimitKey{}).(int); transportLimit > 0 {
		limit = min(limit, transportLimit)
	}
	policy, ok := ctx.Value(outputPolicyContextKey{}).(config.ToolOutputSettings)
	if !ok {
		policy = r.MCPPresentationSettings().ToolOutput
	}
	if policy.Enabled && policy.MaxChars > 0 {
		limit = min(limit, policy.MaxChars)
	}
	if requested > 0 {
		limit = min(limit, requested)
	}
	return limit
}

func (r *Runtime) readFileRange(ctx context.Context, request toolfile.ReadRequest) (Result, error) {
	start := 1
	if request.StartLine != nil {
		start = *request.StartLine
	}
	if start < 1 || request.EndLine != nil && *request.EndLine < start {
		return nil, toolError("INVALID_LINE_RANGE", "Use a positive inclusive line range.", "validation")
	}
	request.SourceRevision = request.ExpectedRevision
	requestedLimit := 0
	if request.MaxChars != nil {
		requestedLimit = *request.MaxChars
	}
	limit := r.resultPageLimit(ctx, requestedLimit)
	chunkLimit := toolfile.MaxTextOutputBytes
	request.MaxBytes = &chunkLimit
	raw, err := r.files.ReadFile(ctx, request)
	if err != nil {
		return nil, err
	}
	total := integerArgument(raw["total_lines"])
	if start > total {
		return nil, toolError("LINE_RANGE_OUT_OF_BOUNDS", "The first requested line follows the end of the file.", "validation")
	}
	resolvedEnd := total
	requestedRange := map[string]any{"start_line": start}
	if request.EndLine != nil {
		resolvedEnd = min(total, *request.EndLine)
		requestedRange["end_line"] = *request.EndLine
	}

	var text strings.Builder
	text.WriteString(stringArg(raw, "content"))
	revision := stringArg(raw, "source_revision")
	next, end := int64(integerArgument(raw["next_offset"])), int64(integerArgument(raw["range_end"]))
	request.StartLine, request.EndLine, request.SourceRevision = nil, nil, revision
	for next < end {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		request.Offset, request.EndOffset = &next, &end
		chunk, err := r.files.ReadFile(ctx, request)
		if err != nil {
			return nil, err
		}
		position := int64(integerArgument(chunk["next_offset"]))
		if position <= next {
			return nil, toolError("CURSOR_NO_PROGRESS", "The source could not advance to the next UTF-8 boundary.", "runtime")
		}
		text.WriteString(stringArg(chunk, "content"))
		next = position
	}

	metadata := Result{
		"path": raw["path"], "encoding": raw["encoding"], "size_bytes": raw["size_bytes"],
		"total_lines": total, "source_revision": revision,
		"requested_range": requestedRange,
		"resolved_range":  map[string]any{"start_line": start, "end_line": resolvedEnd},
	}
	_, encoded, err := cloneStructuredResult(metadata)
	if err != nil {
		return nil, err
	}
	binding := activity.FromContext(ctx)
	permissionRevision, _ := ctx.Value(toolResultPermissionRevision{}).(uint64)
	now := time.Now()
	snapshot := &structuredOutputSnapshot{
		Tool: "read_file", Binding: binding, Encoded: encoded, FileText: text.String(), FilePath: request.Path,
		FileRevision: revision, PageBudget: limit, PermissionRevision: permissionRevision,
		CreatedAt: now, ExpiresAt: now.Add(structuredSnapshotTTL), SourceComplete: true,
	}
	position := structuredPageState{PathIndex: start}
	if !fileRangeNeedsCursor(snapshot, metadata, position, limit) {
		return r.fileRangePage(snapshot, metadata, position, limit)
	}
	snapshot, err = r.storeStructuredSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	return r.fileRangePage(snapshot, metadata, position, limit)
}

// Count the page metadata before filling content. Reserve the maximum numeric
// widths in this retained range and the exact continuation identifier width.
func fileRangeBodyBudget(snapshot *structuredOutputSnapshot, metadata Result, limit int, paged bool) int {
	draft := maps.Clone(metadata)
	lastLine := integerArgument(metadata["total_lines"]) + 1
	class := toolcontract.ClassifyOutput("read_file", map[string]any{"path": snapshot.FilePath})
	delivery := describeFileRangePage(draft, limit, lastLine, lastLine, "", paged, class)
	if paged {
		hexID := strings.Repeat("0", structuredIDBytes*2)
		draft["continuation_chain_id"] = structuredSnapshotPrefix + hexID
		draft["next_start_line"] = lastLine
		setFileRangeFragment(draft, len(snapshot.FileText), len(snapshot.FileText), false)
		delivery["continuation"] = map[string]any{"cursor": structuredCursorPrefix + hexID}
	}
	overhead, _ := toolcontract.JSONChars(draft)
	return min(toolcontract.ModelVisibleBodyChars, limit-overhead)
}

func describeFileRangePage(page Result, limit, start, end int, content string, more bool, class toolcontract.OutputClass) map[string]any {
	delivery := map[string]any{
		"complete": !more, "limit_chars": limit, "class": class,
		"sequence_complete": !more, "continuation_required": more, "continuation_available": more,
	}
	page["content"] = content
	page["start_line"], page["end_line"] = start, end
	page["delivered_range"] = map[string]any{"start_line": start, "end_line": end}
	page["has_more"], page["truncated"], page["source_complete"] = more, more, true
	page["delivery"] = delivery
	return delivery
}

func setFileRangeFragment(page Result, bytes, chars int, complete bool) {
	page["long_line_fragment"] = true
	page["line_offset_bytes"] = bytes
	page["line_offset_chars"] = chars
	page["fragment_complete"] = complete
}

func fileRangeNeedsCursor(snapshot *structuredOutputSnapshot, metadata Result, position structuredPageState, limit int) bool {
	text := snapshot.FileText[position.ItemIndex:]
	return len(toolcontract.JSONTextPrefix(text, fileRangeBodyBudget(snapshot, metadata, limit, false))) < len(text)
}

func (r *Runtime) fileRangePage(snapshot *structuredOutputSnapshot, metadata Result, position structuredPageState, limit int) (Result, error) {
	start := position.ItemIndex
	text := snapshot.FileText[start:]
	if start > position.FileLineStart {
		if newline := strings.IndexByte(text, '\n'); newline >= 0 {
			text = text[:newline+1]
		}
	}
	content := toolcontract.JSONTextPrefix(text, fileRangeBodyBudget(snapshot, metadata, limit, snapshot.ID != ""))
	if text != "" && content == "" {
		return nil, toolError("CURSOR_NO_PROGRESS", "The page limit cannot carry the next character and required metadata.", "validation")
	}
	fragment := start > position.FileLineStart
	if len(content) < len(text) {
		if newline := strings.LastIndexByte(content, '\n'); newline >= 0 {
			content = content[:newline+1]
		} else {
			fragment = true
		}
	}
	end := start + len(content)
	more := end < len(snapshot.FileText)
	nextLine := position.PathIndex + strings.Count(content, "\n")
	endLine := nextLine
	endsAtLine := strings.HasSuffix(content, "\n")
	if endsAtLine {
		endLine--
	}
	class := toolcontract.ClassifyOutput("read_file", map[string]any{"path": snapshot.FilePath})
	delivery := describeFileRangePage(metadata, limit, position.PathIndex, max(position.PathIndex, endLine), content, more, class)
	if snapshot.ID != "" {
		metadata["continuation_chain_id"] = snapshot.ID
	}
	if fragment {
		setFileRangeFragment(metadata, start-position.FileLineStart, position.FileLineChars, endsAtLine || !more)
	}
	if more {
		next := structuredPageState{PathIndex: nextLine, ItemIndex: end, FileLineStart: end}
		if !endsAtLine {
			next.FileLineStart = position.FileLineStart
			next.FileLineChars = position.FileLineChars + utf8.RuneCountInString(content)
		}
		cursor, err := r.newStructuredCursor(snapshot.ID, next)
		if err != nil {
			return nil, toolError("SNAPSHOT_EVICTED", "The retained range is unavailable.", "runtime")
		}
		delivery["continuation"] = map[string]any{"cursor": cursor}
		metadata["next_start_line"] = nextLine
	}
	return metadata, nil
}

func (r *Runtime) continueToolResult(ctx context.Context, p *preparedExecution) (Result, error) {
	cursor := stringArg(p.args, "cursor")
	position, snapshot, err := r.retainedCursor(cursor)
	if err != nil {
		return nil, err
	}
	isRequiredPage := usesUnifiedRequiredContinuation(snapshot.Tool) && snapshot.Required
	isDeviceMCP := snapshot.Tool == deviceMCPCall
	if !isRequiredPage && !isDeviceMCP && (snapshot.FilePath == "" || snapshot.PageBudget == 0) {
		return nil, toolError("CURSOR_KIND_MISMATCH", "This cursor belongs to a different pagination entry point.", "validation")
	}
	if err := r.authorizeCursorScope(ctx, snapshot, p.state.binding, p.decision.Revision); err != nil {
		return nil, err
	}
	p.continuation = continuationPage(snapshot, position)
	metadata, err := decodeStructuredResult(snapshot.Encoded)
	if err != nil {
		return nil, err
	}
	requested := integerArgument(p.args["max_chars"])
	limit := r.resultPageLimit(ctx, requested)
	if isRequiredPage {
		return r.continueRequiredPage(ctx, p, snapshot, position, metadata, limit)
	}
	r.structuredOutputMu.Lock()
	current, retained := r.structuredCursors[cursor]
	if !retained {
		r.structuredOutputMu.Unlock()
		return nil, toolError("SNAPSHOT_EVICTED", "The retained source is unavailable.", "validation")
	}
	if current.PageBudget == 0 {
		current.PageBudget = limit
		r.structuredCursors[cursor] = current
	}
	r.structuredOutputMu.Unlock()
	pageBudget := current.PageBudget
	if requested != 0 {
		if limit > current.PageBudget {
			return nil, toolError("INVALID_ARGUMENTS", "Use a page budget less than or equal to the first page for this cursor.", "validation")
		}
		pageBudget = limit
	}
	if isDeviceMCP {
		return r.continueDeviceMCPResult(snapshot, position, metadata, pageBudget)
	}
	return r.fileRangePage(snapshot, metadata, structuredPageState{
		PathIndex: position.PathIndex, ItemIndex: position.ItemIndex,
		FileLineStart: position.FileLineStart, FileLineChars: position.FileLineChars,
	}, pageBudget)
}

func requiredPageDelivery(budget int, cursor string, complete bool) map[string]any {
	delivery := map[string]any{
		"class": toolcontract.OutputRequiredFull, "complete": complete, "limit_chars": budget,
		"sequence_complete": complete, "continuation_required": !complete, "continuation_available": cursor != "",
	}
	if cursor != "" {
		delivery["continuation"] = map[string]any{"cursor": cursor}
	}
	return delivery
}

func (r *Runtime) continueRequiredPage(ctx context.Context, p *preparedExecution, snapshot *structuredOutputSnapshot, position structuredOutputCursor, source Result, limit int) (Result, error) {
	if snapshot.OutputFailure != nil {
		return nil, cloneOutputFailure(snapshot.OutputFailure)
	}
	if limit < snapshot.PageBudget {
		return nil, toolError("INVALID_ARGUMENTS", "The retained result requires its original page budget.", "validation")
	}
	if snapshot.Tool == "workspace_context" {
		stamp, err := r.contextContinuationStamp(ctx, snapshot.ContextWorkdir, snapshot.Binding)
		if err != nil {
			return nil, err
		}
		if snapshot.ContextGuardStamp == "" || stamp != snapshot.ContextGuardStamp {
			return nil, toolError("SOURCE_CHANGED", "Workspace rules changed. Get a new Context revision.", "conflict")
		}
	}
	resume := &structuredOutputResume{Snapshot: *snapshot, ItemIndex: position.ItemIndex, Cursor: stringArg(p.args, "cursor")}
	projection := *p
	projection.spec.Name = snapshot.Tool
	projection.structuredResume = resume
	page := r.applyRequiredOutputPolicy(&projection, source)
	p.structuredResume = resume
	return page, nil
}

func (r *Runtime) retainedCursor(cursor string) (structuredOutputCursor, *structuredOutputSnapshot, error) {
	r.structuredOutputMu.Lock()
	position, found := r.structuredCursors[cursor]
	snapshot := cloneStructuredSnapshot(r.structuredSnapshots[position.SnapshotID])
	r.structuredOutputMu.Unlock()
	if !found {
		return position, nil, toolError("CURSOR_NOT_FOUND", "The result cursor is unavailable.", "validation")
	}
	if time.Now().After(position.ExpiresAt) {
		return position, nil, toolError("CURSOR_EXPIRED", "The result cursor has expired.", "validation")
	}
	if snapshot == nil {
		return position, nil, toolError("SNAPSHOT_EVICTED", "The retained source is unavailable.", "validation")
	}
	return position, snapshot, nil
}

func (r *Runtime) authorizeCursorScope(ctx context.Context, snapshot *structuredOutputSnapshot, binding activity.Binding, permissionRevision uint64) error {
	origin := snapshot.Binding
	if origin.ConversationID != binding.ConversationID || origin.TaskID != binding.TaskID ||
		origin.ThreadID != binding.ThreadID || origin.WorkspaceID != binding.WorkspaceID ||
		origin.SourceOwnerKey != binding.SourceOwnerKey || snapshot.PermissionRevision != permissionRevision {
		return toolError("CURSOR_SCOPE_CHANGED", "The current scope no longer covers the retained result.", "permission")
	}
	return r.authorizeStructuredSnapshot(ctx, origin, binding)
}
