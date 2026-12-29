package app

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	acpruntime "github.com/A-m-o-r-F-a-t-i/actovo/internal/acp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

func assertToolResultMatchestestOutputSchema(t *testing.T, name string, result Result) map[string]any {
	t.Helper()

	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal %s result: %v", name, err)
	}
	var normalized map[string]any
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		t.Fatalf("unmarshal %s result: %v", name, err)
	}

	schemaJSON, err := json.Marshal(testOutputSchema(name))
	if err != nil {
		t.Fatalf("marshal %s output schema: %v", name, err)
	}
	var schema any
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		t.Fatalf("unmarshal %s output schema: %v", name, err)
	}

	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	resource := "urn:agentdock:test:output:" + name
	if err := compiler.AddResource(resource, schema); err != nil {
		t.Fatalf("load %s output schema: %v", name, err)
	}
	compiled, err := compiler.Compile(resource)
	if err != nil {
		t.Fatalf("compile %s output schema: %v", name, err)
	}
	if err := compiled.Validate(normalized); err != nil {
		t.Fatalf("%s result violates output schema: %v\nresult: %s", name, err, encoded)
	}
	return normalized
}

func TestRuntimeOutputContractDefaultToolSuccessPaths(t *testing.T) {
	runtime := newRuntimeValidationTestRuntime(t)
	root := runtime.Config().AgentDockDefaultDir
	if err := os.WriteFile(filepath.Join(root, "contract.txt"), []byte("contract-marker\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	calls := []struct {
		name string
		args map[string]any
	}{
		{name: "agentdock_context", args: map[string]any{}},
		{name: "capability_load", args: map[string]any{"action": "list"}},
		{name: "workspace_context"},
		{name: "load_tool_bundle", args: map[string]any{"bundle": "workspace-management"}},
		{name: "read_file", args: map[string]any{"path": "contract.txt"}},
		{name: "list_dir", args: map[string]any{"path": "."}},
		{name: "search_text", args: map[string]any{"path": ".", "query": "contract-marker"}},
		{name: "apply_patch", args: map[string]any{"patch": "*** Begin Patch\n*** Update File: contract.txt\n@@\n-contract-marker\n+updated-marker\n*** End Patch\n"}},
		{name: "exec_command", args: map[string]any{"cmd": "echo contract-marker", "execution_mode": "sync"}},
		{name: "list_sessions"},
		{name: "session_observe", args: map[string]any{"action": "list"}},
		{name: "session_act", args: map[string]any{"action": "kill_all"}},
		{name: "task_manage", args: map[string]any{"action": "list"}},
		{name: "mcp_manage", args: map[string]any{"action": "list"}},
		{name: "mcp_tool_search", args: map[string]any{"query": "*"}},
		{name: "file_publish", args: map[string]any{"path": "contract.txt", "retention_seconds": 60}},
	}
	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			result, err := runtime.Call(context.Background(), call.name, call.args)
			if err != nil {
				t.Fatal(err)
			}
			assertToolResultMatchestestOutputSchema(t, call.name, result)
		})
	}
}

