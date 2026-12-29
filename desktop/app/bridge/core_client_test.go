package bridge

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
