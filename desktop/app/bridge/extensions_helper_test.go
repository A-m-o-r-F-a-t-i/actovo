package bridge

import (
	"context"
	"strings"
	"testing"
)

func TestDetectLocalToolchainsIncludesAllTrackedKeys(t *testing.T) {
	status := DetectLocalToolchains()
	for _, name := range []string{"git", "uvx", "npx", "node", "python", "codex", "claude"} {
		item, ok := status.Items[name]
		if !ok {
			t.Fatalf("missing toolchain entry %q", name)
		}
		if item.Name != name {
			t.Fatalf("toolchain name mismatch: got %q, want %q", item.Name, name)
		}
		if item.Available && item.Path == "" {
			t.Fatalf("available toolchain %q returned empty path", name)
		}
	}
}

func TestInstallLocalToolchainRejectsUnknownTool(t *testing.T) {
	result := InstallLocalToolchain(context.Background(), "nonexistent-tool")
	if result.Installed {
		t.Fatal("unknown tool should not report installed")
	}
	if !strings.Contains(result.Error, "暂不支持自动安装工具") {
		t.Fatalf("unexpected error: %q", result.Error)
	}
	if len(result.Status.Items) == 0 {
		t.Fatal("expected toolchain status snapshot in result")
	}
}
