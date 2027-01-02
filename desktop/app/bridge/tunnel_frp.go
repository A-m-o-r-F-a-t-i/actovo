package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// FRPOptions 指定自建中继、对外 HTTPS 地址和可选的本机凭据文件。
type FRPOptions struct {
	ServerHost string `json:"server_host"`
	ServerPort int    `json:"server_port"`
	PublicURL  string `json:"public_url"`
	TokenFile  string `json:"token_file"`
}

// FRPTunnel 保存 Wails 启动的前台 FRP 会话，关闭输入管道即触发 CLI 清理。
type FRPTunnel struct {
	publicURL  *url.URL
	cmd        *exec.Cmd
	input      io.WriteCloser
	done       chan struct{}
	diagnostic strings.Builder
}

func StartFRPTunnel(state RuntimeState, options FRPOptions) (*FRPTunnel, error) {
	args, publicURL, err := frpCommandArgs(state.ListenPort, options)
	if err != nil {
		return nil, err
	}
	binary, err := runtimeCLI(state)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(binary, args...)
	hideTunnelWindow(cmd)
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	session := &FRPTunnel{publicURL: publicURL, cmd: cmd, input: input, done: make(chan struct{})}
	cmd.Stderr = session
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		return nil, err
	}
	go func() {
		if err := cmd.Wait(); err != nil && session.diagnostic.Len() == 0 {
			session.diagnostic.WriteString(err.Error())
		}
		close(session.done)
	}()
	return session, nil
}

func frpCommandArgs(corePort int, options FRPOptions) ([]string, *url.URL, error) {
	publicURL, err := url.Parse(strings.TrimSpace(options.PublicURL))
	if err != nil || publicURL.Scheme != "https" || publicURL.Hostname() == "" || publicURL.User != nil ||
		publicURL.ForceQuery || publicURL.RawQuery != "" || publicURL.Fragment != "" {
		return nil, nil, fmt.Errorf("请输入有效的 FRP 公网 HTTPS 地址")
	}
	publicURL.Path = strings.TrimSuffix(publicURL.Path, "/")
	if len(publicURL.Path) < 2 || strings.Count(publicURL.Path, "/") != 1 ||
		publicURL.Path == "/." || publicURL.Path == "/.." || publicURL.RawPath != "" {
		return nil, nil, fmt.Errorf("FRP 公网 HTTPS 地址必须包含一段路径前缀")
	}
	host := strings.TrimSpace(options.ServerHost)
	if host == "" || options.ServerPort < 1 || options.ServerPort > 65535 {
		return nil, nil, fmt.Errorf("请输入 FRP 服务器地址和端口")
	}
	return []string{"tunnel", "frp", "--stop-on-stdin-close", "--frps-host", host,
		"--frps-port", strconv.Itoa(options.ServerPort), "--core-port", strconv.Itoa(corePort),
		"--public-url", publicURL.String(), "--token-file", options.TokenFile}, publicURL, nil
}

func (t *FRPTunnel) Write(data []byte) (int, error) {
	if remaining := 4096 - t.diagnostic.Len(); remaining > 0 {
		_, _ = t.diagnostic.Write(data[:min(remaining, len(data))])
	}
	return len(data), nil
}

func (t *FRPTunnel) Status(ctx context.Context) TunnelStatus {
	status := TunnelStatus{Provider: "frp", Mode: "custom", PublicURL: t.publicURL.String()}
	select {
	case <-t.done:
		status.Diagnostic = strings.TrimSpace(t.diagnostic.String())
		return status
	default:
	}
	status.Running = true
	metadataURL := *t.publicURL
	metadataURL.Path = "/.well-known/oauth-authorization-server" + metadataURL.Path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metadataURL.String(), nil)
	if err != nil {
		return status
	}
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := client.Do(req)
	if err != nil {
		return status
	}
	defer res.Body.Close()
	var metadata struct{ Issuer string }
	status.Ready = res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&metadata) == nil &&
		metadata.Issuer == status.PublicURL
	return status
}

func (t *FRPTunnel) Stop() {
	_ = t.input.Close()
	select {
	case <-t.done:
	case <-time.After(8 * time.Second):
		_ = t.cmd.Process.Kill()
		<-t.done
	}
}
