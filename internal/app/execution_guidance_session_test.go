package app

import (
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
)

func TestRunningSessionGuidanceUsesBoundedLongPoll(t *testing.T) {
	runtime := &Runtime{}
	result := Result{
		"session_id":       "session-fixture",
		"status":           "running",
		"observe_after_ms": int64(5000),
	}
	guidance := runtime.executionGuidance("write_stdin", nil, executionObservation{
		binding: activity.Binding{WorkspaceID: "wsp-fixture"},
	}, result, false)
	if guidance["next_required"] != nil {
		t.Fatal("running command demanded mandatory polling")
	}
	continuation, ok := guidance["continuation"].(map[string]any)
	if !ok || continuation["recommended_action"] != "continue_independent_work" {
		t.Fatalf("continuation = %#v", guidance["continuation"])
	}
	observe := continuation["observe_when_needed"].(map[string]any)
	arguments, _ := observe["arguments"].(map[string]any)
	if observe["tool"] != "write_stdin" || arguments["chars"] != "" || arguments["session_id"] != "session-fixture" || arguments["yield_time_ms"] != 5000 {
		t.Fatalf("observe arguments = %#v", arguments)
	}
	text, _ := continuation["text"].(string)
	if !strings.Contains(text, "Continue independent work") || !strings.Contains(text, "do not restart") {
		t.Fatalf("observe guidance does not suppress tight polling: %q", text)
	}
}
