package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

type goalActivity struct {
	task, thread, key string
	busy              bool
}

func (c *CoreClient) goalActivity(ctx context.Context, id string) (goalActivity, error) {
	var result goalActivity
	read := func(path string, value any) error {
		res := c.Request(ctx, http.MethodGet, "/internal/runtime/"+path, "")
		if !res.OK {
			return fmt.Errorf("无法读取目标任务的状态（HTTP %d）", res.Status)
		}
		return json.Unmarshal([]byte(res.Body), value)
	}
	var conversation struct {
		Conversation struct {
			ID         string `json:"conversation_id"`
			Terminated string `json:"terminated_at"`
			Archived   string `json:"archived_at"`
			Trashed    string `json:"trashed_at"`
			Deleted    string `json:"deleted_at"`
			State      struct {
				Task   string `json:"active_task_id"`
				Thread string `json:"active_task_thread_id"`
			}
		}
	}
	if err := read("conversations/"+url.PathEscape(id), &conversation); err != nil {
		return result, err
	}
	conv := conversation.Conversation
	if conv.ID != id || conv.State.Task == "" || conv.Terminated != "" || conv.Archived != "" || conv.Trashed != "" || conv.Deleted != "" {
		return result, fmt.Errorf("对话已停用或没有绑定运行中的任务")
	}
	result.task, result.thread = conv.State.Task, conv.State.Thread
	if result.thread == "" {
		result.thread = "main"
	}
	type row struct {
		ID        string
		Status    string
		Updated   string `json:"updated_at"`
		Archived  string `json:"archived_at"`
		Trashed   string `json:"trashed_at"`
		Cancelled string `json:"cancelled_at"`
	}
	taskPath := "tasks/" + url.PathEscape(result.task)
	var taskResult struct {
		row
		Task *row
	}
	var threadResult struct{ Thread row }
	if err := read(taskPath, &taskResult); err != nil {
		return result, err
	}
	task := taskResult.row
	if taskResult.Task != nil {
		task = *taskResult.Task
	}
	if err := read(taskPath+"/threads/"+url.PathEscape(result.thread), &threadResult); err != nil {
		return result, err
	}
	thread := threadResult.Thread
	if task.ID != result.task || task.Status != "active" || task.Archived != "" || task.Trashed != "" ||
		task.Cancelled != "" || thread.ID != result.thread || thread.Status != "open" {
		return result, fmt.Errorf("目标任务或分支已结束、阻塞或关闭")
	}
	var execution struct {
		Activity map[string]struct {
			Pending     *int
			Running     *int
			LastEvent   string `json:"last_activity_at"`
			LastTool    string `json:"last_tool_call_at"`
			Interaction string `json:"last_interaction_at"`
		} `json:"conversation_activity"`
		InFlight map[string]bool `json:"in_flight"`
	}
	if err := read("execution", &execution); err != nil {
		return result, err
	}
	facts, found := execution.Activity[id]
	if !found || facts.Pending == nil || facts.Running == nil || execution.InFlight == nil {
		return result, fmt.Errorf("目标对话缺少可验证的执行状态")
	}
	var live struct{ Sessions []struct{ Status string } }
	query := url.Values{"task_id": {result.task}, "thread_id": {result.thread}}
	if err := read("activity/live?"+query.Encode(), &live); err != nil {
		return result, err
	}
	if live.Sessions == nil {
		return result, fmt.Errorf("无法确认后台命令状态")
	}
	result.key = fmt.Sprintf("%s|%s|%s|%s|%s", facts.LastEvent, facts.LastTool, facts.Interaction, task.Updated, thread.Updated)
	result.busy = *facts.Pending > 0 || *facts.Running > 0 || execution.InFlight[id]
	for _, session := range live.Sessions {
		switch session.Status {
		case "running", "starting", "unknown":
			result.busy = true
		}
	}
	return result, nil
}
