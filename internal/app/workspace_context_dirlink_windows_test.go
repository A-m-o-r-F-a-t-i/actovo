//go:build windows

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
)

func TestReadFileRejectsWindowsWorkspaceAliases(t *testing.T) {
	settings := permission.DefaultSettings()
	settings.Profile = permission.Profile{Filesystem: permission.FileRead, Network: permission.Deny, SandboxBoundary: permission.BoundaryWorkspace}
	r, ctx := profileRuntime(t, settings, permission.Full)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "marker.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	createWorkspaceDirectoryLinkForTest(t, outside, filepath.Join(r.cfg.AgentDockDefaultDir, "outside-alias"))
	for name, path := range map[string]string{
		"ADS": "marker.txt:alternate", "UNC": `\\workspace-denied.invalid\share\marker.txt`,
		"Junction": filepath.Join("outside-alias", "marker.txt"),
	} {
		t.Run(name, func(t *testing.T) {
			result, err := r.Call(ctx, "read_file", map[string]any{"path": path})
			if err == nil && !resultReportsFailure(result) {
				t.Fatal("文件工具接受了工作区外路径")
			}
		})
	}
}

func createWorkspaceDirectoryLinkForTest(t *testing.T, target, link string) {
	t.Helper()
	output, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Fatalf("create directory junction: %v (%s)", err, strings.TrimSpace(string(output)))
	}
}
