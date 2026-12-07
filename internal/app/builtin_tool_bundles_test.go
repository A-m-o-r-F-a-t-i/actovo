package app

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	toolcapability "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/capability"
)

func builtinToolTestContext(host string) context.Context {
	return activity.WithSource(context.Background(), activity.Source{
		Principal: "bundle-test-user", Provider: "openai", Namespace: "mcp", HostConversationID: host,
	})
}

func builtinToolBundleLoaded(items []capabilityBuiltinToolBundleItem, name string) (bool, bool) {
	for _, item := range items {
		if item.Name == name {
			return item.Loaded, true
		}
	}
	return false, false
}

func TestBuiltinToolBundlesIsolateScopesAndGateRuntimeCalls(t *testing.T) {
	runtime := newRuntimeValidationTestRuntime(t)
	ctxA := builtinToolTestContext("bundle-scope-a")
	ctxB := builtinToolTestContext("bundle-scope-b")

	contextResult, err := runtime.Call(ctxA, "agentdock_context", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var initial capabilityContext
	if err := remarshal(contextResult, &initial); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{toolcapability.BundleSystemManagement, toolcapability.BundleArtifactPublishing} {
		loaded, found := builtinToolBundleLoaded(initial.BuiltinToolBundles, name)
		if !found || loaded {
			t.Fatalf("initial bundle %s = found:%t loaded:%t; items=%#v", name, found, loaded, initial.BuiltinToolBundles)
		}
	}
	if runtime.BuiltinToolVisible(ctxA, "mcp_manage") || !runtime.BuiltinToolVisible(ctxA, "read_file") {
		t.Fatal("trusted scope did not hide only bundled tools")
	}
	if runtime.BuiltinToolVisible(context.Background(), "mcp_manage") || !runtime.BuiltinToolVisible(context.Background(), loadToolBundle) {
		t.Fatal("unscoped directory must retain default tools and hide management bundles")
	}

	if _, err := runtime.Call(ctxA, "mcp_manage", map[string]any{"action": "list"}); err != nil {
		t.Fatalf("canonical device API was gated by model visibility: %v", err)
	}
	_, err = runtime.Call(WithModelProjection(ctxA), "mcp_manage", map[string]any{"action": "list"})
	var toolErr *ToolError
	if !errors.As(err, &toolErr) || toolErr.Code != "TOOL_BUNDLE_REQUIRED" || toolErr.Details["executed"] != false {
		t.Fatalf("hidden direct call error = %T %#v", err, err)
	}
	if toolErr.Details["bundle"] != toolcapability.BundleSystemManagement || toolErr.Details["loader"] != loadToolBundle {
		t.Fatalf("hidden direct call details = %#v", toolErr.Details)
	}
	action := modelObject(toolErr.Details["required_action"])
	arguments := modelObject(action["arguments"])
	if action == nil || action["tool"] != loadToolBundle || action["category"] != "protocol" ||
		len(arguments) != 1 || arguments["bundle"] != toolcapability.BundleSystemManagement {
		t.Fatalf("hidden direct call has no exact load action: %#v", toolErr.Details)
	}

	var directoryChanges atomic.Int32
	runtime.OnBuiltinToolDirectoryChanged(func() { directoryChanges.Add(1) })
	loaded, err := runtime.Call(WithModelProjection(ctxA), loadToolBundle, map[string]any{
		"bundle": toolcapability.BundleSystemManagement,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertToolResultMatchestestOutputSchema(t, loadToolBundle, loaded)
	if loaded["changed"] != true || loaded["directory_changed"] != true || loaded["host_refresh_required"] != true || loaded["required_action"] == nil || loaded["scoped"] != true || directoryChanges.Load() != 1 {
		t.Fatalf("first load result=%#v notifications=%d", loaded, directoryChanges.Load())
	}
	for _, name := range []string{"mcp_manage", "plugin_manage", "skill_package"} {
		if !runtime.BuiltinToolVisible(ctxA, name) {
			t.Fatalf("loaded scope did not reveal %s", name)
		}
		if runtime.BuiltinToolVisible(ctxB, name) {
			t.Fatalf("bundle visibility leaked to second scope for %s", name)
		}
	}
	if runtime.BuiltinToolVisible(ctxA, "file_publish") {
		t.Fatal("loading system-management revealed artifact publishing")
	}

	repeated, err := runtime.Call(WithModelProjection(ctxA), loadToolBundle, map[string]any{
		"bundle": toolcapability.BundleSystemManagement,
	})
	if err != nil {
		t.Fatal(err)
	}
	if repeated["changed"] != false || repeated["directory_changed"] != false || repeated["host_refresh_required"] != false || repeated["required_action"] != nil || directoryChanges.Load() != 1 {
		t.Fatalf("idempotent load result=%#v notifications=%d", repeated, directoryChanges.Load())
	}
	if _, err := runtime.Call(ctxA, "mcp_manage", map[string]any{"action": "list"}); err != nil {
		t.Fatalf("revealed mcp_manage call failed: %v", err)
	}

	afterResult, err := runtime.Call(ctxA, "agentdock_context", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var after capabilityContext
	if err := remarshal(afterResult, &after); err != nil {
		t.Fatal(err)
	}
	if loaded, found := builtinToolBundleLoaded(after.BuiltinToolBundles, toolcapability.BundleSystemManagement); !found || !loaded {
		t.Fatalf("context did not report loaded bundle: %#v", after.BuiltinToolBundles)
	}
	if loaded, found := builtinToolBundleLoaded(after.BuiltinToolBundles, toolcapability.BundleArtifactPublishing); !found || loaded {
		t.Fatalf("context reported unrelated bundle loaded: %#v", after.BuiltinToolBundles)
	}

	conversationID := stringArg(afterResult, "conversation_id")
	if conversationID == "" {
		t.Fatalf("agentdock_context returned no conversation id: %#v", afterResult)
	}
	if _, err := runtime.RuntimeConversationLifecycle(activity.WithLocalManagement(ctxA), conversationID, "terminate", ConversationLifecycleRequest{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if runtime.BuiltinToolVisible(ctxA, "mcp_manage") || directoryChanges.Load() != 2 {
		t.Fatalf("termination did not clear bundle state; notifications=%d", directoryChanges.Load())
	}
}

func TestBuiltinToolBundleStateIsBoundedAndExpires(t *testing.T) {
	bundle, _ := toolcapability.ByName(toolcapability.BundleSystemManagement)
	now := time.Unix(1_700_000_000, 0)
	state := builtinToolBundleSessions{now: func() time.Time { return now }}
	for index := 0; index <= builtinToolBundleSessionCapacity; index++ {
		ctx := builtinToolTestContext(fmt.Sprintf("capacity-%04d", index))
		changed, scoped := state.load(ctx, bundle)
		if !changed || !scoped {
			t.Fatalf("load %d = changed:%t scoped:%t", index, changed, scoped)
		}
		now = now.Add(time.Millisecond)
	}
	state.mu.Lock()
	count := len(state.entries)
	state.mu.Unlock()
	if count != builtinToolBundleSessionCapacity {
		t.Fatalf("bounded bundle sessions=%d want=%d", count, builtinToolBundleSessionCapacity)
	}
	if state.visible(builtinToolTestContext("capacity-0000"), "mcp_manage") {
		t.Fatal("oldest bundle session was not evicted")
	}
	if !state.visible(builtinToolTestContext(fmt.Sprintf("capacity-%04d", builtinToolBundleSessionCapacity)), "mcp_manage") {
		t.Fatal("newest bundle session was evicted")
	}

	expiring := builtinToolBundleSessions{now: func() time.Time { return now }}
	ctx := builtinToolTestContext("expires")
	if changed, scoped := expiring.load(ctx, bundle); !changed || !scoped {
		t.Fatalf("initial expiring load = changed:%t scoped:%t", changed, scoped)
	}
	now = now.Add(builtinToolBundleSessionTTL)
	if expiring.visible(ctx, "mcp_manage") {
		t.Fatal("expired bundle session remained visible")
	}
}

func TestTaskLifecyclePersistsBoundPlan(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := WithModelProjection(builtinToolTestContext("task-lifecycle-plan"))
	if _, err := r.Call(ctx, loadToolBundle, map[string]any{"bundle": "task-lifecycle"}); err != nil {
		t.Fatal(err)
	}
	created, err := r.Call(ctx, "task__create", map[string]any{
		"title": "Verify ACTOVO", "goal": "Verify task recovery",
		"completion_conditions": []string{"Read the saved checkpoint"},
		"steps":                 []map[string]any{{"id": "capture", "title": "Capture progress"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID := stringArg(created, "task_id")
	if taskID == "" || created["binding_updated"] != true {
		t.Fatalf("the lifecycle create did not bind the conversation: %#v", created)
	}
	assertToolResultMatchestestOutputSchema(t, "task__create", created)
	branch, err := r.Call(ctx, "task__thread_create", map[string]any{"task_id": taskID, "title": "Inspect saved thread"})
	if err != nil {
		t.Fatal(err)
	}
	branchResult := assertToolResultMatchestestOutputSchema(t, "task__thread_create", branch)
	branchID := stringArg(modelObject(branchResult["thread"]), "id")
	if branchID == "" || branchID == "main" {
		t.Fatalf("the task did not return a distinct thread: %#v", branch)
	}
	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"task__list", nil},
		{"task__get", map[string]any{"task_id": taskID}},
		{"task__thread_list", map[string]any{"task_id": taskID}},
		{"task__thread_get", map[string]any{"task_id": taskID, "thread_id": branchID}},
		{"task__thread_switch", map[string]any{"task_id": taskID, "thread_id": branchID}},
		{"task__block", map[string]any{"summary": "Waiting for task recovery input"}},
		{"task__resume", map[string]any{"task_id": taskID, "thread_id": branchID, "summary": "Recovery input is available"}},
		{"task__set_current", map[string]any{"task_id": taskID, "thread_id": "main"}},
		{"task__thread_switch", map[string]any{"task_id": taskID, "thread_id": "main"}},
	} {
		result, err := r.Call(ctx, call.name, call.args)
		if err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
		assertToolResultMatchestestOutputSchema(t, call.name, result)
	}
	plan, err := r.Call(ctx, "update_plan", map[string]any{
		"plan": []map[string]any{{"step": "Capture progress", "status": "in_progress"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertToolResultMatchestestOutputSchema(t, "update_plan", plan)
	checkpoint, err := r.Call(ctx, "task__checkpoint", map[string]any{
		"summary": "Verified the task binding", "next_action": "Read persisted plan",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertToolResultMatchestestOutputSchema(t, "task__checkpoint", checkpoint)
	thread, err := r.tasks.GetThread(taskID, "main")
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Plan) != 1 || thread.Plan[0].Status != "in_progress" || thread.NextAction != "Read persisted plan" {
		t.Fatalf("the task plan or checkpoint was not persisted: %#v", thread)
	}
	if _, err = r.Call(ctx, "task__checkpoint", map[string]any{
		"summary": "Read the saved checkpoint", "completed_step_ids": []string{"capture"},
	}); err != nil {
		t.Fatal(err)
	}
	review, err := r.Call(ctx, "task__final_review", map[string]any{
		"status": "pass", "summary": "Verified recovery", "verified": []string{"Read the saved checkpoint"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertToolResultMatchestestOutputSchema(t, "task__final_review", review)
	completed, err := r.Call(ctx, "task__complete", nil)
	if err != nil || completed["task_id"] != taskID {
		t.Fatalf("complete bound task: %#v, %v", completed, err)
	}
	assertToolResultMatchestestOutputSchema(t, "task__complete", completed)
	// Resolve by the trusted host key without executing another tool. A new tool
	// call would clear completed bindings as part of preparing its execution.
	conversation, err := (activity.ConversationResolver{Registry: r.conversations}).Resolve(ctx)
	if err != nil || conversation.ID == "" || conversation.State.ActiveTaskID != "" {
		t.Fatalf("completion left a conversation binding: %#v, %v", conversation, err)
	}
	archived, err := r.Call(ctx, "task__archive", map[string]any{"task_id": taskID})
	if err != nil {
		t.Fatal(err)
	}
	assertToolResultMatchestestOutputSchema(t, "task__archive", archived)
}

func TestACTOVODefaultModelDirectoryContainsNineteenTools(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := builtinToolTestContext("actovo-directory")
	expected := map[string]bool{}
	for _, name := range []string{
		"workspace_context", "exec_command", "write_stdin", "terminate_session", "list_sessions",
		"apply_patch", "read_file", "search_text", "list_dir", "view_image", "update_plan",
		"insertion_ack", "load_tool_bundle", "load_plugin", "device_mcp_list_tools",
		"device_mcp_search_tools", "device_mcp_describe_tools", "device_mcp_call", "continue_tool_result",
	} {
		expected[name] = true
	}
	for _, name := range r.ToolNames() {
		if !r.BuiltinToolVisible(ctx, name) {
			continue
		}
		if !expected[name] {
			t.Fatalf("unexpected default tool %q", name)
		}
		delete(expected, name)
	}
	if len(expected) > 0 {
		t.Fatalf("missing default tools: %v", expected)
	}
}
