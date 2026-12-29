package desktopruntime

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
)

func runOpenAITunnel(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	runCtx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	err := configureOpenAITunnel(args, stderr, func(client string, arguments ...string) error {
		cmd := exec.CommandContext(runCtx, client, arguments...)
		cmd.Stdout, cmd.Stderr, cmd.Stdin = stdout, stderr, os.Stdin
		return cmd.Run()
	})
	if runCtx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func configureOpenAITunnel(args []string, stderr io.Writer, run func(string, ...string) error) error {
	flags := flag.NewFlagSet("actovo tunnel openai", flag.ContinueOnError)
	flags.SetOutput(stderr)
	client := flags.String("tunnel-client", "tunnel-client", "OpenAI tunnel-client 可执行文件")
	profile := flags.String("profile", "actovo", "隧道客户端配置名称")
	tunnelID := flags.String("tunnel-id", "", "新建配置时使用的 OpenAI Tunnel ID")
	serverURL := flags.String("mcp-server-url", "", "新建配置时使用的本机 MCP URL")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || strings.TrimSpace(*profile) == "" {
		return errors.New("OpenAI Secure MCP Tunnel 需要有效的 profile")
	}
	if (*tunnelID == "") != (*serverURL == "") {
		return errors.New("初始化 OpenAI Secure MCP Tunnel 时需同时指定 --tunnel-id 和 --mcp-server-url")
	}
	if *tunnelID != "" {
		parsed, err := url.Parse(*serverURL)
		if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
			parsed.Scheme != "http" && parsed.Scheme != "https" {
			return errors.New("OpenAI Secure MCP Tunnel 需要有效的本机 MCP HTTP(S) 地址")
		}
		host := parsed.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return errors.New("OpenAI Secure MCP Tunnel 仅连接本机 MCP 回环地址")
		}
		if err := run(*client, "init", "--profile", *profile, "--tunnel-id", *tunnelID, "--mcp-server-url", parsed.String()); err != nil {
			return fmt.Errorf("初始化 OpenAI Secure MCP Tunnel: %w", err)
		}
	}
	if err := run(*client, "doctor", "--profile", *profile, "--explain"); err != nil {
		return fmt.Errorf("检查 OpenAI Secure MCP Tunnel 配置: %w", err)
	}
	return run(*client, "run", "--profile", *profile)
}
