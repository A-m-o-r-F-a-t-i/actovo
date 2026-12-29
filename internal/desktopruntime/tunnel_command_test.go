package desktopruntime

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestOpenAITunnelInitializesChecksAndRunsLocalMCP(t *testing.T) {
	var commands []string
	run := func(client string, args ...string) error {
		commands = append(commands, client+" "+strings.Join(args, " "))
		return nil
	}
	if err := configureOpenAITunnel([]string{"--profile", "work", "--tunnel-id", "tunnel-test", "--mcp-server-url", "http://127.0.0.1:8765/mcp"}, &bytes.Buffer{}, run); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(commands, []string{
		"tunnel-client init --profile work --tunnel-id tunnel-test --mcp-server-url http://127.0.0.1:8765/mcp",
		"tunnel-client doctor --profile work --explain",
		"tunnel-client run --profile work",
	}) {
		t.Fatalf("Secure MCP Tunnel 子命令不正确: %v", commands)
	}
	commands = nil
	if err := configureOpenAITunnel([]string{"--tunnel-id", "tunnel-test", "--mcp-server-url", "https://remote.example/mcp"}, &bytes.Buffer{}, run); err == nil || len(commands) != 0 {
		t.Fatalf("Secure MCP Tunnel 接受了非本机 MCP: %v %v", err, commands)
	}
	diagnostic := errors.New("配置检查失败")
	if err := configureOpenAITunnel(nil, &bytes.Buffer{}, func(client string, args ...string) error {
		_ = run(client, args...)
		return diagnostic
	}); !errors.Is(err, diagnostic) || len(commands) != 1 || !strings.Contains(commands[0], "doctor") {
		t.Fatalf("诊断失败后仍启动了 Secure MCP Tunnel: %v %v", err, commands)
	}
}

func TestRunTunnelCommandRejectsUnknownAction(t *testing.T) {
	err := RunTunnelCommand(context.Background(), []string{"unknown"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "actovo tunnel") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunTunnelCommandRequiresRuntimeRoot(t *testing.T) {
	for _, action := range []string{"start", "verify", "repair"} {
		t.Run(action, func(t *testing.T) {
			err := RunTunnelCommand(context.Background(), []string{action}, &bytes.Buffer{}, &bytes.Buffer{})
			if err == nil || !strings.Contains(err.Error(), "--runtime-root") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRunTunnelCommandValidatesConfigureModeBeforePlatformAccess(t *testing.T) {
	err := RunTunnelCommand(
		context.Background(),
		[]string{"configure", "--runtime-root", t.TempDir(), "--mode", "invalid"},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	if err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunTunnelCommandValidatesAutostartBooleanBeforePlatformAccess(t *testing.T) {
	err := RunTunnelCommand(
		context.Background(),
		[]string{"autostart", "--runtime-root", t.TempDir(), "--enabled", "yes"},
		&bytes.Buffer{},
		&bytes.Buffer{},
	)
	if err == nil || !strings.Contains(err.Error(), "enabled") {
		t.Fatalf("unexpected error: %v", err)
	}
}
