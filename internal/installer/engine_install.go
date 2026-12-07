package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	skills "github.com/A-m-o-r-F-a-t-i/actovo/internal/skill"
	skillbundle "github.com/A-m-o-r-F-a-t-i/actovo/internal/skill/bundle"
	skillstate "github.com/A-m-o-r-F-a-t-i/actovo/internal/skill/state"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

func (engine Engine) install(ctx context.Context, store *Store, request Request) (Result, error) {
	// Run holds the install lock and has restored any interrupted trial. Only
	// that settled configuration may supply omitted runtime choices.
	request, err := hydrateExistingRuntime(request)
	if err != nil {
		return Result{}, err
	}
	platform := currentPlatform()
	sourceVersion := existingVersion(request)
	freshPermissionHome := provenFreshPermissionHome(request)
	if request.Version == "" {
		// repair 没有新 payload 时，目标就是当前还在跑的版本，不能改用当前进程的 buildinfo。
		if request.Action == ActionRepair && request.PayloadDir == "" && sourceVersion != "" {
			request.Version = sourceVersion
		} else if version, err := payloadVersion(request); err == nil {
			request.Version = version
		} else {
			request.Version = "unknown"
		}
	}

	transaction, err := newTransaction(request, platform, sourceVersion)
	if err != nil {
		return Result{}, err
	}
	if request.TransactionID != "" {
		if _, statErr := os.Stat(store.ResultPath(transaction.TransactionID)); !os.IsNotExist(statErr) {
			return Result{}, errors.New("install transaction-id has already been used or cannot be inspected")
		}
	}
	timing := newInstallTimingRecorder(transaction.StartedAt)
	timing.begin(InstallStageInstallerStaging)
	transaction.Timing = timing.snapshot()
	if err := store.WriteTransaction(transaction); err != nil {
		return Result{}, err
	}
	journal := newJournal(store.Root(), transaction.TransactionID)
	result := Result{
		SchemaVersion: SchemaVersion,
		TransactionID: transaction.TransactionID,
		Platform:      platform,
		Action:        request.Action,
		Version:       request.Version,
		StartedAt:     transaction.StartedAt,
	}
	syncTiming := func() {
		summary := timing.snapshot()
		transaction.Timing = cloneTimingSummary(summary)
		result.Timing = cloneTimingSummary(summary)
	}
	timing.finishActive()
	syncTiming()

	fail := func(phase Phase, err error, staged stagedInstall) (Result, error) {
		timing.finishActive()
		syncTiming()
		transaction.Phase = PhaseRollback
		result.Failure = &updateengine.Failure{Code: string(phase) + "_failed", Message: err.Error(), At: time.Now().UTC()}
		if staged.Journal != nil {
			if rollbackErr := rollbackInstall(ctx, request, staged); rollbackErr != nil {
				result.Failure.Code = FailureRollbackFailed
				result.Failure.Message = errors.Join(err, rollbackErr).Error()
				result = projectRestoredResult(result, transaction, request, false)
				transaction.ActiveVersion = result.ActiveVersion
				transaction.FallbackVersion = result.FallbackVersion
				completed, completeErr := store.Complete(transaction, updateengine.StateFailed, result)
				if completeErr != nil {
					return result, errors.Join(err, rollbackErr, completeErr)
				}
				return completed, errors.Join(err, rollbackErr)
			}
			// 文件和服务已经回到安装前。Version 仍记录失败目标；
			// PublicURL / LocalMCPURL / PrivilegeMode 必须是恢复后的 known-good，不能留失败目标。
			result = projectRestoredResult(result, transaction, request, true)
			transaction.ActiveVersion = result.ActiveVersion
			transaction.FallbackVersion = result.FallbackVersion
			if runtimeGOOS() == "windows" && request.DeferCommit {
				// The adapter still owns registry/auth restoration and old-Core
				// activation. Keep recovery data until its health acknowledgement.
				return leaveAdapterRollbackPending(store, transaction, result, err)
			}
			return sealRolledBackInstall(store, transaction, result, err)
		}
		transaction.Phase = phase
		result = projectRestoredResult(result, transaction, request, false)
		completed, completeErr := store.Complete(transaction, updateengine.StateFailed, result)
		if completeErr != nil {
			return result, errors.Join(err, completeErr)
		}
		return completed, err
	}

	transaction.Phase = PhaseVerify
	timing.begin(InstallStageVerify)
	syncTiming()
	if err := store.WriteTransaction(transaction); err != nil {
		return fail(PhaseVerify, err, stagedInstall{})
	}
	if request.Action == ActionRepair && request.PayloadDir == "" && request.BinaryPath == "" {
		request.BinaryPath = repairBinary(request)
	}
	if err := verifyRequest(request); err != nil {
		return fail(PhaseVerify, err, stagedInstall{})
	}
	timing.finishActive()
	syncTiming()

	transaction.Phase = PhaseStage
	timing.begin(InstallStagePayloadWrite)
	syncTiming()
	if err := store.WriteTransaction(transaction); err != nil {
		return fail(PhaseStage, err, stagedInstall{})
	}
	staged, err := stagePayload(request, journal)
	if err != nil {
		return fail(PhaseStage, err, stagedInstall{Journal: journal})
	}
	timing.finishActive()
	syncTiming()

	transaction.Phase = PhaseActivate
	transaction.State = updateengine.StateTrial
	timing.begin(InstallStageConfigSkillBootstrap)
	syncTiming()
	if err := store.WriteTransaction(transaction); err != nil {
		return fail(PhaseActivate, err, staged)
	}
	if err := initializeInstallPermissions(ctx, request, freshPermissionHome, staged.Journal); err != nil {
		return fail(PhaseActivate, err, staged)
	}
	activated, err := activateInstall(ctx, request, staged)
	if err != nil {
		return fail(PhaseActivate, err, staged)
	}
	result.LocalMCPURL = activated.LocalMCPURL
	result.PublicURL = activated.PublicURL
	result.PrivilegeMode = activated.PrivilegeMode
	result.ActiveVersion = activated.ActiveVersion
	result.Warnings = append(result.Warnings, activated.Warnings...)
	transaction.ActiveVersion = activated.ActiveVersion
	if err := migrateInstalledPlugins(ctx, request, staged.Journal); err != nil {
		return fail(PhaseActivate, err, staged)
	}
	timing.finishActive()
	syncTiming()

	if request.StartService {
		transaction.Phase = PhaseStart
		timing.begin(InstallStageServiceStart)
		syncTiming()
		if err := store.WriteTransaction(transaction); err != nil {
			return fail(PhaseStart, err, staged)
		}
		if err := startPlatformServices(ctx, request, staged.Journal); err != nil {
			return fail(PhaseStart, err, staged)
		}
		timing.finishActive()
		syncTiming()

		if !request.SkipHealth && shouldWaitForHealth(request) {
			transaction.Phase = PhaseHealth
			timing.begin(InstallStageReadinessWait)
			syncTiming()
			if err := store.WriteTransaction(transaction); err != nil {
				return fail(PhaseHealth, err, staged)
			}
			host, port := resolveListenAddress(request)
			endpoint := healthURL(host, port)
			var healthErr error
			if runtimeGOOS() != "darwin" && request.Version != "unknown" {
				healthErr = updateengine.WaitForVersion(ctx, []string{endpoint}, strings.TrimPrefix(request.Version, "v"), 45*time.Second)
			}
			if healthErr != nil {
				return fail(PhaseHealth, healthErr, staged)
			}
			if waitErr := waitHealthyWithProbe(ctx, request, endpoint, 45*time.Second); waitErr != nil {
				if healthErr != nil {
					waitErr = errors.Join(healthErr, waitErr)
				}
				return fail(PhaseHealth, waitErr, staged)
			}
			result.Healthy = true
			timing.finishActive()
			syncTiming()
		}
	}

	if !request.SkipSkills && strings.TrimSpace(staged.SkillBundle) != "" {
		transaction.Phase = PhaseSkills
		timing.begin(InstallStageConfigSkillBootstrap)
		syncTiming()
		if err := store.WriteTransaction(transaction); err != nil {
			return fail(PhaseSkills, err, staged)
		}
		if err := bootstrapSkills(ctx, request, staged.LiveBinary, staged.SkillBundle); err != nil {
			return fail(PhaseSkills, err, staged)
		}
		timing.finishActive()
		syncTiming()
	}

	if shouldStartTunnelInTransaction(request) {
		transaction.Phase = PhaseTunnel
		syncTiming()
		if err := store.WriteTransaction(transaction); err != nil {
			return fail(PhaseTunnel, err, staged)
		}
		// Core health 是安装/更新的提交边界。Tunnel 公网就绪依赖外部网络和 Cloudflare 状态，
		// 不能因此回滚健康的 Core；但启动本地 Tunnel 宿主仍属于可控步骤，如果连宿主都无法
		// 调度，应保留 warning，避免把“公网尚未真正启动”误报成完整成功。
		if err := startTunnelServices(ctx, request, staged.Journal); err != nil {
			result.Warnings = append(result.Warnings, "Tunnel startup could not be scheduled: "+err.Error())
		} else if request.TunnelMode == "quick" {
			if publicURL := readQuickTunnelURL(request.RuntimeRoot); publicURL != "" {
				result.PublicURL = publicURL
			}
		}
	}
	timing.complete()
	syncTiming()

	if request.DeferCommit {
		// 平台外部状态还没被 OS adapter 确认。现在只能停在 trial，
		// committed 必须由后续 install commit 单独写入。
		transaction.State = updateengine.StateTrial
		transaction.Phase = PhaseCommit
		if err := store.WriteTransaction(transaction); err != nil {
			return result, err
		}
		result.SchemaVersion = SchemaVersion
		result.TransactionID = transaction.TransactionID
		result.Platform = platform
		result.Action = request.Action
		result.State = updateengine.StateTrial
		result.Phase = PhaseCommit
		result.StartedAt = transaction.StartedAt
		if err := store.WriteResult(result); err != nil {
			return result, err
		}
		return result, nil
	}

	transaction.Phase = PhaseCommit
	syncTiming()
	if err := store.WriteTransaction(transaction); err != nil {
		return fail(PhaseCommit, err, staged)
	}
	completed, err := commitPreparedInstall(store, transaction, result)
	if err != nil {
		return result, err
	}

	return completed, nil
}

