package desktopruntime

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/publicpreview"
)

func TestFRPPublicRoutesAndCoreIssuer(t *testing.T) {
	const issuer = "https://mcp.example.test/win"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/oauth-authorization-server/win" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"issuer":"` + issuer + `"}`))
	}))
	defer server.Close()
	_, localPort, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(localPort)
	if err != nil {
		t.Fatal(err)
	}
	cfg := TunnelProviderConfig{ServerAddr: "frps.example.test", ServerPort: 7000, PublicBaseURL: issuer, PathPrefix: "/win", LocalPort: port}
	raw, err := RenderFRPCConfig(cfg, "actovo-win")
	if err != nil || !strings.Contains(raw, `customDomains = ["mcp.example.test"]`) ||
		!strings.Contains(raw, `locations = ["/win/", "/.well-known/oauth-authorization-server/win", "/.well-known/oauth-protected-resource/win/"]`) {
		t.Fatalf("FRP 配置缺少 OAuth 发现路由: %v %s", err, raw)
	}
	if err := verifyForwardedOAuthIssuer(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	t.Run("SSH 只转发 Core 公网端口到远端回环", func(t *testing.T) {
		args := []string{"--destination", "deploy@mcp.example.test", "--remote-port", "18765",
			"--core-port", localPort, "--public-url", issuer}
		var options []string
		run := func(sshArgs ...string) error {
			options = sshArgs
			return nil
		}
		err := startSSHTunnel(t.Context(), args, io.Discard, run)
		if err != nil || !slices.Equal(options, []string{"-F", "none", "-N", "-T", "-p", "22",
			"-o", "ExitOnForwardFailure=yes", "-o", "StrictHostKeyChecking=yes",
			"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
			"-R", "127.0.0.1:18765:127.0.0.1:" + localPort, "--", "deploy@mcp.example.test"}) {
			t.Fatalf("SSH 反向转发参数错误: %v %v", err, options)
		}
		options = nil
		args[7] = "https://wrong.example.test/win"
		if err := startSSHTunnel(t.Context(), args, io.Discard, run); err == nil || options != nil {
			t.Fatalf("issuer 不一致时仍尝试启动 SSH: %v %v", err, options)
		}
	})
	cfg.PublicBaseURL = "https://wrong.example.test/win"
	if err := verifyForwardedOAuthIssuer(t.Context(), cfg); err == nil {
		t.Fatal("反向隧道接受了公网 issuer 不匹配的 Core")
	}
}

func TestRenderFRPCConfigAndPortExposureManager(t *testing.T) {
	toml, err := RenderFRPCConfig(TunnelProviderConfig{
		Provider:   "frp",
		ServerAddr: "frp.example.internal",
		ServerPort: 7000,
		LocalPort:  8765,
		PathPrefix: "win",
		AuthToken:  "secret-token",
	}, "actovo-win")
	if err != nil {
		t.Fatalf("RenderFRPCConfig failed: %v", err)
	}
	if !strings.Contains(toml, `locations = ["/win"]`) || !strings.Contains(toml, `localPort = 8765`) {
		t.Fatalf("unexpected frpc config:\n%s", toml)
	}

	mgr := publicpreview.New(8765, 8766)
	defer mgr.Close()
	entry, err := mgr.Expose("owner", 3000, "https://tunnel.example.internal", 10*time.Minute)
	if err != nil || !strings.HasSuffix(entry.PublicURL, "/preview/"+entry.ID+"/") || len(entry.ID) != 48 {
		t.Fatalf("Expose failed: %+v err=%v", entry, err)
	}
	if len(mgr.List("owner")) != 1 || len(mgr.List("another")) != 0 || mgr.Stop("another", entry.ID) {
		t.Fatal("expected 1 active exposed port")
	}
	if !mgr.Stop("owner", entry.ID) || len(mgr.List("owner")) != 0 {
		t.Fatal("Stop did not remove exposed port")
	}
	expiring, err := mgr.Expose("owner", 3000, "https://tunnel.example.internal", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(expiring.ExpiresAt))
	if len(mgr.List("owner")) != 0 {
		t.Fatal("expired preview remained visible")
	}
}
