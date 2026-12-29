package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

func TestCheckpointReceiptPreservesFullThreadReadback(t *testing.T) {
	r := newRuntimeValidationTestRuntime(t)
	id := activityTask(t, r)
	summary := strings.Repeat("verified checkpoint facts ", 80)
	next := strings.Repeat("continue authorized verification ", 40)
	for _, action := range []string{"thread_checkpoint", "checkpoint"} {
		t.Run(action, func(t *testing.T) {
			result, err := r.Call(context.Background(), "task_manage", map[string]any{
				"action": action, "task_id": id, "thread_id": "main", "summary": summary,
				"next_action": next, "current_step_id": "verify",
			})
			if err != nil {
				t.Fatal(err)
			}
			encoded, _ := json.Marshal(result)
			t.Logf("checkpoint_response_json_bytes=%d", len(encoded))
			if result["thread"] != nil || result["state_dir"] != nil {
				t.Fatal("checkpoint repeats the full persistent thread")
			}
			receipt, ok := result["checkpoint"].(map[string]any)
			if !ok || receipt["saved"] != true || receipt["current_step_id"] != "verify" || receipt["step_count"] != 1 {
				t.Fatalf("invalid checkpoint receipt: %#v", result["checkpoint"])
			}
			if result["task_id"] != id || result["thread_id"] != "main" || result["call_id"] == "" || result["activity_event_id"] == "" {
				t.Fatal("checkpoint lost correlation fields")
			}
			full, err := r.Call(context.Background(), "task_manage", map[string]any{"action": "thread_get", "task_id": id, "thread_id": "main"})
			if err != nil {
				t.Fatal(err)
			}
			thread, ok := full["thread"].(taskstate.TaskThread)
			if !ok || thread.Summary != summary || thread.NextAction != next || thread.CurrentStepID != "verify" || thread.Goal == "" || len(thread.Steps) != 1 {
				t.Fatalf("full state lost after compact response: %#v", full["thread"])
			}
			if receipt["checkpoint_event_id"] != thread.CheckpointEventID || receipt["checkpoint_event_id"] != result["activity_event_id"] || receipt["updated_at"] != thread.UpdatedAt {
				t.Fatal("receipt does not describe persisted checkpoint")
			}
		})
	}
}

func TestSessionCheckpointSurvivesClientHandoffAndHonorsEmergencyReadOnly(t *testing.T) {
	r := executionTestRuntime(t)
	fromClient := func(namespace string) context.Context {
		return activity.WithSource(t.Context(), activity.Source{Principal: "test", Namespace: namespace, HostConversationID: namespace + "-session"})
	}
	const summary = "构建通过，待验证 Markdown 片段 --> 与 OAuth 配对"
	const commandResult = "go test ./internal/httpx → 通过"
	source := fromClient("chatgpt")
	request, err := r.Call(source, saveCheckpointTool, map[string]any{
		"summary": summary, "modified_files": []string{"core.go"}, "pending_tasks": []string{"本机配对"},
		"command_results": []string{commandResult},
	})
	if err != nil || request["status"] != "pending_approval" || request["executed"] != false {
		t.Fatalf("保存会话交接未进入审批: %+v, %v", request, err)
	}
	if _, err := os.Stat(filepath.Join(r.cfg.AgentDockDefaultDir, recall.SessionCheckpointFile)); !os.IsNotExist(err) {
		t.Fatalf("审批前已有检查点: %v", err)
	}
	if _, err := r.RuntimeApprovalDecision(source, stringArg(request, "approval_id"), "approve", false); err != nil {
		t.Fatal(err)
	}
	waitExecutionTerminal(t, r, stringArg(request, "call_id"))
	r.SetEmergencyReadOnly(true)
	if _, err := r.Call(fromClient("claude"), saveCheckpointTool, map[string]any{"summary": "unexpected overwrite"}); err == nil {
		t.Fatal("紧急只读模式允许覆盖检查点")
	}
	loaded, err := r.Call(fromClient("claude"), loadCheckpointTool, nil)
	if err != nil || loaded["summary"] != summary || fmt.Sprint(loaded["pending_tasks"]) != "[本机配对]" ||
		fmt.Sprint(loaded["command_results"]) != "["+commandResult+"]" {
		t.Fatalf("跨客户端读取交接: %+v, %v", loaded, err)
	}
	assertToolResultMatchestestOutputSchema(t, loadCheckpointTool, loaded)
}
