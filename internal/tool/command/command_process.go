package command

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/command/session"
)

func (svc *Service) Exec(ctx context.Context, request ExecRequest) (Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.SkillRef == "" {
		request.SkillRef = request.Skill
	}
	if request.Cmd == "" {
		return nil, toolError("INVALID_ARGUMENT", "cmd is required", "validation")
	}
	if (request.Backend == "termux_host" || request.Backend == "android_shizuku") && len(request.Stdin) > 16384 {
		return nil, toolError("ANDROID_STDIN_TOO_LARGE", "Initial Android stdin exceeds 16 KiB; no command was started", "validation")
	}
	if err := request.Binding.Validate(); err != nil {
		return nil, toolError("INVALID_ACTIVITY_BINDING", err.Error(), "validation")
	}
	timeout, err := commandTimeout(request.TimeoutMS)
	if err != nil {
		return nil, err
	}
	executionMode, err := commandExecutionModeArg(request.ExecutionMode)
	if err != nil {
		return nil, err
	}
	defaultYieldMS := int(defaultCommandYield / time.Millisecond)
	yieldMS := boundedInt(intValue(request.YieldTimeMS, defaultYieldMS), defaultYieldMS, 0, int(maxCommandYield/time.Millisecond))
	yield := time.Duration(yieldMS) * time.Millisecond
	maxBytes := commandOutputLimit(request.MaxOutputBytes)
	tty := request.TTY
	commandCtx, err := svc.commandContext()
	if err != nil {
		return nil, err
	}
	var journal *activity.AppendReservation
	if svc.activity != nil {
		journal, err = svc.activity.ReserveAppend(ctx, 2)
		if err != nil {
			return nil, toolErrorDetails("ACTIVITY_CAPACITY", "Command was not started because its activity lifecycle could not be reserved.", "resource_limit", map[string]any{"executed": false, "reason": err.Error()})
		}
	}
	journalTransferred := false
	defer func() {
		if !journalTransferred {
			journal.Close()
		}
	}()
	prepareCtx, prepareCancel := context.WithTimeout(ctx, timeout)
	var invocation commandInvocation
	if request.Backend != "" && request.Backend != "default" {
		invocation, err = svc.prepareAndroidInvocation(prepareCtx, request, timeout)
	} else {
		invocation, err = svc.prepareCommandInvocation(prepareCtx, request)
	}
	preparationErr := prepareCtx.Err()
	prepareCancel()
	if err != nil {
		return nil, err
	}
	skillReleaseHandled := false
	defer func() {
		if !skillReleaseHandled && invocation.skillRelease != nil {
			invocation.skillRelease()
		}
	}()
	// A resolver may return a usable lease concurrently with cancellation.
	// Reject it before dispatch while still releasing the acquired lease.
	if preparationErr != nil {
		return nil, preparationErr
	}

	if !svc.sessions.TryReserve(maxConcurrentCommandSessions) {
		if svc.sessions.Closing() {
			return nil, toolError("RUNTIME_CLOSING", "AgentDock runtime is shutting down", "runtime")
		}
		return nil, toolErrorDetails(
			"SESSION_LIMIT_REACHED",
			"too many command sessions are already running",
			"resource_limit",
			map[string]any{"max_running_sessions": maxConcurrentCommandSessions},
		)
	}
	reservationActive := true
	defer func() {
		if reservationActive {
			svc.sessions.ReleaseReservation()
		}
	}()

	// 这里故意不用请求 ctx 派生子进程生命周期。
	// 背景：exec_command 可能先返回 running，让模型后续通过 session_observe action=status 继续取结果；
	// 如果子进程绑定到单次 MCP 请求 ctx，请求结束时 git push / npm install 等长任务会被杀掉。
	// 因此长任务只受 timeout_ms 和 session_act action=kill/kill_all 控制。
	// Only detach the process lifetime after admitting an uncancelled request.
	if err := ctx.Err(); err != nil {
		svc.sessions.FinishStart()
		return nil, err
	}
	s, sandboxStatus, err := invocation.start(commandCtx, timeout, func(command *exec.Cmd) (func(), session.PreparationStatus) {
		// AgentDock 不额外过滤命令，实际权限边界由所选运行环境决定。
		privilegeWarning := "exec_command runs with the AgentDock process OS user privileges"
		if invocation.execution.Runtime == "wsl" {
			privilegeWarning = "runtime=wsl executes with the selected distribution's default Linux user privileges"
		}
		return func() {}, session.PreparationStatus{Enabled: false, Mode: "none", Policy: "no_command_content_filtering", Warnings: []string{privilegeWarning, "use Docker volumes, service users, file permissions, and network policy as the security boundary"}}
	})
	// 只有 invocation.start 完整返回后，runner、平台进程控制器以及 cmdCtx 取消监听才都已经建立。
	// Runtime.Close 会等待这个启动窗口排空，再取消 commandCtx，避免在半启动状态抢占进程。
	if err != nil {
		svc.sessions.FinishStart()
		return nil, err
	}
	if invocation.skillRelease != nil {
		skillReleaseHandled = true
		go func() { <-s.Done; invocation.skillRelease() }()
	}
	s.SetExecutionContext(invocation.execution)
	s.SetActivityBinding(request.Binding)
	activityDone := svc.trackCommandActivity(s, request, journal)
	journalTransferred = true
	svc.sessions.FinishStart()
	storeSession := func(reason string) Result {
		svc.storeReservedSession(s)
		reservationActive = false
		result := snapshotResult(s.Snapshot("running", maxBytes))
		result["sandbox"] = preparationStatusResult(sandboxStatus)
		result["session_reason"] = reason
		return result
	}

	preserveInputFailure := func() Result {
		result := storeSession("initial_stdin_unconfirmed")
		result["stdin_error"] = "Initial input was not acknowledged; cancellation was requested. Observe the original session and do not resend input."
		return result
	}
	if request.Stdin != "" {
		if err := s.Write(request.Stdin); err != nil {
			s.Kill()
			s.Cancel()
			if invocation.external != nil {
				return preserveInputFailure(), nil
			}
			return nil, fmt.Errorf("write command stdin: %w", err)
		}
	}
	if !tty {
		if err := s.CloseStdin(); err != nil && !errors.Is(err, os.ErrClosed) {
			s.Kill()
			s.Cancel()
			if invocation.external != nil {
				return preserveInputFailure(), nil
			}
			return nil, fmt.Errorf("close command stdin: %w", err)
		}
	}

	switch executionMode {
	case commandExecutionModeAsync:
		return storeSession("explicit_async"), nil
	case commandExecutionModeSync:
		select {
		case <-s.Done:
		case <-ctx.Done():
			return storeSession("request_cancelled"), nil
		}
	case commandExecutionModeAuto:
		timer := time.NewTimer(yield)
		defer timer.Stop()
		select {
		case <-s.Done:
		case <-timer.C:
			return storeSession("foreground_threshold_exceeded"), nil
		case <-ctx.Done():
			return storeSession("request_cancelled"), nil
		}
	}

	err = s.WaitError()
	s.Cancel()
	waitCommandActivity(activityDone)
	var final session.Snapshot
	if modelOutputProjection(ctx) {
		final = s.RetainedSnapshot()
	} else {
		final = s.Snapshot("exited", maxBytes)
	}
	result := snapshotResult(final)
	result["sandbox"] = preparationStatusResult(sandboxStatus)
	if s.TimedOut {
		result["status"] = "timeout"
	}
	if err != nil {
		result["command_error"] = err.Error()
	}
	return result, nil
}