func shouldStartTunnelInTransaction(request Request) bool {
	if !request.StartService || request.DeferCommit {
		return false
	}
	return request.TunnelMode == "quick" || request.TunnelMode == "named"
}

func bootstrapSkills(ctx context.Context, request Request, executable, bundleDir string) error {
	home := skillStorageHome(request)
	if home == "" {
		return nil
	}
	// Linux 上 Engine 由 wrapper 以 root 执行；skill state 必须以 service user
	// 身份落盘，root 写入会让运行时无法读写自己的状态目录。降权路径见
	// skill_bootstrap_linux.go；非 Linux 或非 root 时走进程内路径。
	handled, err := tryBootstrapAsServiceUser(ctx, request, executable, home, bundleDir)
	if handled || err != nil {
		return err
	}
	cfg, err := config.StorageConfig(home)
	if err != nil {
		return err
	}
	stateDir, err := config.SkillStateDir(cfg)
	if err != nil {
		return err
	}
	state, err := skillstate.New(stateDir)
	if err != nil {
		return err
	}
	manager, err := skills.New(state)
	if err != nil {
		return err
	}
	_, err = skillbundle.Bootstrap(ctx, state, manager, bundleDir)
	return err
}

func skillStorageHome(request Request) string {
	home := strings.TrimSpace(request.AgentDockHome)
	if home == "" && strings.TrimSpace(request.DataDir) != "" {
		home = filepath.Join(request.DataDir, ".actovo")
	}
	return home
}
