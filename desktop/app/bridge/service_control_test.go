package bridge

import (
	"context"
	"testing"
)

func TestControlServiceRejectsInvalidAction(t *testing.T) {
	err := ControlService(context.Background(), RuntimeState{
		RuntimeRoot: t.TempDir(),
		Platform:    "windows",
	}, "reload")
	if err == nil {
		t.Fatal("预期拒绝非法服务操作")
	}
}

func TestGetServiceStatusUnsupportedWhenMissingCLI(t *testing.T) {
	status := GetServiceStatus(context.Background(), RuntimeState{
		RuntimeRoot: t.TempDir(),
		Platform:    "windows",
	})
	if status.Supported {
		t.Fatal("缺少 runtime.json 或 CLI 时 Supported 应为 false")
	}
	if status.Error == "" {
		t.Fatal("预期返回缺失原因")
	}
}
