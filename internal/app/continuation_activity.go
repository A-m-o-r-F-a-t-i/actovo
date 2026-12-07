package app

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
)

func continuationPage(snapshot *structuredOutputSnapshot, position structuredOutputCursor) *activity.ContinuationPage {
	if snapshot.ID == "" || snapshot.Binding.CallID == "" {
		return nil
	}
	digest := sha256.Sum256([]byte(snapshot.ID))
	page := &activity.ContinuationPage{
		ChainID: hex.EncodeToString(digest[:16]), OriginCallID: snapshot.Binding.CallID, SourceTool: snapshot.Tool,
	}
	if snapshot.Required {
		page.ItemIndex = position.ItemIndex
	} else {
		page.ItemIndex, page.ByteOffset = position.PathIndex, position.ItemIndex
	}
	return page
}

func (r *Runtime) recordContinuationOrigin(p *preparedExecution, result Result) {
	if p.spec.Name != "read_file" && p.spec.Name != deviceMCPCall && !usesUnifiedRequiredContinuation(p.spec.Name) {
		return
	}
	delivery := modelObject(result["delivery"])
	if p.spec.Name == deviceMCPCall {
		canonical := modelObject(result["canonical_mcp_result"])
		meta := modelObject(canonical["_meta"])
		delivery = modelObject(modelObject(meta["actovo"])["delivery"])
	}
	cursor := stringArg(modelObject(delivery["continuation"]), "cursor")
	if cursor == "" {
		return
	}
	_, snapshot, err := r.retainedCursor(cursor)
	if err != nil || snapshot.Binding.CallID != p.state.binding.CallID {
		return
	}
	page := continuationPage(snapshot, structuredOutputCursor{PathIndex: integerArgument(result["start_line"])})
	if err := r.appendExecution(activity.Event{Binding: p.state.binding, Kind: "call.payload", ToolName: p.spec.Name, Continuation: page}); err != nil {
		result["activity_warning"] = "The continuation was returned but its activity entry could not be linked."
	}
}
