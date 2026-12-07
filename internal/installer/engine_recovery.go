package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

const installRecoveryTimeout = 3 * time.Minute

func (engine Engine) recoverInterrupted(ctx context.Context, store *Store, request Request) (Result, error) {
	transaction, err := store.ReadTransaction()
	if err != nil {
		if os.IsNotExist(err) {
			return Result{}, nil
		}
		return Result{}, err
	}

	// 卸载事务没有 install rollback journal，不能按安装中断去 Restore。
	if transaction.Action == ActionUninstall {
		return Result{}, nil
	}

	// 终态事务以 transaction.json 为准，不能先读 rollback journal。
	// 成功安装后旧 journal 损坏或被清掉，都不能阻断下一次 install。
	switch transaction.State {
	case updateengine.StateCommitted:
		if err := commitWindowsActivePointer(transaction.InstallRoot, transaction.TransactionID); err != nil {
			return resultFromTransaction(transaction), err
		}
		discardJournal(store.Root(), transaction.TransactionID)
		return Result{}, nil
	case updateengine.StateRolledBack:
		if err := releaseWindowsTrialPointer(transaction.InstallRoot, transaction.TransactionID); err != nil {
			return resultFromTransaction(transaction), fmt.Errorf("previous rollback left a trial generation pointer: %w", err)
		}
		discardJournal(store.Root(), transaction.TransactionID)
		return Result{}, nil
	case "":
		return Result{}, nil
	case updateengine.StateFailed:
		if isExternalRollbackFailure(transaction) {
			if request.Action == ActionUninstall {
				return Result{}, nil
			}
			result := projectRestoredResult(resultFromTransaction(transaction), transaction, request, false)
			return result, errors.New("previous OS adapter rollback failed; repair Task/Registry/service state, then run install abandon without --rollback-failed")
		}
	}

	// pointer 已随本事务 committed、权威事务还停在 trial：只把事务补写成 committed。
	// 绝不能按中断 trial 回滚，否则会删掉 committed pointer 仍指向的 generation。
	if transaction.State == updateengine.StateTrial {
		owned, err := windowsPointerCommittedBy(transaction.InstallRoot, transaction.TransactionID)
		if err != nil {
			return resultFromTransaction(transaction), err
		}
		if owned {
			current, readErr := store.ReadResult(transaction.TransactionID)
			if readErr != nil {
				current = resultFromTransaction(transaction)
			}
			if _, err := commitPreparedInstall(store, transaction, current); err != nil {
				return current, err
			}
			return Result{}, nil
		}
	}

	journal, err := loadJournal(store.Root(), transaction.TransactionID)
	if err != nil {
		return Result{}, fmt.Errorf("load interrupted install journal: %w", err)
	}

	if transaction.State == updateengine.StateFailed && journal == nil {
		// Engine-owned rollback_failed 必须重试 Restore。没有 journal 且已经动过文件时，
		// 每次 install 都要拒绝，不能第二次当成“已处理完”把 v2 文件当 v1 source。
		if installPhaseMayHaveMutatedFiles(transaction.Phase) {
			return resultFromTransaction(transaction), errors.New("interrupted install has no rollback journal after files may have changed")
		}
		return Result{}, nil
	}

	// 未终结的 install 不能当下一次 known-good source。先按 journal 恢复文件/服务，
	// 再把权威状态写成 rolled_back 或 rollback_failed。
	result := resultFromTransaction(transaction)
	result.Failure = &updateengine.Failure{
		Code:    FailureTrialInterrupted,
		Message: "previous install trial was interrupted before commit",
		At:      time.Now().UTC(),
	}
	if journal == nil {
		result = projectRestoredResult(result, transaction, request, false)
		completed, completeErr := store.Complete(transaction, updateengine.StateFailed, result)
		if completeErr != nil {
			return result, completeErr
		}
		if !installPhaseMayHaveMutatedFiles(transaction.Phase) {
			return completed, nil
		}
		return completed, errors.New("interrupted install has no rollback journal after files may have changed")
	}
	rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), installRecoveryTimeout)
	defer cancel()
	if rollbackErr := journal.Restore(rollbackCtx, request); rollbackErr != nil {
		result.Failure.Code = FailureRollbackFailed
		result.Failure.Message = errors.Join(errors.New(result.Failure.Message), rollbackErr).Error()
		result = projectRestoredResult(result, transaction, request, false)
		transaction.ActiveVersion = result.ActiveVersion
		transaction.FallbackVersion = result.FallbackVersion
		completed, completeErr := store.Complete(transaction, updateengine.StateFailed, result)
		if completeErr != nil {
			return result, errors.Join(rollbackErr, completeErr)
		}
		return completed, rollbackErr
	}
	result = projectRestoredResult(result, transaction, request, true)
	transaction.ActiveVersion = result.ActiveVersion
	transaction.FallbackVersion = result.FallbackVersion
	return sealRolledBackInstall(store, transaction, result, nil)
}

func installPhaseMayHaveMutatedFiles(phase Phase) bool {
	switch phase {
	case PhasePrepare, PhaseVerify, "":
		return false
	default:
		return true
	}
}

