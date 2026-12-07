package app

import (
	"context"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcommand "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/command"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/command/session"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

const (
	writeStdinTool       = "write_stdin"
	terminateSessionTool = "terminate_session"
	listSessionsTool     = "list_sessions"
)

type writeStdinRequest struct {
	SessionID      string                `json:"session_id"`
	Chars          string                `json:"chars"`
	YieldMS        *int                  `json:"yield_time_ms,omitempty"`
	MaxOutputChars *int                  `json:"max_output_chars,omitempty"`
	Offset         *session.OutputCursor `json:"output_position,omitempty"`
}

func commandSessionToolSpecs() []ToolSpec {
	return []ToolSpec{
		{Name: writeStdinTool, DefaultVisible: true, Title: "Write or observe command session", Description: "Send text to the existing session. An empty chars string only observes or waits for output.", Contract: sessionToolContract, Annotations: mutatingToolAnnotations(false, false), Handler: typedToolHandler(writeStdinTool, writeStdinToolHandler)},
		{Name: terminateSessionTool, DefaultVisible: true, Title: "Terminate command session", Description: "Terminate the process tree of an authorized command session.", Contract: sessionToolContract, Annotations: mutatingToolAnnotations(true, false),
			Handler: func(_ context.Context, r *Runtime, args map[string]any) (Result, error) {
				return r.command.Act(toolcommand.SessionActRequest{Action: "kill", SessionID: stringArg(args, "session_id")})
			}},
		{Name: listSessionsTool, DefaultVisible: true, Title: "List command sessions", Description: "List command sessions in the current authorized conversation or task.", Contract: sessionToolContract, Annotations: readOnlyToolAnnotations(false),
			Handler: func(ctx context.Context, r *Runtime, _ map[string]any) (Result, error) {
				return r.observeCommand(ctx, toolcommand.SessionObserveRequest{Action: "list"})
			}},
	}
}

func sessionToolContract(name string, _ config.Config) (ToolContract, bool) {
	var schema map[string]any
	identifier := map[string]any{"type": "string", "minLength": 1}
	switch name {
	case writeStdinTool:
		schema = toolcontract.InputObject(map[string]any{
			"session_id": identifier, "chars": toolcontract.String("Text to send; empty observes only."),
			"yield_time_ms":    toolcontract.BoundedInteger("How long to wait for output.", 0, 300000),
			"max_output_chars": toolcontract.BoundedInteger("Maximum page characters.", 1, toolcontract.ModelVisibleTotalChars),
			"output_position": toolcontract.InputObject(map[string]any{
				"stdout": map[string]any{"type": "integer", "minimum": 0},
				"stderr": map[string]any{"type": "integer", "minimum": 0},
			}),
		}, "session_id", "chars")
	case terminateSessionTool:
		schema = toolcontract.InputObject(map[string]any{"session_id": identifier}, "session_id")
	case listSessionsTool:
		schema = toolcontract.InputObject(map[string]any{})
	default:
		return ToolContract{}, false
	}
	return newToolContract(name, schema, toolcontract.OpenObject("Command session result.")), true
}

func writeStdinToolHandler(ctx context.Context, r *Runtime, request writeStdinRequest) (Result, error) {
	if request.Chars == "" {
		return r.observeCommand(ctx, toolcommand.SessionObserveRequest{
			Action: "status", SessionID: request.SessionID, WaitMS: request.YieldMS, Offset: request.Offset,
		})
	}
	return r.command.Act(toolcommand.SessionActRequest{
		Action: "write", SessionID: request.SessionID, Chars: request.Chars,
	})
}

func observesCommandSession(name string, args map[string]any) bool {
	return name == "session_observe" || name == writeStdinTool && stringArg(args, "chars") == ""
}

func isSessionTool(name string) bool {
	switch name {
	case "session_observe", "session_act", writeStdinTool, terminateSessionTool, listSessionsTool:
		return true
	}
	return false
}
