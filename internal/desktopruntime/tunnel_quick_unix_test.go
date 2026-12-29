//go:build darwin || linux

package desktopruntime

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
)

// runQuickTunnel 是 Quick Tunnel 公网地址回写的唯一权威（平台脚本的 legacy
// 刷新逻辑已删除）。回写必须：把新地址写进 ACTOVO_SERVER_URL、开启 OAuth、
// 重启 Core 并落 quick-tunnel-url.txt，同时不能轮换已有的稳定凭据。
func TestRunQuickTunnelWritesBackPublicURLAndRestartsCore(t *testing.T) {
	healthServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, `{"ok":true,"version":%q}`, buildinfo.Version)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer healthServer.Close()
	healthPort := healthServer.URL[strings.LastIndex(healthServer.URL, ":")+1:]

	root := t.TempDir()
	runtimeRoot := filepath.Join(root, "runtime")
	envFile := filepath.Join(runtimeRoot, "actovo.env")
	cloudflared := filepath.Join(root, "fake-cloudflared")
	serviceActionLog := filepath.Join(root, "service-actions.log")

	// 首次只分配地址，随后模拟同一启动过程中成功注册 Cloudflare 边缘连接。
	fakeCloudflared := "#!/bin/sh\n" +
		`echo "2026-09-13T00:00:00Z INF +--------------------------------------------------------------------------------------------+"` + "\n" +
		`echo "2026-09-13T00:00:00Z INF |  Your quick Tunnel has been created! Visit it at https://fresh.trycloudflare.com  |"` + "\n"
	if err := os.WriteFile(cloudflared, []byte(fakeCloudflared), 0o755); err != nil {
		t.Fatal(err)
	}
	serviceManager := "launchd"
	if runtime.GOOS == "darwin" {
		// 假 launchctl：print 视为已加载，kickstart 计数并成功，模拟 Core 重启。
		launchctl := filepath.Join(root, "fake-launchctl")
		fakeLaunchctl := "#!/bin/sh\n" +
			`case "$1" in` + "\n" +
			`  print) exit 0 ;;` + "\n" +
			`  kickstart) echo restart >> "$SERVICE_ACTION_LOG"; exit 0 ;;` + "\n" +
			`esac` + "\n" +
			"exit 1\n"
		if err := os.WriteFile(launchctl, []byte(fakeLaunchctl), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("ACTOVO_LAUNCHCTL_BIN", launchctl)
	} else {
		// Linux CI 不一定运行 systemd/OpenRC。manifest 明确声明 systemd，PATH 中
		// 放一个只记录 restart 的假 systemctl，测试真实的平台分发而不依赖宿主 init。
		serviceManager = "systemd"
		systemctl := filepath.Join(root, "systemctl")
		fakeSystemctl := "#!/bin/sh\n" +
			`echo restart >> "$SERVICE_ACTION_LOG"` + "\n"
		if err := os.WriteFile(systemctl, []byte(fakeSystemctl), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	t.Setenv("SERVICE_ACTION_LOG", serviceActionLog)

	env := "ACTOVO_HOST=127.0.0.1\n" +
		"ACTOVO_PORT=" + healthPort + "\n" +
		"ACTOVO_AUTH_TOKEN=stable-bearer-token\n" +
		"ACTOVO_OAUTH_ENABLED=true\n" +
		"ACTOVO_OAUTH_PASSWORD=stable-oauth-password\n" +
		"ACTOVO_OAUTH_TOKEN_SECRET=stable-oauth-secret\n"
	if err := os.MkdirAll(runtimeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envFile, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := unixRuntimeManifest{
		SchemaVersion:     1,
		ServiceManager:    serviceManager,
		ServiceName:       "io.github.amorfati.actovo",
		TunnelServiceName: "io.github.amorfati.actovo.cloudflared",
		AgentDockBinary:   filepath.Join(root, "agentdock"),
		CloudflaredBinary: cloudflared,
		EnvironmentFile:   envFile,
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "desktop-runtime.json"), manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	target := "http://127.0.0.1:18766"
	if err := runQuickTunnel(t.Context(), manifest, root, runtimeRoot, target, io.Discard); err == nil {
		t.Fatal("cloudflared exited without registering, want failure")
	}
	for _, path := range []string{filepath.Join(root, "quick-tunnel-url.txt"), serviceActionLog} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("address assignment alone wrote %s: %v", path, err)
		}
	}
	fakeCloudflared += `echo "2026-09-13T00:00:01Z INF Registered tunnel connection"` + "\n"
	if err := os.WriteFile(cloudflared, []byte(fakeCloudflared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runQuickTunnel(t.Context(), manifest, root, runtimeRoot, target, io.Discard); err != nil {
		t.Fatalf("runQuickTunnel: %v", err)
	}

	updated, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(updated)
	for _, want := range []string{
		"ACTOVO_SERVER_URL='https://fresh.trycloudflare.com'",
		"ACTOVO_OAUTH_ENABLED='true'",
		"ACTOVO_AUTH_TOKEN='stable-bearer-token'",
		"ACTOVO_OAUTH_PASSWORD='stable-oauth-password'",
		"ACTOVO_OAUTH_TOKEN_SECRET='stable-oauth-secret'",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("quick tunnel write-back missing %q in env:\n%s", want, text)
		}
	}
	urlBytes, err := os.ReadFile(filepath.Join(root, "quick-tunnel-url.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(urlBytes)) != "https://fresh.trycloudflare.com" {
		t.Fatalf("quick-tunnel-url.txt=%q", string(urlBytes))
	}
	serviceActions, err := os.ReadFile(serviceActionLog)
	if err != nil {
		t.Fatal(err)
	}
	if restarts := strings.Count(string(serviceActions), "restart"); restarts != 1 {
		t.Fatalf("core restart actions=%d, want 1", restarts)
	}
}
