package command

import (
	"context"
	"fmt"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/command/session"
)

func sessionObserveDelay(elapsedMS int64) time.Duration {
	if elapsedMS < (30 * time.Second).Milliseconds() {
		return minSessionObserveDelay
	}
	if elapsedMS < time.Minute.Milliseconds() {
		return intermediateSessionObserveDelay
	}
	return maxSessionObserveDelay
}

func sessionObserveWait(requested *int, elapsedMS int64) (time.Duration, error) {
	if requested == nil {
		return sessionObserveDelay(elapsedMS), nil
	}
	if *requested < 0 || *requested > maxSessionObserveWaitMS {
		return 0, toolErrorDetails(
			"INVALID_ARGUMENT",
			fmt.Sprintf("wait_ms must be between 0 and %d", maxSessionObserveWaitMS),
			"validation",
			map[string]any{"wait_ms": *requested, "minimum": 0, "maximum": maxSessionObserveWaitMS},
		)
	}
	return time.Duration(*requested) * time.Millisecond, nil
}

func (svc *Service) writeStdin(request SessionActRequest) (Result, error) {
	s, ok := svc.sessions.Get(request.SessionID)
	if !ok {
		return nil, toolError("SESSION_NOT_FOUND", "session not found", "not_found")
	}
	maxBytes := commandOutputLimit(request.MaxOutputBytes)
	select {
	case <-s.Done:
		return svc.completedSessionResult(s, maxBytes, false), nil
	default:
	}

	if request.Chars != "" {
		if err := s.Write(request.Chars); err != nil {
			select {
			case <-s.Done:
				return svc.completedSessionResult(s, maxBytes, false), nil
			default:
			}
			return nil, fmt.Errorf("write session stdin: %w", err)
		}
	}
	select {
	case <-s.Done:
		return svc.completedSessionResult(s, maxBytes, false), nil
	default:
		return snapshotResult(s.Peek("running", maxBytes)), nil
	}
}

func (svc *Service) completedSessionResult(s *session.Session, maxBytes int, consume bool) Result {
	err := s.WaitError()
	s.Cancel()
	var snapshot session.Snapshot
	if consume {
		snapshot = s.Snapshot("exited", maxBytes)
	} else {
		snapshot = s.Peek("exited", maxBytes)
	}
	result := snapshotResult(snapshot)
	if err != nil {
		result["command_error"] = err.Error()
	}
	return result
}

func (svc *Service) killSession(request SessionActRequest) (Result, error) {
	started := time.Now()
	s, ok := svc.sessions.Get(request.SessionID)
	if !ok {
		return nil, toolError("SESSION_NOT_FOUND", "session not found", "not_found")
	}
	select {
	case <-s.Done:
		return svc.completedSessionResult(s, commandOutputLimit(request.MaxOutputBytes), false), nil
	default:
	}
	_, killErr := s.Kill()
	if killErr != nil {
		return nil, toolErrorDetails(
			"SESSION_KILL_FAILED",
			"failed to terminate the session process tree",
			"runtime",
			map[string]any{"session_id": s.ID, "reason": killErr.Error()},
		)
	}
	if !waitForSessionCompletion(s, sessionKillWait) {
		return nil, toolErrorDetails(
			"SESSION_KILL_TIMEOUT",
			"session did not stop after kill request",
			"runtime",
			map[string]any{"session_id": s.ID, "wait_ms": sessionKillWait.Milliseconds()},
		)
	}
	result := snapshotResult(s.Peek("killed", commandOutputLimit(request.MaxOutputBytes)))
	if err := s.WaitError(); err != nil {
		result["command_error"] = err.Error()
	}
	result["kill_operation_ms"] = time.Since(started).Milliseconds()
	return result, nil
}

func (svc *Service) killAll() (Result, error) {
	sessions := svc.sessions.List()
	running := make([]*session.Session, 0, len(sessions))
	items := make([]map[string]any, 0, len(sessions))
	killFailures := make([]map[string]any, 0)
	for _, s := range sessions {
		select {
		case <-s.Done:
			summary := s.Summary()
			s.Cancel()
			items = append(items, map[string]any{"session_id": s.ID, "status": publicCommandStatus(summary.Status)})
		default:
			_, killErr := s.Kill()
			if killErr != nil {
				killFailures = append(killFailures, map[string]any{"session_id": s.ID, "reason": killErr.Error()})
			}
			running = append(running, s)
		}
	}
	completed, timedOut := waitForSessionsCompletion(running, sessionKillWait)
	for _, s := range completed {
		items = append(items, map[string]any{"session_id": s.ID, "status": publicCommandStatus(s.Summary().Status)})
	}
	if len(killFailures) > 0 {
		details := map[string]any{"sessions": killFailures}
		if len(timedOut) > 0 {
			details["timed_out_session_ids"] = timedOut
			details["wait_ms"] = sessionKillWait.Milliseconds()
		}
		return nil, toolErrorDetails(
			"SESSION_KILL_FAILED",
			"failed to terminate one or more session process trees",
			"runtime",
			details,
		)
	}
	if len(timedOut) > 0 {
		return nil, toolErrorDetails(
			"SESSION_KILL_TIMEOUT",
			"one or more sessions did not stop after kill request",
			"runtime",
			map[string]any{"session_ids": timedOut, "wait_ms": sessionKillWait.Milliseconds()},
		)
	}
	return Result{"sessions": items, "count": len(items)}, nil
}

