package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
)

type BatchRequest struct {
	IDs              []string `json:"ids"`
	Action           string   `json:"action"`
	Title            string   `json:"title,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	RetentionDays    int      `json:"retention_days,omitempty"`
	ConfirmPermanent bool     `json:"confirm_permanent,omitempty"`
}
type BatchItem struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	CallID  string `json:"call_id,omitempty"`
}
type BatchResult struct {
	Items     []BatchItem `json:"items"`
	Succeeded int         `json:"succeeded"`
	Skipped   int         `json:"skipped"`
	Failed    int         `json:"failed"`
	Status    string      `json:"status"`
}

func (r *Runtime) RuntimeManagementBatch(ctx context.Context, kind string, request BatchRequest) (BatchResult, error) {
	result := BatchResult{Items: []BatchItem{}, Status: "succeeded"}
	if kind != "task" && kind != "conversation" {
		return result, errors.New("invalid management object type")
	}
	if len(request.IDs) == 0 || len(request.IDs) > 200 {
		return result, errors.New("a batch requires 1–200 explicit IDs; freeze and chunk larger selections")
	}
	switch request.Action {
	case "rename", "pin", "unpin", "tags", "archive", "unarchive", "trash", "restore", "delete":
	default:
		return result, errors.New("unsupported batch action")
	}
	if request.Action == "rename" && len(request.IDs) != 1 {
		return result, errors.New("rename requires one object")
	}
	if request.Action == "delete" && !request.ConfirmPermanent {
		return result, errors.New("permanent deletion requires explicit confirmation; only management data is removed")
	}
	change := activity.MetadataChange{Action: request.Action, Title: request.Title, Tags: append([]string(nil), request.Tags...), RetentionDays: request.RetentionDays}
	// Validate common inputs before mutating any member of the frozen selection.
	if request.Action != "delete" {
		var metadata activity.Management
		title := "placeholder"
		if err := activity.ApplyManagement(&metadata, &title, change, time.Now().UTC()); err != nil {
			return result, err
		}
	}
	ids := append([]string(nil), request.IDs...)
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return result, errors.New("batch IDs must be unique")
		}
		seen[id] = true
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			result.Items = append(result.Items, BatchItem{ID: id, Status: "skipped", Message: "请求已取消，该对象未处理。"})
			result.Skipped++
			continue
		}
		item := r.manageOne(ctx, kind, id, change)
		result.Items = append(result.Items, item)
		switch item.Status {
		case "succeeded":
			result.Succeeded++
		case "skipped":
			result.Skipped++
		default:
			result.Failed++
		}
	}
	if result.Skipped > 0 || result.Failed > 0 {
		result.Status = "partial"
	}
	return result, nil
}
func (r *Runtime) manageOne(ctx context.Context, kind, id string, change activity.MetadataChange) BatchItem {
	item := BatchItem{ID: id, Status: "failed"}
	r.executionMu.Lock()
	defer r.executionMu.Unlock()
	binding := activity.Binding{}
	if kind == "task" {
		binding.TaskID = id
	} else {
		binding.ConversationID = id
	}
	if err := binding.Validate(); err != nil {
		item.Message = err.Error()
		return item
	}
	binding, err := r.localManagementStart(ctx, kind+"."+change.Action, binding, change.Action+" · "+id)
	if err != nil {
		item.Message = err.Error()
		return item
	}
	item.CallID = binding.CallID
	finish := func(status, message string) BatchItem {
		item.Status, item.Message = status, message
		callStatus := status
		if status == "skipped" {
			callStatus = "cancelled"
		}
		r.localManagementFinish(binding, kind+"."+change.Action, callStatus, message)
		return item
	}
	if change.Action == "trash" || change.Action == "delete" {
		active := false
		if kind == "task" {
			active = r.taskHasActivityLocked(id, binding.CallID)
		} else {
			active = r.conversationHasActivityLocked(ctx, id, binding.CallID)
		}
		if active {
			return finish("skipped", "仍有关联的运行项或待审批请求，请先停止或处理审批。项目文件未改动。")
		}
	}
	if kind == "task" {
		if change.Action == "delete" {
			_, err = r.tasks.Delete(id)
		} else {
			_, err = r.tasks.ManageMetadata(id, change)
		}
	} else {
		_, err = r.conversations.Manage(ctx, id, change)
	}
	if err != nil {
		return finish("failed", r.executionRedactor(nil).Text(err.Error(), 1024))
	}
	if kind == "task" && (change.Action == "trash" || change.Action == "delete") {
		if err = r.conversations.ClearTask(ctx, id); err != nil {
			return finish("failed", err.Error())
		}
	}
	message := "管理数据已更新。"
	if change.Action == "trash" {
		message = "已移入回收站，源码、仓库和工作区未改动。"
	}
	if change.Action == "delete" {
		message = "管理对象已永久删除；项目文件未改动，执行与审批审计按独立保留规则保存。"
	}
	return finish("succeeded", message)
}

func (r *Runtime) localManagementStart(ctx context.Context, tool string, binding activity.Binding, title string) (activity.Binding, error) {
	// A selected management target is not the identity of the UI request. Only
	// an internal child of an existing Call inherits that Call's conversation.
	if binding.ParentCallID == "" {
		target := binding
		origin, err := r.resolveExecutionScope(ctx)
		if err != nil {
			return binding, err
		}
		binding = origin
		if target.TaskID != "" {
			binding.TaskID, binding.ThreadID, binding.StepID = target.TaskID, "", ""
		}
		if target.WorkspaceID != "" {
			binding.WorkspaceID = target.WorkspaceID
		}
	}
	id, err := activity.NewExecutionID("call_")
	if err != nil {
		return binding, err
	}
	binding.CallID = id
	if err = binding.Validate(); err != nil {
		return binding, err
	}
	reservation, err := r.activity.ReserveAppend(ctx, 3)
	if err != nil {
		return binding, err
	}
	retained := false
	defer func() {
		if !retained {
			reservation.Close()
		}
	}()
	err = r.appendReservedExecution(reservation, activity.Event{Binding: binding, Kind: "call.created", ToolName: tool, Title: title, Status: "created"})
	if err != nil {
		return binding, err
	}
	err = r.appendReservedExecution(reservation, activity.Event{Binding: binding, Kind: "call.started", ToolName: tool, Title: title, Status: "running"})
	if err == nil {
		r.localCompletions.Store(binding.CallID, reservation)
		retained = true
	}
	return binding, err
}
func (r *Runtime) localManagementFinish(binding activity.Binding, tool, status, summary string) {
	var reservation *activity.AppendReservation
	if value, found := r.localCompletions.LoadAndDelete(binding.CallID); found {
		reservation = value.(*activity.AppendReservation)
		defer reservation.Close()
	}
	if err := r.appendReservedExecution(reservation, activity.Event{Binding: binding, Kind: "call.completed", ToolName: tool, Status: status, Summary: r.executionRedactor(nil).Text(summary, 4096)}); err != nil {
		slog.Error("local management outcome was not journaled", "call_id", binding.CallID, "tool", tool, "status", status, "error", err)
	}
}
