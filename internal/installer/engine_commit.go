package installer

import (
	"context"
	"fmt"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

// commitPreparedInstall 先把 Windows trial pointer 收敛成 committed，再写权威事务。
// pointer 失败时 transaction/result 必须仍是 trial，journal 保留，恢复后可以安全重试完成。
func commitPreparedInstall(store *Store, transaction Transaction, result Result) (Result, error) {
	return commitPreparedInstallWithJournal(store, transaction, result, false)
}

func commitPreparedInstallWithJournal(store *Store, transaction Transaction, result Result, keepJournal bool) (Result, error) {
	if err := commitWindowsActivePointer(transaction.InstallRoot, transaction.TransactionID); err != nil {
		return result, err
	}
	completed, err := store.Complete(transaction, updateengine.StateCommitted, result)
	if err != nil {
		return result, err
	}
	if warnings := cleanupCommittedGenerations(transaction, completed); len(warnings) > 0 {
		updated, warningErr := store.AppendTerminalWarnings(transaction.TransactionID, warnings...)
		if warningErr != nil {
			completed.Warnings = append(completed.Warnings, "generation cleanup warning persistence failed: "+warningErr.Error())
		} else {
			completed = updated
		}
	}
	if !keepJournal {
		discardJournal(store.Root(), transaction.TransactionID)
	}
	return completed, nil
}

func bindInstallTransaction(store *Store, request Request) (Transaction, Result, error) {
	transaction, err := store.ReadTransaction()
	if err != nil {
		return Transaction{}, Result{}, err
	}
	want := strings.TrimSpace(request.TransactionID)
	if want != "" && transaction.TransactionID != want {
		return Transaction{}, Result{}, fmt.Errorf("install 事务不匹配：journal=%s, 请求=%s", transaction.TransactionID, want)
	}
	current, err := store.ReadResult(transaction.TransactionID)
	if err != nil {
		current = resultFromTransaction(transaction)
	}
	if current.TransactionID != "" && current.TransactionID != transaction.TransactionID {
		current = resultFromTransaction(transaction)
	}
	return transaction, current, nil
}

func (engine Engine) commit(ctx context.Context, store *Store, request Request) (Result, error) {
	transaction, current, err := bindInstallTransaction(store, request)
	if err != nil {
		return Result{}, fmt.Errorf("commit: %w", err)
	}
	if transaction.Action == ActionUninstall {
		current.Warnings = removeWarning(current.Warnings, "windows_adapter_pending")
	}
	if request.RequireHealth {
		if err := verifyTransactionHealth(ctx, transaction, request, transaction.TargetVersion); err != nil {
			return current, err
		}
		current.Healthy = true
	}
	if transaction.State == updateengine.StateCommitted && current.TransactionID == transaction.TransactionID {
		if err := commitWindowsActivePointer(transaction.InstallRoot, transaction.TransactionID); err != nil {
			return current, err
		}
		if request.RequireHealth {
			current, err = store.Complete(transaction, updateengine.StateCommitted, current)
			if err != nil {
				return current, err
			}
			if warnings := cleanupCommittedGenerations(transaction, current); len(warnings) > 0 {
				updated, warningErr := store.AppendTerminalWarnings(transaction.TransactionID, warnings...)
				if warningErr != nil {
					current.Warnings = append(current.Warnings, "generation cleanup warning persistence failed: "+warningErr.Error())
				} else {
					current = updated
				}
			}
		}
		if !request.KeepJournal {
			discardJournal(store.Root(), transaction.TransactionID)
		}
		return current, nil
	}
	if transaction.State != updateengine.StateTrial {
		return current, fmt.Errorf("install commit 只能结束 trial，当前 state=%s transaction=%s", transaction.State, transaction.TransactionID)
	}
	return commitPreparedInstallWithJournal(store, transaction, current, request.KeepJournal)
}

func existingVersion(request Request) string {
	store, err := NewStore(request.StateRoot())
	if err != nil {
		return windowsCommittedGeneration(request)
	}
	transaction, err := store.ReadTransaction()
	if err == nil {
		if version := versionFromInstallTransaction(transaction); version != "" {
			return version
		}
	}
	current, err := store.ReadCurrentResult()
	if err == nil {
		if version := versionFromInstallResult(current); version != "" {
			return version
		}
	}
	return windowsCommittedGeneration(request)
}

func versionFromInstallTransaction(transaction Transaction) string {
	switch transaction.Action {
	case ActionUninstall:
		// 卸载终态不是一次成功安装。known-good 是卸载前仍保留的程序版本，
		// 不能把 target_version=unknown 当成下一次 install 的 source。
		return knownInstallVersion(transaction.SourceVersion, transaction.ActiveVersion)
	}
	switch transaction.State {
	case updateengine.StateCommitted:
		if version := knownInstallVersion(transaction.ActiveVersion, transaction.TargetVersion); version != "" {
			return version
		}
	case updateengine.StateRolledBack, updateengine.StateFailed, updateengine.StateTrial, updateengine.StateStaged, updateengine.StateRollingBack:
		return knownInstallVersion(transaction.SourceVersion)
	}
	return ""
}

func versionFromInstallResult(result Result) string {
	if result.Action == ActionUninstall {
		return knownInstallVersion(result.ActiveVersion)
	}
	if result.State != updateengine.StateCommitted {
		return ""
	}
	return knownInstallVersion(result.ActiveVersion, result.Version)
}

func knownInstallVersion(candidates ...string) string {
	for _, candidate := range candidates {
		version := strings.TrimSpace(candidate)
		if version != "" && version != "unknown" && version != "uninstalled" {
			return version
		}
	}
	return ""
}
