package installer

import (
	"context"
	"errors"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

func removeWarning(warnings []string, remove string) []string {
	filtered := warnings[:0]
	for _, warning := range warnings {
		if warning != remove {
			filtered = append(filtered, warning)
		}
	}
	return filtered
}

func windowsUninstallAdapterWarnings(request Request) []string {
	if runtimeGOOS() != "windows" || request.PurgeData {
		return nil
	}
	// Engine 停进程不是整个产品卸载完成。Task/Registry/文件仍由 OS adapter 负责。
	return []string{"windows_adapter_pending"}
}

func (engine Engine) uninstall(ctx context.Context, store *Store, request Request) (Result, error) {
	platform := currentPlatform()
	sourceVersion := existingVersion(request)
	transaction, err := store.ReadTransaction()
	if err == nil && transaction.Action == ActionUninstall && transaction.State == updateengine.StateTrial {
		// uninstall 事务按 transaction id 可重入：pending trial 必须重绑定同一事务。
		// destructive cleanup 失败重跑时 stable binary 可能已被清理，新建事务会让
		// 旧 detached helper 的 commit 因事务改写而永远失败。
		// 但重入只允许参数完全一致：roots 与 purge 意图漂移必须拒绝，
		// 否则同一 transaction 会在第二次请求下执行不同的清理语义。
		if err := ensureUninstallIntentMatches(transaction, request); err != nil {
			return Result{}, err
		}
	} else {
		transaction, err = newTransaction(request, platform, sourceVersion)
		if err != nil {
			return Result{}, err
		}
	}
	transaction.Phase = PhaseRollback
	if err := store.WriteTransaction(transaction); err != nil {
		return Result{}, err
	}
	// adapter 依赖 engine 解析后的任务名删除计划任务；每次运行都重新解析，
	// 保证 retry 与首次运行得到同一个 adapter 契约。
	uninstallTaskName := windowsManagedTaskName(request)

	fail := func(err error) (Result, error) {
		result := Result{
			Failure:       &updateengine.Failure{Code: FailureUninstallFailed, Message: err.Error(), At: time.Now().UTC()},
			Version:       request.Version,
			ActiveVersion: sourceVersion,
			Healthy:       false,
		}
		completed, completeErr := store.Complete(transaction, updateengine.StateFailed, result)
		if completeErr != nil {
			return result, errors.Join(err, completeErr)
		}
		return completed, err
	}

	if err := uninstallPlatform(ctx, request); err != nil {
		return fail(err)
	}
	if request.PurgeConfig && !request.PurgeData {
		if err := purgeInstallConfig(request); err != nil {
			return fail(err)
		}
	}
	if request.PurgeData {
		if err := purgeInstallData(request); err != nil {
			return fail(err)
		}
		// runtime-root 已经删掉，不能再写 journal 把卸载成功伪装成“状态还在”。
		now := time.Now().UTC()
		return Result{
			SchemaVersion: SchemaVersion,
			TransactionID: transaction.TransactionID,
			Platform:      platform,
			Action:        ActionUninstall,
			State:         updateengine.StateCommitted,
			Phase:         PhaseCommit,
			Version:       request.Version,
			ActiveVersion: sourceVersion,
			Healthy:       false,
			TaskName:      uninstallTaskName,
			StartedAt:     transaction.StartedAt,
			CompletedAt:   now,
		}, nil
	}

	result := Result{
		Version:       request.Version,
		ActiveVersion: sourceVersion,
		Healthy:       false,
		TaskName:      uninstallTaskName,
		Warnings:      windowsUninstallAdapterWarnings(request),
	}
	if request.DeferCommit {
		// Windows OS adapter 还要删 Task/Registry/文件。现在只能停在 trial，
		// 不能把 Engine 停进程写成“整个产品已经卸载完成”。
		transaction.State = updateengine.StateTrial
		transaction.Phase = PhaseCommit
		if err := store.WriteTransaction(transaction); err != nil {
			return result, err
		}
		result.SchemaVersion = SchemaVersion
		result.TransactionID = transaction.TransactionID
		result.Platform = platform
		result.Action = ActionUninstall
		result.State = updateengine.StateTrial
		result.Phase = PhaseCommit
		result.StartedAt = transaction.StartedAt
		if err := store.WriteResult(result); err != nil {
			return result, err
		}
		return result, nil
	}

	completed, err := store.Complete(transaction, updateengine.StateCommitted, result)
	if err != nil {
		return result, err
	}
	discardJournal(store.Root(), transaction.TransactionID)
	return completed, nil
}

func runtimeGOOS() string {
	return currentPlatform()
}