func TestRuntimeOutputContractRecallReadMaintain(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
		Recall: config.RecallSettings{
			Mode: "host", TaskDirectory: config.RecallTaskDirectorySettings{Enabled: true},
		},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	runtime, err := newUnrestrictedTestRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	const path = "devices/test.md"
	const content = "# Contract fixture"
	from := time.Now().UTC()
	result, err := runtime.Call(t.Context(), "recall_write", map[string]any{
		"path": path, "action": "create", "content": content, "scope": "project", "kind": "fact",
		"metadata": map[string]any{
			"summary": "Calibration findings", "tags": []string{" Lab ", "Calibration"},
			"workspace": "bench", "project": "meter", "task": "calibrate", "agent": "reviewer",
			"facts":         map[string]string{"gain": "1"},
			"superseded_by": "devices/replacement.md", "confidence": 0.75,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	created := assertToolResultMatchestestOutputSchema(t, "recall_write", result)
	createdRevision := modelObject(created["write"])["store_revision"]
	entryID := stringArg(modelObject(modelObject(created["write"])["entry"]), "id")
	taskID := activityTask(t, runtime)
	defaultSearch, err := runtime.Call(t.Context(), "recall_search", map[string]any{"query": "Contract"})
	if err != nil {
		t.Fatal(err)
	}
	if entries, _ := assertToolResultMatchestestOutputSchema(t, "recall_search", defaultSearch)["entries"].([]any); len(entries) != 0 {
		t.Fatalf("default search returned a superseded entry: %#v", entries)
	}
	calls := []struct {
		name string
		args map[string]any
	}{
		{name: "recall_read", args: map[string]any{"path": path}},
		{name: "recall_maintain", args: map[string]any{"action": "status"}},
		{name: "recall_maintain", args: map[string]any{"action": "versions", "path": path}},
		{name: "recall_search", args: map[string]any{
			"query": "Contract", "include_snippet": true, "include_superseded": true, "scope": "project", "kind": "fact",
			"tags": []string{"lab", "CALIBRATION"}, "workspace": "bench", "project": "meter",
			"task": "calibrate", "agent": "reviewer", "updated_from": from.Format(time.RFC3339Nano),
		}},
		{name: recallQueryTasksTool, args: map[string]any{"query": "Activity integration"}},
	}
	for _, call := range calls {
		t.Run(call.name, func(t *testing.T) {
			result, err := runtime.Call(t.Context(), call.name, call.args)
			if err != nil {
				t.Fatal(err)
			}
			normalized := assertToolResultMatchestestOutputSchema(t, call.name, result)
			switch call.name {
			case recallQueryTasksTool:
				tasks, _ := normalized["tasks"].([]any)
				if len(tasks) != 1 || stringArg(modelObject(tasks[0]), "task_id") != taskID {
					t.Fatalf("Recall did not return the matching local task: %#v", normalized)
				}
			case "recall_read":
				entry := modelObject(normalized["entry"])
				if entry["path"] != path || entry["content"] != content || stringArg(entry, "citation") == "" {
					t.Fatalf("read returned an incomplete entry: %#v", entry)
				}
				if entry["superseded_by"] != "devices/replacement.md" || entry["confidence"] != 0.75 {
					t.Fatalf("read lost supersession metadata: %#v", entry)
				}
			case "recall_search":
				entries, _ := normalized["entries"].([]any)
				if len(entries) != 1 || modelObject(entries[0])["path"] != path || stringArg(modelObject(entries[0]), "citation") == "" {
					t.Fatalf("search returned incomplete entries: %#v", entries)
				}
				entry := modelObject(entries[0])
				if entry["kind"] != "fact" || entry["summary"] != "Calibration findings" || entry["snippet"] == nil || entry["facts"] != nil || entry["content"] != nil {
					t.Fatalf("unexpected search projection: %#v", entry)
				}
			case "recall_maintain":
				if normalized["connection"] != "host" || (call.args["action"] == "versions" && len(normalized["versions"].([]any)) != 1) {
					t.Fatalf("Recall authority did not return status or revisions: %#v", normalized)
				}
			}
		})
	}

	excluded, err := runtime.Call(t.Context(), "recall_search", map[string]any{"query": "Contract", "updated_to": from.Add(-time.Second).Format(time.RFC3339Nano)})
	if err != nil || excluded["entries"] != nil {
		t.Fatalf("entry matched an earlier time range: %#v, %v", excluded, err)
	}

	factArgs := map[string]any{"path": path, "action": "update_fact", "fact_key": "gain", "fact_value": "2", "expected_revision": createdRevision}
	updated, err := runtime.Call(t.Context(), "recall_write", factArgs)
	if err != nil {
		t.Fatal(err)
	}
	updatedResult := modelObject(assertToolResultMatchestestOutputSchema(t, "recall_write", updated)["write"])
	if modelObject(modelObject(updatedResult["entry"])["facts"])["gain"] != "2" {
		t.Fatalf("fact update did not return the new value: %#v", updatedResult)
	}
	historical, err := runtime.Call(t.Context(), "recall_read", map[string]any{"entry_id": entryID, "revision": createdRevision})
	if err != nil {
		t.Fatal(err)
	}
	historicalEntry := modelObject(assertToolResultMatchestestOutputSchema(t, "recall_read", historical)["entry"])
	if historicalEntry["id"] != entryID || historicalEntry["content"] != content || modelObject(historicalEntry["facts"])["gain"] != "1" {
		t.Fatalf("citation did not resolve to the original version: %#v", historicalEntry)
	}
	restored, err := runtime.Call(t.Context(), "recall_maintain", map[string]any{
		"action": "restore", "path": path, "revision": createdRevision, "expected_revision": updatedResult["store_revision"],
	})
	if err != nil {
		t.Fatal(err)
	}
	restoredEntry := modelObject(modelObject(restored["write"])["entry"])
	if modelObject(restoredEntry["facts"])["gain"] != "1" || restoredEntry["summary"] != "Calibration findings" {
		t.Fatalf("restore did not recover the old metadata: %#v", restoredEntry)
	}
	if _, err := runtime.Call(t.Context(), "recall_write", map[string]any{
		"path": path, "action": "delete", "expected_revision": restoredEntry["revision"],
	}); err != nil {
		t.Fatal(err)
	}
	recovered, err := runtime.Call(t.Context(), "recall_maintain", map[string]any{
		"action": "restore", "path": path, "revision": createdRevision, "expected_revision": 0,
	})
	if err != nil || modelObject(modelObject(recovered["write"])["entry"])["id"] != entryID {
		t.Fatalf("restoring a deleted record changed its identity: %#v, %v", recovered, err)
	}
}

func TestRuntimeOutputContractACPInfoNormalizesOmittedInitializeFields(t *testing.T) {
	const helperEnv = "GO_WANT_OUTPUT_CONTRACT_ACP_HELPER"
	const omitCapabilitiesEnv = "GO_OUTPUT_CONTRACT_ACP_OMIT_CAPABILITIES"
	t.Setenv(helperEnv, "1")
	t.Setenv(omitCapabilitiesEnv, "1")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := config.Config{
		AgentDockHome:       filepath.Join(root, ".actovo"),
		AgentDockDefaultDir: root,
		ACPEnabled:          true,
		ACPProfiles: []config.ACPProfile{{
			ID: "output-contract-helper", Kind: "custom", Command: executable,
			Args:       []string{"-test.run=^TestOutputContractACPHelper$"},
			EnvFromEnv: map[string]string{helperEnv: helperEnv, omitCapabilitiesEnv: omitCapabilitiesEnv}, Enabled: true,
		}},
		ACPDefaultProfile: "output-contract-helper",
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	runtime, err := newUnrestrictedTestRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close() }()

	info, err := runtime.Call(context.Background(), "acp_session", map[string]any{"action": "info"})
	if err != nil {
		t.Fatal(err)
	}
	normalized := assertToolResultMatchestestOutputSchema(t, "acp_session", info)
	capabilities, ok := normalized["capabilities"].(map[string]any)
	if !ok || len(capabilities) != 0 {
		t.Fatalf("omitted ACP capabilities = %#v, want {}", normalized["capabilities"])
	}
	authMethods, ok := normalized["auth_methods"].([]any)
	if !ok || len(authMethods) != 0 {
		t.Fatalf("omitted ACP auth_methods = %#v, want []", normalized["auth_methods"])
	}
}

func TestRuntimeOutputContractACPOptionalFields(t *testing.T) {
	const helperEnv = "GO_WANT_OUTPUT_CONTRACT_ACP_HELPER"
	t.Setenv(helperEnv, "1")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := config.Config{
		AgentDockHome:       filepath.Join(root, ".actovo"),
		AgentDockDefaultDir: root,
		ACPEnabled:          true,
		ACPProfiles: []config.ACPProfile{{
			ID: "output-contract-helper", Kind: "custom", Command: executable,
			Args:       []string{"-test.run=^TestOutputContractACPHelper$"},
			EnvFromEnv: map[string]string{helperEnv: helperEnv}, Enabled: true,
		}},
		ACPDefaultProfile: "output-contract-helper",
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	runtime, err := newUnrestrictedTestRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = runtime.Close() }()

	info, err := runtime.Call(context.Background(), "acp_session", map[string]any{"action": "info"})
	if err != nil {
		t.Fatal(err)
	}
	normalizedInfo := assertToolResultMatchestestOutputSchema(t, "acp_session", info)
	authMethods, ok := normalizedInfo["auth_methods"].([]any)
	if !ok || len(authMethods) != 0 {
		t.Fatalf("auth_methods = %#v, want []", normalizedInfo["auth_methods"])
	}

	listed, err := runtime.Call(context.Background(), "acp_session", map[string]any{"action": "list"})
	if err != nil {
		t.Fatal(err)
	}
	normalizedListed := assertToolResultMatchestestOutputSchema(t, "acp_session", listed)
	sessions, ok := normalizedListed["sessions"].([]any)
	if !ok || len(sessions) != 0 {
		t.Fatalf("empty ACP sessions = %#v, want []", normalizedListed["sessions"])
	}
	if normalizedListed["count"] != float64(0) || normalizedListed["managed_count"] != float64(0) || normalizedListed["remote_count"] != float64(0) {
		t.Fatalf("empty ACP session counts = %#v", normalizedListed)
	}

	interactions, err := runtime.Call(context.Background(), "acp_interaction", map[string]any{"action": "list"})
	if err != nil {
		t.Fatal(err)
	}
	normalizedInteractions := assertToolResultMatchestestOutputSchema(t, "acp_interaction", interactions)
	pending, ok := normalizedInteractions["interactions"].([]any)
	if !ok || len(pending) != 0 {
		t.Fatalf("empty ACP interactions = %#v, want []", normalizedInteractions["interactions"])
	}

	created, err := runtime.Call(context.Background(), "acp_session", map[string]any{"action": "new"})
	if err != nil {
		t.Fatal(err)
	}
	assertACPOptionalSessionFieldsAbsent(t, created)
	session, ok := created["session"].(acpruntime.SessionRecord)
	if !ok || session.ID == "" {
		t.Fatalf("created session = %#v", created["session"])
	}

	opened, err := runtime.Call(context.Background(), "acp_session", map[string]any{"action": "open", "session_id": session.ID})
	if err != nil {
		t.Fatal(err)
	}
	assertACPOptionalSessionFieldsAbsent(t, opened)

	forked, err := runtime.Call(context.Background(), "acp_session", map[string]any{"action": "new", "from_session_id": session.ID})
	if err != nil {
		t.Fatal(err)
	}
	assertACPOptionalSessionFieldsAbsent(t, forked)

	configured, err := runtime.Call(context.Background(), "acp_session", map[string]any{
		"action": "update", "session_id": session.ID, "config_id": "safe", "config_value": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	normalizedConfigured := assertToolResultMatchestestOutputSchema(t, "acp_session", configured)
	configOptions, ok := normalizedConfigured["config_options"].([]any)
	if !ok || len(configOptions) != 0 {
		t.Fatalf("update config_options = %#v, want []", normalizedConfigured["config_options"])
	}

	started, err := runtime.Call(context.Background(), "acp_prompt", map[string]any{
		"action": "start", "session_id": session.ID,
		"prompt": []map[string]any{{"type": "text", "text": "hold"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertToolResultMatchestestOutputSchema(t, "acp_prompt", started)
	runID, _ := started["run_id"].(string)
	if runID == "" {
		t.Fatalf("prompt start = %#v", started)
	}
	events, err := runtime.Call(context.Background(), "acp_prompt", map[string]any{"action": "events", "run_id": runID})
	if err != nil {
		t.Fatal(err)
	}
	normalizedEvents := assertToolResultMatchestestOutputSchema(t, "acp_prompt", events)
	if normalizedEvents["status"] != "running" {
		t.Fatalf("prompt status = %#v, want running", normalizedEvents["status"])
	}
	if _, exists := normalizedEvents["ended_at"]; exists {
		t.Fatalf("running prompt returned ended_at: %#v", normalizedEvents["ended_at"])
	}

	nextSeq, ok := events["next_seq"].(uint64)
	if !ok {
		t.Fatalf("prompt next_seq = %#v", events["next_seq"])
	}
	settled, err := runtime.Call(context.Background(), "acp_prompt", map[string]any{
		"action": "events", "run_id": runID, "after_seq": int(nextSeq), "wait_ms": 3000,
	})
	if err != nil {
		t.Fatal(err)
	}
	normalizedSettled := assertToolResultMatchestestOutputSchema(t, "acp_prompt", settled)
	if normalizedSettled["status"] != "completed" {
		t.Fatalf("settled prompt status = %#v, want completed", normalizedSettled["status"])
	}
	endedAt, ok := normalizedSettled["ended_at"].(string)
	if !ok || endedAt == "" {
		t.Fatalf("settled prompt ended_at = %#v, want RFC3339 string", normalizedSettled["ended_at"])
	}
}

func assertACPOptionalSessionFieldsAbsent(t *testing.T, result Result) {
	t.Helper()
	normalized := assertToolResultMatchestestOutputSchema(t, "acp_session", result)
	for _, field := range []string{"modes", "config_options"} {
		if _, exists := normalized[field]; exists {
			t.Fatalf("optional %s should be omitted: %#v", field, normalized[field])
		}
	}
}

func TestOutputContractACPHelper(t *testing.T) {
	if os.Getenv("GO_WANT_OUTPUT_CONTRACT_ACP_HELPER") != "1" {
		return
	}

	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	remoteSession := 0
	for scanner.Scan() {
		var request struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			os.Exit(2)
		}

		var result any
		switch request.Method {
		case "initialize":
			initialize := map[string]any{
				"protocolVersion": acpruntime.ProtocolVersion,
				"agentInfo":       map[string]any{"name": "output-contract-helper", "version": "1.0.0"},
			}
			if os.Getenv("GO_OUTPUT_CONTRACT_ACP_OMIT_CAPABILITIES") != "1" {
				initialize["agentCapabilities"] = map[string]any{
					"loadSession":        true,
					"promptCapabilities": map[string]any{"image": true, "embeddedContext": true},
					"sessionCapabilities": map[string]any{
						"resume": map[string]any{}, "fork": map[string]any{}, "list": map[string]any{},
					},
				}
			}
			result = initialize
		case "session/new", "session/fork":
			remoteSession++
			result = map[string]any{"sessionId": "remote-" + strconv.Itoa(remoteSession)}
		case "session/list":
			cwd, _ := os.Getwd()
			sessions := make([]map[string]any, 0, remoteSession)
			for index := 1; index <= remoteSession; index++ {
				sessions = append(sessions, map[string]any{"sessionId": "remote-" + strconv.Itoa(index), "cwd": cwd})
			}
			result = map[string]any{"sessions": sessions}
		case "session/load", "session/resume":
			result = map[string]any{}
		case "session/set_config_option":
			result = map[string]any{"configOptions": []any{}}
		case "session/prompt":
			time.Sleep(2 * time.Second)
			result = map[string]any{"stopReason": "end_turn"}
		default:
			if request.ID == nil {
				continue
			}
			_ = encoder.Encode(map[string]any{
				"jsonrpc": "2.0", "id": request.ID,
				"error": map[string]any{"code": -32601, "message": "Method not found"},
			})
			continue
		}
		if request.ID != nil {
			_ = encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		}
	}
	os.Exit(0)
}
