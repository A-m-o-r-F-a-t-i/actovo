package acp

import (
	"errors"
	"testing"

	acpruntime "github.com/A-m-o-r-F-a-t-i/actovo/internal/acp"
	toolcore "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/core"
)

func TestACPToolErrorClassifiesPromptSizeAsValidation(t *testing.T) {
	err := acpToolError(&acpruntime.Error{Code: "ACP_PROMPT_TOO_LARGE", Message: "prompt too large"})
	var toolErr *toolcore.ToolError
	if !errors.As(err, &toolErr) {
		t.Fatalf("tool error type = %T", err)
	}
	if toolErr.Category != "validation" {
		t.Fatalf("tool error category = %q", toolErr.Category)
	}
}

func TestACPToolErrorClassifiesCursorAheadAsValidation(t *testing.T) {
	err := acpToolError(&acpruntime.Error{Code: "ACP_CURSOR_AHEAD", Message: "cursor ahead"})
	var toolErr *toolcore.ToolError
	if !errors.As(err, &toolErr) {
		t.Fatalf("tool error type = %T", err)
	}
	if toolErr.Category != "validation" {
		t.Fatalf("tool error category = %q", toolErr.Category)
	}
}
