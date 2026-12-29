package desktopruntime

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"
)

func runFRPTunnel(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var cfg TunnelProviderConfig
	flags := flag.NewFlagSet("actovo tunnel frp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	frpc := flags.String("frpc", "frpc", "frpc 可执行文件")
	flags.StringVar(&cfg.ServerAddr, "frps-host", "", "frps 服务器地址")
	flags.IntVar(&cfg.ServerPort, "frps-port", 7000, "frps 控制端口")
	flags.IntVar(&cfg.LocalPort, "core-port", 8765, "本机 Core 公网接口端口")
	flags.StringVar(&cfg.PublicBaseURL, "public-url", "", "Core 配置的公网 HTTPS 地址，包含单段路径前缀")
	tokenFile := flags.String("token-file", "", "FRP 认证令牌文件")
	stopOnStdinClose := flags.Bool("stop-on-stdin-close", false, "父进程关闭标准输入时结束隧道")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("FRP 命令只接受选项参数")
	}
	runCtx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if *stopOnStdinClose {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			cancel()
		}()
	}
	if err := validateForwardedOAuthURL(&cfg); err != nil {
		return err
	}
	if *tokenFile != "" {
		info, err := os.Stat(*tokenFile)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
			return errors.New("FRP 认证令牌文件必须是小于 4 KiB 的普通文件")
		}
		raw, err := os.ReadFile(*tokenFile)
		if err != nil {
			return err
		}
		cfg.AuthToken = strings.TrimSpace(string(raw))
	}
	rendered, err := RenderFRPCConfig(cfg, "actovo-"+strings.TrimPrefix(cfg.PathPrefix, "/"))
	if err != nil {
		return err
	}
	if err := verifyForwardedOAuthIssuer(runCtx, cfg); err != nil {
		return err
	}
	configFile, err := os.CreateTemp("", "actovo-frpc-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(configFile.Name())
	_, err = configFile.WriteString(rendered)
	if err = errors.Join(err, configFile.Close()); err != nil {
		return err
	}
	cmd := exec.CommandContext(runCtx, *frpc, "-c", configFile.Name())
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err = cmd.Run()
	if runCtx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func validateForwardedOAuthURL(cfg *TunnelProviderConfig) error {
	publicURL, err := url.Parse(strings.TrimSpace(cfg.PublicBaseURL))
	if err != nil || publicURL.Scheme != "https" || publicURL.Hostname() == "" ||
		publicURL.User != nil || publicURL.ForceQuery || publicURL.RawQuery != "" || publicURL.Fragment != "" {
		return errors.New("反向隧道需要有效的公网 HTTPS 地址")
	}
	prefix := strings.TrimSuffix(publicURL.Path, "/")
	if len(prefix) < 2 || prefix == "/." || prefix == "/.." || prefix != "/"+path.Base(prefix) ||
		publicURL.RawPath != "" {
		return errors.New("反向隧道公网地址必须配置单段路径前缀")
	}
	cfg.PublicBaseURL = strings.TrimSuffix(publicURL.String(), "/")
	cfg.PathPrefix = prefix
	return nil
}

func verifyForwardedOAuthIssuer(ctx context.Context, cfg TunnelProviderConfig) error {
	if cfg.LocalPort < 1 || cfg.LocalPort > 65535 {
		return errors.New("本机 Core 公网接口端口无效")
	}
	metadataURL := fmt.Sprintf("http://127.0.0.1:%d/.well-known/oauth-authorization-server%s", cfg.LocalPort, cfg.PathPrefix)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metadataURL, nil)
	if err != nil {
		return err
	}
	client := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true},
		Timeout:   4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("读取本机 Core OAuth 元数据: %w", err)
	}
	defer res.Body.Close()
	var metadata struct {
		Issuer string `json:"issuer"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&metadata) != nil ||
		metadata.Issuer != cfg.PublicBaseURL {
		return errors.New("本机 Core 的 OAuth issuer 与隧道公网地址不一致")
	}
	return nil
}