// sealRolledBackInstall 只有 trial pointer 清掉之后才能写成 rolled_back 并丢 journal。
// 清理失败必须是 failed/rollback_failed，并保留 journal 作为恢复证据。
func sealRolledBackInstall(store *Store, transaction Transaction, result Result, original error) (Result, error) {
	if err := releaseWindowsTrialPointer(transaction.InstallRoot, transaction.TransactionID); err != nil {
		if result.Failure == nil {
			result.Failure = &updateengine.Failure{At: time.Now().UTC()}
		}
		result.Failure.Code = FailureRollbackFailed
		pointerErr := fmt.Errorf("release windows trial pointer: %w", err)
		if strings.TrimSpace(result.Failure.Message) == "" {
			result.Failure.Message = pointerErr.Error()
		} else {
			result.Failure.Message = errors.Join(errors.New(result.Failure.Message), pointerErr).Error()
		}
		transaction.Phase = PhaseRollback
		transaction.ActiveVersion = result.ActiveVersion
		transaction.FallbackVersion = result.FallbackVersion
		completed, completeErr := store.Complete(transaction, updateengine.StateFailed, result)
		if completeErr != nil {
			return result, errors.Join(original, err, completeErr)
		}
		return completed, errors.Join(original, err)
	}
	transaction.Phase = PhaseRollback
	transaction.ActiveVersion = result.ActiveVersion
	transaction.FallbackVersion = result.FallbackVersion
	completed, completeErr := store.Complete(transaction, updateengine.StateRolledBack, result)
	if completeErr != nil {
		return result, errors.Join(original, completeErr)
	}
	discardJournal(store.Root(), transaction.TransactionID)
	return completed, original
}

func (engine Engine) abandon(ctx context.Context, store *Store, request Request) (Result, error) {
	transaction, current, err := bindInstallTransaction(store, request)
	if err != nil {
		return Result{}, fmt.Errorf("abandon: %w", err)
	}

	seal := func(state updateengine.State, code, message string, restored bool) (Result, error) {
		current.Failure = &updateengine.Failure{Code: code, Message: message, At: time.Now().UTC()}
		current = projectRestoredResult(current, transaction, request, restored)
		current.Healthy = restored && request.RequireHealth
		transaction.Phase = PhaseRollback
		transaction.ActiveVersion = current.ActiveVersion
		transaction.FallbackVersion = current.FallbackVersion
		if state == updateengine.StateRolledBack {
			return sealRolledBackInstall(store, transaction, current, nil)
		}
		completed, err := store.Complete(transaction, state, current)
		if err != nil {
			return current, err
		}
		return completed, nil
	}

	if request.RollbackFailed {
		return seal(updateengine.StateFailed, FailureExternalRollbackFailed, "OS adapter 回滚外部状态失败，权威事务不能写成 rolled_back", false)
	}
	if request.RequireHealth {
		if err := verifyTransactionHealth(ctx, transaction, request, transaction.SourceVersion); err != nil {
			failed, recordErr := seal(updateengine.StateFailed, FailureExternalRollbackFailed, err.Error(), false)
			return failed, errors.Join(err, recordErr)
		}
	}
	if current.TransactionID == transaction.TransactionID && current.State == updateengine.StateRolledBack && current.Phase == PhaseRollback {
		if err := releaseWindowsTrialPointer(transaction.InstallRoot, transaction.TransactionID); err != nil {
			return seal(updateengine.StateFailed, FailureRollbackFailed, "release windows trial pointer: "+err.Error(), false)
		}
		// Engine 自己可能已经完成文件回滚，但 Windows 外层 adapter 随后还会恢复
		// Registry/runtime 文件并重新拉起 source。外层确认成功后再次 abandon 时，
		// 必须用最终 runtime 刷新 Result，不能把 Engine 内层回滚时的旧 Quick URL 留成权威结果。
		current = projectRestoredResult(current, transaction, request, true)
		current.Healthy = request.RequireHealth
		transaction.ActiveVersion = current.ActiveVersion
		transaction.FallbackVersion = current.FallbackVersion
		completed, err := store.Complete(transaction, updateengine.StateRolledBack, current)
		if err != nil {
			return current, err
		}
		discardJournal(store.Root(), transaction.TransactionID)
		return completed, nil
	}
	if current.TransactionID == transaction.TransactionID && current.State == updateengine.StateFailed {
		if isExternalRollbackFailure(transaction) {
			// 明确恢复入口：操作者已经修好 Task/Registry/服务后，再次 abandon（不带 --rollback-failed）
			// 才能把外部失败收敛成 rolled_back。Engine journal 成功不能代替这一步。
			return seal(updateengine.StateRolledBack, FailureAbandoned, "operator confirmed external rollback is complete", true)
		}
		return current, nil
	}
	switch transaction.State {
	case updateengine.StateCommitted, updateengine.StateTrial, updateengine.StateStaged, updateengine.StateRollingBack, updateengine.StateRolledBack:
	default:
		return current, fmt.Errorf("install abandon 不能处理 state=%s", transaction.State)
	}
	return seal(updateengine.StateRolledBack, FailureAbandoned, "OS adapter 已完成外部回滚，权威状态撤销为 rolled_back", true)
}

func isExternalRollbackFailure(transaction Transaction) bool {
	if transaction.State != updateengine.StateFailed || transaction.Failure == nil {
		return false
	}
	switch transaction.Failure.Code {
	case FailureExternalRollbackFailed:
		return true
	case FailureRollbackFailed:
		// 兼容本轮之前 abandon --rollback-failed 写入的 rollback_failed + OS adapter 文案。
		return strings.Contains(transaction.Failure.Message, "OS adapter")
	default:
		return false
	}
}

func projectRestoredResult(result Result, transaction Transaction, request Request, restored bool) Result {
	result.Healthy = false
	result.ActiveVersion = transaction.SourceVersion
	result.FallbackVersion = transaction.SourceVersion
	result.LocalMCPURL = ""
	result.PublicURL = ""
	result.PrivilegeMode = ""
	if !restored {
		return result
	}
	activated, err := readActivatedInstall(request)
	if err != nil {
		return result
	}
	result.LocalMCPURL = activated.LocalMCPURL
	result.PublicURL = activated.PublicURL
	result.PrivilegeMode = activated.PrivilegeMode
	return result
}
