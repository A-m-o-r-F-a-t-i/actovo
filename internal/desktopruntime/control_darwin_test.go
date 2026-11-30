//go:build darwin

package desktopruntime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopcontrol"
)

func TestDispatchControlRequestReportsStoppedCore(t *testing.T) {
	runtimeRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(runtimeRoot, "agentdock.env"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// 使用已停止的服务状态测试桌面控制响应。
	t.Setenv("ACTOVO_LAUNCHCTL_BIN", "/usr/bin/false")
	params, err := json.Marshal(controlActionParams{RuntimeRoot: runtimeRoot})
	if err != nil {
		t.Fatal(err)
	}

	result, err := DispatchControlRequest(
		context.Background(),
		desktopcontrol.Request{ID: "test", Method: "service.status", Params: params},
	)
	if err != nil {
		t.Fatal(err)
	}
	status, ok := result.(ServiceStatus)
	if !ok {
		t.Fatalf("service.status returned %T, want ServiceStatus", result)
	}
	if status.Running || status.Healthy || status.StartupEnabled {
		t.Fatalf("service.status returned non-stopped Core state: %+v", status)
	}
}

func TestLaunchdPIDFromDescription(t *testing.T) {
	description := `gui/501/io.github.amorfati.actovo.core = {
	active count = 1
	pid = 4321
}`
	if pid := launchdPIDFromDescription(description); pid != 4321 {
		t.Fatalf("pid=%d want 4321", pid)
	}
	for _, value := range []string{"state = waiting", "pid = 1", "pid = invalid"} {
		if pid := launchdPIDFromDescription(value); pid != 0 {
			t.Fatalf("description %q produced pid=%d", value, pid)
		}
	}
}
