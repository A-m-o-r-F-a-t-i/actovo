package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/cmd/actovo/internal/logx"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopcontrol"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/httpx"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/selfupdate"
)

func runServer(ctx context.Context, args []string, stderr io.Writer) error {
	managed := strings.TrimSpace(os.Getenv("ACTOVO_RUNTIME_ROOT")) != ""
	if len(args) == 0 {
		path, err := config.ResolveSettingsFile("")
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); err == nil || !errors.Is(err, os.ErrNotExist) || strings.TrimSpace(os.Getenv("ACTOVO_CONFIG")) != "" {
			return serveSettings(ctx, config.FileService{Path: path}, stderr, managed, false)
		}
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("actovo", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "用法：")
		fmt.Fprintln(stderr, "  actovo serve [--config <文件>] [--allow-elevated]")
		fmt.Fprintln(stderr, "  actovo --version")
		fmt.Fprintln(stderr, "  actovo version [--json]")
		fmt.Fprintln(stderr, "  actovo update [--check]")
		fmt.Fprintln(stderr, "  actovo service <status|start|stop|restart|autostart> --runtime-root <目录>")
		fmt.Fprintln(stderr, "  actovo tunnel <status|start|stop|restart|regenerate|configure|autostart> --runtime-root <目录>")
		fmt.Fprintln(stderr, "  actovo skill bootstrap --bundle <目录>")
		fmt.Fprintln(stderr, "  actovo install --install-root <目录> [--payload-dir <目录>|--binary <文件>]")
		fmt.Fprintln(stderr, "  actovo uninstall --install-root <目录>")
		fmt.Fprintln(stderr, "\n服务参数：")
		flags.PrintDefaults()
	}
	flags.StringVar(&cfg.Host, "host", cfg.Host, "HTTP bind host")
	flags.IntVar(&cfg.Port, "port", cfg.Port, "HTTP bind port")
	flags.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "log level: debug, info, warn, error")
	flags.BoolVar(&cfg.MCPAppsEnabled, "mcp-apps-enabled", cfg.MCPAppsEnabled, "expose optional MCP Apps UI resources and metadata")
	flags.BoolVar(&cfg.Stdio, "stdio", cfg.Stdio, "serve JSON-RPC over stdio")
	flags.BoolVar(&cfg.AllowElevated, "allow-elevated", false, "allow starting Actovo Core with Administrator/root privileges")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("未知命令或参数：%s", flags.Arg(0))
	}
	if len(args) == 0 && managed {
		if err := checkElevatedPrivilege(cfg.AllowElevated); err != nil {
			return err
		}
		path, err := config.ResolveSettingsFile("")
		if err != nil {
			return err
		}
		if err := cfg.Normalize(); err != nil {
			return err
		}
		service := config.FileService{Path: path}
		if err := service.InitializeManaged(ctx, cfg); err != nil {
			return err
		}
		return serveSettings(ctx, service, stderr, true, cfg.AllowElevated)
	}
	return serveConfigured(ctx, cfg, stderr)
}

func serveConfigured(ctx context.Context, cfg config.Config, stderr io.Writer) error {
	if err := checkElevatedPrivilege(cfg.AllowElevated); err != nil {
		return err
	}
	completeConfig := traceStartupPhase(stderr, "configuration")
	err := cfg.Normalize()
	completeConfig(err)
	if err != nil {
		return err
	}
	if err := cfg.ValidateAuth(); err != nil {
		return err
	}
	logx.Setup(cfg.LogLevel, stderr)
	if err := selfupdate.RepairDesktopRuntimeIfNeeded(ctx, stderr); err != nil {
		// Windows v0.7.4 及更早版本只会替换 core。新版 core 启动时尝试补齐同版本控制面板，
		// 失败不应阻断 MCP 服务启动；保留明确日志并在下次启动继续重试。
		slog.Warn("desktop runtime repair skipped", "error", err)
	}
	slog.Info("server starting", "state_root", cfg.AgentDockHome, "workspace_root", cfg.AgentDockDefaultDir, "path_model", config.PathModel, "host", cfg.Host, "port", cfg.Port, "stdio", cfg.Stdio, "log_level", cfg.LogLevel, "mcp_apps_enabled", cfg.MCPAppsEnabled)
	completeRuntime := traceStartupPhase(stderr, "runtime")
	runtime, err := app.NewRuntime(cfg)
	completeRuntime(err)
	if err != nil {
		return err
	}
	defer func() {
		if err := runtime.Close(); err != nil {
			slog.Warn("runtime close failed", "error", err)
		}
	}()
	if err := runtime.EnableManagedMCPToolReview(); err != nil {
		return fmt.Errorf("initialize external MCP tool review: %w", err)
	}
	server := mcp.NewServer(runtime, cfg)
	if cfg.Stdio {
		return serveStdio(ctx, server)
	}
	serviceCtx, cancelServices := context.WithCancel(ctx)
	defer cancelServices()
	runtimeRoot := strings.TrimSpace(os.Getenv("ACTOVO_RUNTIME_ROOT"))
	if runtimeRoot == "" {
		return httpx.Serve(serviceCtx, server, runtime, cfg)
	}

	// 桌面控制端点与 HTTP/MCP 服务共享同一生命周期；任一端点异常退出时，
	// 取消另一个端点并返回明确错误，避免后台只剩半套控制面。
	done := make(chan error, 2)
	go func() { done <- httpx.Serve(serviceCtx, server, runtime, cfg) }()
	go func() {
		done <- desktopcontrol.Serve(serviceCtx, runtimeRoot, func(controlCtx context.Context, request desktopcontrol.Request) (any, error) {
			return desktopruntime.DispatchControlRequest(controlCtx, request)
		})
	}()
	err = <-done
	cancelServices()
	<-done
	return err
}
func serveStdio(ctx context.Context, server *mcp.Server) error {
	done := make(chan error, 1)
	go func() { done <- server.ServeStdio(os.Stdin, os.Stdout) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return nil
	}
}
