package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/androidbridge"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func TestAndroidToolsEnterAndLeaveLiveMCPDirectoryWithBackend(t *testing.T) {
	root := t.TempDir()
	h := newMCPAppTestHarnessWithApps(t, config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
	}, false)
	const host = "android-backend"
	assertVisible := func(visible bool) {
		t.Helper()
		tools := listToolsForHost(t, h, host)
		for _, name := range []string{"android_device_read", "android_device_act"} {
			if got := tools[name] != nil; got != visible {
				t.Fatalf("tool %s visibility=%t, want %t", name, got, visible)
			}
		}
	}
	assertVisible(false)

	uid := 2000
	caps := map[string]androidbridge.Capability{"android_shizuku": {Ready: true, State: "verified", UID: &uid}}
	registration, err := h.runtime.AndroidExecutor().Register(androidbridge.RegisterRequest{
		Protocol: 1, WorkerID: strings.Repeat("d", 32), Backends: caps,
	})
	if err != nil {
		t.Fatal(err)
	}
	assertVisible(false)
	if result := callToolForHost(t, h, host, "load_tool_bundle", map[string]any{"bundle": "android-device"}); result.IsError {
		t.Fatalf("load Android tools after backend registration: %#v", result)
	}
	assertVisible(true)

	if err := h.runtime.AndroidExecutor().Disconnect(registration.LeaseToken); err != nil {
		t.Fatal(err)
	}
	assertVisible(false)
}
