package desktopruntime

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"syscall"
)

var sshDestinationPattern = regexp.MustCompile(`^([[:alnum:]_][[:alnum:]_.-]*@)?([[:alnum:]][[:alnum:].-]*|\[[[:xdigit:]:]+\])$`)

func runSSHTunnel(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	runCtx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	err := startSSHTunnel(runCtx, args, stderr, func(options ...string) error {
		cmd := exec.CommandContext(runCtx, "ssh", options...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
		return cmd.Run()
	})
	if runCtx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func startSSHTunnel(ctx context.Context, args []string, stderr io.Writer, run func(...string) error) error {
	var cfg TunnelProviderConfig
	flags := flag.NewFlagSet("actovo tunnel ssh", flag.ContinueOnError)
	flags.SetOutput(stderr)
	destination := flags.String("destination", "", "SSH 目标，格式为 user@host")
	remotePort := flags.Int("remote-port", 0, "远端回环监听端口，由该主机的 HTTPS 反向代理访问")
	identity := flags.String("identity", "", "OpenSSH 私钥文件路径")
	flags.IntVar(&cfg.ServerPort, "ssh-port", 22, "SSH 服务端口")
	flags.IntVar(&cfg.LocalPort, "core-port", 8765, "本机 Core 公网接口端口")
	flags.StringVar(&cfg.PublicBaseURL, "public-url", "", "Core 配置的公网 HTTPS 地址，包含单段路径前缀")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !sshDestinationPattern.MatchString(*destination) {
		return errors.New("SSH 反向隧道需要有效的 --destination")
	}
	if *remotePort < 1 || *remotePort > 65535 || cfg.ServerPort < 1 || cfg.ServerPort > 65535 {
		return errors.New("SSH 服务端口或远端回环监听端口无效")
	}
	if err := validateForwardedOAuthURL(&cfg); err != nil {
		return err
	}
	if err := verifyForwardedOAuthIssuer(ctx, cfg); err != nil {
		return err
	}
	// 仅将 Core 公网监听端口交给远端回环代理，并让 SSH 在转发失效时退出。
	options := []string{"-F", "none", "-N", "-T", "-p", strconv.Itoa(cfg.ServerPort),
		"-o", "ExitOnForwardFailure=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"-R", fmt.Sprintf("127.0.0.1:%d:127.0.0.1:%d", *remotePort, cfg.LocalPort)}
	if *identity != "" {
		options = append(options, "-i", *identity)
	}
	return run(append(options, "--", *destination)...)
}
