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
	"sync/atomic"
	"testing"
	"time"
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

func TestGoalModeWaitsForQuietAndAuthoritativeProgress(t *testing.T) {
	var entry goalSession
	activity := goalActivity{key: "first"}
	page := goalPage{State: "ready", Key: "page"}
	now := time.Now()
	entry.observe(now, activity, page)
	for elapsed := goalPoll; elapsed <= goalIdle; elapsed += goalPoll {
		_, due := entry.observe(now.Add(elapsed), activity, page)
		if due != (elapsed == goalIdle) {
			t.Fatalf("续接触发时刻错误: %v, due=%v", elapsed, due)
		}
	}
	entry.awaiting = true
	if _, due := entry.observe(now.Add(goalIdle+goalPoll), activity, page); due {
		t.Fatal("任务尚无新进展时重复发送了续接")
	}
	activity.key = "next"
	if quiet, due := entry.observe(now.Add(goalIdle+2*goalPoll), activity, page); quiet != 0 || due || entry.awaiting {
		t.Fatal("真实任务进展应重新开始观察")
	}
	if quiet, due := entry.observe(now.Add(goalIdle+2*goalPoll+goalMaxGap+time.Second), activity, page); quiet != 0 || due {
		t.Fatal("观察间隔过长应清除静默时间")
	}
}

func TestGoalModeBindsUniqueLocalChatGPTTab(t *testing.T) {
	const conversation = "https://chatgpt.com/c/fixture"
	var duplicate atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tab := goalTab{ID: "target", Type: "page", URL: conversation, WebSocket: "ws://" + r.Host + "/devtools/page/target"}
		tabs := []goalTab{tab}
		if duplicate.Load() {
			tab.ID = "other"
			tab.WebSocket = "ws://" + r.Host + "/devtools/page/other"
			tabs = append(tabs, tab)
		}
		_ = json.NewEncoder(w).Encode(tabs)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	tab, err := bindGoalTab(t.Context(), port, conversation+"?model=fixture")
	if err != nil || tab.ID != "target" || tab.URL != conversation {
		t.Fatalf("未绑定指定的调试标签页: %+v %v", tab, err)
	}
	duplicate.Store(true)
	if _, err := bindGoalTab(t.Context(), port, conversation); err == nil {
		t.Fatal("多个匹配标签页时应拒绝绑定")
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
	t.Run("regenerate existing cloudflare quick tunnel", func(t *testing.T) {
		var calls []string
		run := func(action string, options ...string) ([]byte, error) {
			calls = append(calls, strings.Join(append([]string{action}, options...), " "))
			switch len(calls) {
			case 1:
				return []byte(`{"provider":"cloudflare","mode":"quick","running":true,"ready":true,"public_url":"https://old.trycloudflare.com"}`), nil
			case 2:
				return nil, nil
			default:
				return []byte(`{"provider":"cloudflare","mode":"quick","running":true,"ready":true,"public_url":"https://new.trycloudflare.com"}`), nil
			}
		}
		status, err := controlTunnel("windows", "regenerate", "cloudflare", run)
		if err != nil || status.PublicURL != "https://new.trycloudflare.com" {
			t.Fatalf("重新生成 CF 临时地址失败: %+v, %v", status, err)
		}
		if got := strings.Join(calls, "; "); got != "status; regenerate; status" {
			t.Fatalf("重新生成命令错误: %s", got)
		}
	})
	t.Run("regenerate configures quick tunnel when inactive", func(t *testing.T) {
		var calls []string
		run := func(action string, options ...string) ([]byte, error) {
			calls = append(calls, strings.Join(append([]string{action}, options...), " "))
			switch len(calls) {
			case 1:
				return []byte(`{"provider":"none","mode":"local"}`), nil
			case 2:
				return nil, nil
			default:
				return []byte(`{"provider":"cloudflare","mode":"quick","running":true,"ready":false}`), nil
			}
		}
		if _, err := controlTunnel("windows", "regenerate", "cloudflare", run); err != nil {
			t.Fatalf("非 quick 模式 regenerate 失败: %v", err)
		}
		if got := strings.Join(calls, "; "); got != "status; configure --provider cloudflare --mode quick; status" {
			t.Fatalf("非 quick 模式 regenerate 命令错误: %s", got)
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
	var confirmed atomic.Bool
	confirmed.Store(true)
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/runtime/read-only" {
			var body struct {
				ReadOnly bool `json:"read_only"`
			}
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer bridge-test-token" ||
				json.NewDecoder(r.Body).Decode(&body) != nil || !body.ReadOnly {
				t.Error("菜单栏急停请求缺少授权或只读参数")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]bool{"read_only": confirmed.Load()})
			return
		}
		if r.URL.Path == "/v1/config" {
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer bridge-test-token" {
				t.Error("/v1/config 未携带授权或方法错误")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"revision":"rev-1","toml":"schema_version = 1\n"}`))
			return
		}
		if r.URL.Path == "/internal/runtime/calls" {
			if r.Method != http.MethodGet || r.URL.Query().Get("status") != "running" ||
				r.URL.Query().Get("limit") != "1" || r.Header.Get("Authorization") != "Bearer bridge-test-token" {
				t.Error("状态窗的运行中工具查询缺少筛选或鉴权")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"calls":[{"tool_name":"workspace_context","started_at":"2026-01-01T00:00:00Z"}]}`))
			return
		}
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
	if response := client.Request(context.Background(), http.MethodGet, "/internal/runtime/calls?status=running&limit=1", ""); !response.OK || !strings.Contains(response.Body, "workspace_context") {
		t.Fatalf("状态窗未从独立管理端口收到运行中工具: %+v", response)
	}
	if response := client.Request(context.Background(), http.MethodGet, "/v1/config", ""); !response.OK || !strings.Contains(response.Body, "rev-1") {
		t.Fatalf("/v1/config 未路由到独立管理端口: %+v", response)
	}
	if err := client.EnableReadOnly(context.Background()); err != nil {
		t.Fatalf("菜单栏急停未通过独立管理端口生效: %v", err)
	}
	confirmed.Store(false)
	if err := client.EnableReadOnly(context.Background()); err == nil {
		t.Fatal("Core 未确认只读状态时急停被标为成功")
	}
}

func TestCoreClientPrefersConfigAuthTokenFileOverRuntimeFallback(t *testing.T) {
	t.Setenv("ACTOVO_AUTH_TOKEN", "")
	coreHome := t.TempDir()
	runtimeRoot := t.TempDir()

	credDir := filepath.Join(coreHome, "credentials")
	if err := os.MkdirAll(credDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credDir, "custom-bearer"), []byte("config-token-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(coreHome, "config.toml")
	if err := os.WriteFile(configPath, []byte("[server]\nauth_token_file = 'credentials\\custom-bearer'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeRoot, "auth-token"), []byte("stale-runtime-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	client := NewCoreClient(RuntimeState{
		CoreHome:    coreHome,
		ConfigPath:  configPath,
		RuntimeRoot: runtimeRoot,
	})
	if got := client.bearerToken(); got != "config-token-value" {
		t.Fatalf("bearerToken() = %q, want %q", got, "config-token-value")
	}
}
