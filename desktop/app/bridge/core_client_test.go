package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRevealInFileManagerRejectsInvalidTargets(t *testing.T) {
	if err := RevealInFileManager("relative.txt"); err == nil {
		t.Fatal("相对路径不应打开文件管理器")
	}
	err := RevealInFileManager(filepath.Join(t.TempDir(), "missing.txt"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("应返回文件不存在: %v", err)
	}
}

func TestDesktopFRPUsesInstalledCorePortAndParentLifetime(t *testing.T) {
	options := FRPOptions{ServerHost: "frps.example.test", ServerPort: 7000,
		PublicURL: "https://mcp.example.test/win/", TokenFile: "local-token.txt"}
	args, publicURL, err := frpCommandArgs(18765, options)
	if err != nil || publicURL.String() != "https://mcp.example.test/win" || !slices.Equal(args, []string{
		"tunnel", "frp", "--stop-on-stdin-close", "--frps-host", "frps.example.test", "--frps-port", "7000",
		"--core-port", "18765", "--public-url", "https://mcp.example.test/win", "--token-file", "local-token.txt",
	}) {
		t.Fatalf("错误的 FRP 启动参数: %v %v %v", args, publicURL, err)
	}
	for _, invalid := range []string{"http://mcp.example.test/win", "https://mcp.example.test/win/nested"} {
		options.PublicURL = invalid
		if _, _, err := frpCommandArgs(18765, options); err == nil {
			t.Fatalf("接受了无效的 FRP 公网地址 %q", invalid)
		}
	}
}

func TestTunnelControlUsesInstalledRuntimeCommands(t *testing.T) {
	t.Run("configure quick tunnel from local mode", func(t *testing.T) {
		var calls []string
		run := func(action string, options ...string) ([]byte, error) {
			calls = append(calls, strings.Join(append([]string{action}, options...), " "))
			switch len(calls) {
			case 1:
				return []byte(`{"provider":"none","mode":"local"}`), nil
			case 2:
				return nil, nil
			default:
				return []byte(`{"provider":"cloudflare","mode":"quick","running":true,"ready":true,"public_url":"https://test.example"}`), nil
			}
		}
		status, err := controlTunnel("windows", "start", "cloudflare", run)
		if err != nil || !status.Ready || status.PublicURL != "https://test.example" {
			t.Fatalf("公网隧道状态错误: %+v, %v", status, err)
		}
		if got := strings.Join(calls, "; "); got != "status; configure --provider cloudflare --mode quick; status" {
			t.Fatalf("隧道命令错误: %s", got)
		}
	})
	t.Run("protect a different running provider", func(t *testing.T) {
		run := func(action string, _ ...string) ([]byte, error) {
			if action != "status" {
				t.Fatalf("不得替换运行中的公网隧道，收到 %s", action)
			}
			return []byte(`{"provider":"tailscale","mode":"funnel","running":true}`), nil
		}
		if _, err := controlTunnel("windows", "start", "cloudflare", run); err == nil {
			t.Fatal("预期拒绝替换运行中的隧道")
		}
	})
}

func TestCoreClientUsesSeparateAdminListener(t *testing.T) {
	t.Setenv("ACTOVO_AUTH_TOKEN", "bridge-test-token")
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Error("管理请求被发送至公网监听端口")
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(public.Close)
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			GrantID string `json:"grant_id"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/api/oauth/sessions/revoke" ||
			r.Header.Get("Authorization") != "Bearer bridge-test-token" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || body.GrantID != "fixture" {
			t.Error("管理请求方法、鉴权或 JSON 载荷错误")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(admin.Close)

	client := NewCoreClient(RuntimeState{
		LocalOrigin: public.URL,
		ListenPort:  public.Listener.Addr().(*net.TCPAddr).Port,
		AdminPort:   admin.Listener.Addr().(*net.TCPAddr).Port,
	})
	if response := client.Request(context.Background(), http.MethodGet, "/healthz", ""); !response.OK {
		t.Fatalf("公网健康检查失败: %+v", response)
	}
	if response := client.Request(context.Background(), http.MethodPost, "/api/oauth/sessions/revoke", `{"grant_id":"fixture"}`); !response.OK {
		t.Fatalf("回环管理请求失败: %+v", response)
	}
}
