package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/processlock"
)

type Engine struct{}

func (engine Engine) Run(ctx context.Context, request Request) (Result, error) {
	request, err := normalizeRequest(request)
	if err != nil {
		return Result{}, err
	}
	installRoot, err := absPath(request.InstallRoot)
	if err != nil {
		return Result{}, fmt.Errorf("install-root: %w", err)
	}
	runtimeRoot, err := absPath(request.RuntimeRoot)
	if err != nil {
		return Result{}, fmt.Errorf("runtime-root: %w", err)
	}
	if request.RuntimeRootLiteral == "" {
		request.RuntimeRootLiteral = request.RuntimeRoot
	}
	request.InstallRoot = installRoot
	request.RuntimeRoot = runtimeRoot

	store, err := NewStore(request.StateRoot())
	if err != nil {
		return Result{}, err
	}
	lock, err := processlock.Acquire(ctx, store.LockPath())
	if err != nil {
		return Result{}, fmt.Errorf("lock install transaction: %w", err)
	}
	defer lock.Release()

	switch request.Action {
	case ActionUninstall:
		if recovered, err := engine.recoverInterrupted(ctx, store, request); err != nil {
			return recovered, err
		}
		return engine.uninstall(ctx, store, request)
	case ActionAbandon:
		return engine.abandon(ctx, store, request)
	case ActionCommit:
		return engine.commit(ctx, store, request)
	case ActionRestoreFiles:
		return engine.restoreFiles(ctx, store, request)
	case ActionRepair:
		request.Channel = "repair"
		if recovered, err := engine.recoverInterrupted(ctx, store, request); err != nil {
			return recovered, err
		}
		return engine.install(ctx, store, request)
	default:
		if recovered, err := engine.recoverInterrupted(ctx, store, request); err != nil {
			return recovered, err
		}
		return engine.install(ctx, store, request)
	}
}

func verifyRequest(request Request) error {
	if request.Action == ActionUninstall {
		return nil
	}
	if request.PayloadDir == "" && request.BinaryPath == "" {
		if request.Action == ActionRepair {
			return errors.New("repair 找不到已安装的 binary；请提供 --payload-dir 或 --binary")
		}
		return errors.New("install 需要 --payload-dir 或 --binary")
	}
	if request.PayloadDir != "" {
		info, err := os.Stat(request.PayloadDir)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("payload-dir 无效：%s", request.PayloadDir)
		}
	}
	if request.BinaryPath != "" {
		info, err := os.Stat(request.BinaryPath)
		if err != nil || info.IsDir() {
			return fmt.Errorf("binary 无效：%s", request.BinaryPath)
		}
	}
	if request.TunnelMode == "named" && strings.TrimSpace(request.ServerURL) == "" {
		return errors.New("Named Tunnel 必须提供 --server-url")
	}
	return nil
}