func waitForSessionCompletion(s *session.Session, timeout time.Duration) bool {
	if timeout <= 0 {
		select {
		case <-s.Done:
			return true
		default:
			return false
		}
	}
	select {
	case <-s.Done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func waitForSessionsCompletion(sessions []*session.Session, timeout time.Duration) ([]*session.Session, []string) {
	deadline := time.Now().Add(timeout)
	completed := make([]*session.Session, 0, len(sessions))
	timedOut := make([]string, 0)
	for _, s := range sessions {
		remaining := time.Until(deadline)
		if waitForSessionCompletion(s, remaining) {
			completed = append(completed, s)
			continue
		}
		timedOut = append(timedOut, s.ID)
	}
	return completed, timedOut
}

func (svc *Service) sessionStatus(request SessionObserveRequest) (Result, error) {
	return svc.sessionStatusContext(context.Background(), request)
}

func (svc *Service) sessionStatusContext(ctx context.Context, request SessionObserveRequest) (result Result, failure error) {
	started := time.Now()
	defer func() {
		if result == nil || failure != nil {
			return
		}
		result["waited_ms"] = time.Since(started).Milliseconds()
		result["changed"] = result["status"] != "running" || result["stdout"] != nil || result["stderr"] != nil
		if result["changed"] == false {
			delete(result, "observe_after_ms")
			delete(result, "next_observe_after_ms")
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s, ok := svc.sessions.Get(request.SessionID)
	if !ok {
		return svc.persistedSessionResult(ctx, request.SessionID)
	}
	read := func() (Result, error) {
		if request.Offset == nil {
			if s.Completed() {
				return svc.completedSessionResult(s, commandOutputLimit(request.MaxOutputBytes), true), nil
			}
			return snapshotResult(s.Snapshot("running", commandOutputLimit(request.MaxOutputBytes))), nil
		}
		snapshot, err := s.SnapshotAt("running", commandOutputLimit(request.MaxOutputBytes), *request.Offset)
		if err != nil {
			return nil, toolErrorDetails("INVALID_OUTPUT_CURSOR", err.Error(), "validation", map[string]any{"session_id": request.SessionID})
		}
		value := snapshotResult(snapshot)
		if snapshot.Completed {
			if err := s.WaitError(); err != nil {
				value["command_error"] = err.Error()
			}
		}
		return value, nil
	}
	select {
	case <-s.Done:
		return read()
	default:
	}
	// Validate an explicit cursor before waiting; invalid requests never consume time or output.
	if request.Offset != nil {
		if _, err := s.SnapshotAt("running", 1, *request.Offset); err != nil {
			return nil, toolError("INVALID_OUTPUT_CURSOR", err.Error(), "validation")
		}
	}
	wait, err := sessionObserveWait(request.WaitMS, s.Summary().ElapsedMS)
	if err != nil {
		return nil, err
	}
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-s.Done:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return read()
}

func (svc *Service) storeReservedSession(s *session.Session) {
	svc.sessions.PruneCompletedBefore(time.Now().Add(-completedSessionRetention))
	svc.sessions.AddReserved(s)
	svc.sessions.PruneCompletedToLimit(maxRetainedCommandSessions)
}

func (svc *Service) listSessions() (Result, error) {
	// list 是只读观察入口，不能消费刚完成命令的最终输出。完成结果保留一小时，
	// status 可重复读取终态；过期或超过容量的旧结果在这里统一淘汰。
	svc.sessions.PruneCompletedBefore(time.Now().Add(-completedSessionRetention))
	items := make([]map[string]any, 0)
	for _, s := range svc.sessions.List() {
		summary := s.Summary()
		item := map[string]any{"session_id": summary.ID, "status": publicCommandStatus(summary.Status), "elapsed_ms": summary.ElapsedMS, "timed_out": summary.TimedOut}
		addBindingResult(item, summary.Binding)
		if summary.Runtime != "" {
			item["runtime"] = summary.Runtime
		}
		if summary.Distribution != "" {
			item["wsl_distribution"] = summary.Distribution
		}
		if summary.Workdir != "" {
			item["workdir"] = summary.Workdir
		}
		items = append(items, item)
	}
	return Result{"sessions": items, "count": len(items)}, nil
}
