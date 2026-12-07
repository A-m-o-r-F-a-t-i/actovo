package command

import (
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/command/session"
)

// snapshotResult 是 Command capability 向外部 Tool Result 的输出边界；Session 核心只暴露强类型快照。
func snapshotResult(snapshot session.Snapshot) Result {
	result := Result{
		"session_id": snapshot.SessionID, "status": publicCommandStatus(snapshot.Status),
		"outcome":    commandOutcome(snapshot),
		"elapsed_ms": snapshot.ElapsedMS, "terminal": snapshot.Terminal,
		"source_complete":      snapshot.StdoutDroppedBytes == 0 && snapshot.StderrDroppedBytes == 0,
		"displayed_bytes":      snapshot.StdoutOutputBytes + snapshot.StderrOutputBytes,
		"total_output_bytes":   snapshot.StdoutTotalBytes + snapshot.StderrTotalBytes,
		"retained_bytes":       max(0, snapshot.StdoutTotalBytes-snapshot.StdoutDroppedBytes) + max(0, snapshot.StderrTotalBytes-snapshot.StderrDroppedBytes),
		"dropped_before_bytes": snapshot.StdoutDroppedBytes + snapshot.StderrDroppedBytes,
		"offset":               map[string]any{"stdout": snapshot.StdoutOffsetBytes, "stderr": snapshot.StderrOffsetBytes},
		"next_offset":          map[string]any{"stdout": snapshot.StdoutNextOffset, "stderr": snapshot.StderrNextOffset},
		"offset_unit":          "utf8_byte",
	}
	if snapshot.Stdout == "" && snapshot.Stderr == "" {
		result["no_change"] = true
		if !snapshot.Completed {
			result["next_observe_after_ms"] = maxSessionObserveDelay.Milliseconds()
		}
	}
	addStreamSnapshotResult(result, "stdout", snapshot.Stdout, snapshot.StdoutOutputBytes, snapshot.StdoutTotalBytes, snapshot.StdoutDroppedBytes, snapshot.StdoutOmittedBytes, snapshot.StdoutOutputLines, snapshot.StdoutTruncated)
	addStreamSnapshotResult(result, "stderr", snapshot.Stderr, snapshot.StderrOutputBytes, snapshot.StderrTotalBytes, snapshot.StderrDroppedBytes, snapshot.StderrOmittedBytes, snapshot.StderrOutputLines, snapshot.StderrTruncated)
	if snapshot.TimedOut {
		result["timed_out"] = true
	}
	addBindingResult(result, snapshot.Binding)
	if snapshot.ActivityWarning != "" {
		result["activity_warning"] = snapshot.ActivityWarning
	}
	if snapshot.OutcomeUnknown {
		result["outcome_unknown"] = true
	}
	if snapshot.Completed && !snapshot.OutcomeUnknown {
		result["exit_code"] = snapshot.ExitCode
		result["command_ok"] = snapshot.CommandOK && snapshot.Status == "exited" && snapshot.ExitCode == 0
	}
	if snapshot.Runtime != "" {
		result["runtime"] = snapshot.Runtime
	}
	if snapshot.WSLDistribution != "" {
		result["wsl_distribution"] = snapshot.WSLDistribution
	}
	if snapshot.Workdir != "" {
		result["workdir"] = snapshot.Workdir
	}
	if snapshot.Status == "running" {
		result["observe_after_ms"] = sessionObserveDelay(snapshot.ElapsedMS).Milliseconds()
	}
	setCommandOperationStatus(result)
	return result
}

func commandOutcome(snapshot session.Snapshot) string {
	if snapshot.OutcomeUnknown {
		return "unknown"
	}
	if !snapshot.Completed {
		return "running"
	}
	if snapshot.TimedOut {
		return "timed_out"
	}
	if snapshot.CommandOK && snapshot.Status == "exited" && snapshot.ExitCode == 0 {
		return "command_succeeded"
	}
	return "command_failed"
}

func addStreamSnapshotResult(result Result, name, text string, outputBytes, totalBytes, droppedBytes, omittedBytes, outputLines int, truncated bool) {
	if text != "" {
		result[name] = text
	}
	if outputBytes > 0 {
		result[name+"_output_bytes"] = outputBytes
	}
	if totalBytes > 0 {
		result[name+"_total_bytes"] = totalBytes
	}
	if droppedBytes > 0 {
		result[name+"_dropped_bytes"] = droppedBytes
	}
	if omittedBytes > 0 {
		result[name+"_omitted_bytes"] = omittedBytes
	}
	if outputLines > 0 {
		result[name+"_output_lines"] = outputLines
	}
	if truncated {
		result[name+"_truncated"] = true
	}
}

func preparationStatusResult(status session.PreparationStatus) map[string]any {
	result := map[string]any{"enabled": status.Enabled}
	if status.Mode != "" {
		result["mode"] = status.Mode
	}
	if status.Policy != "" {
		result["policy"] = status.Policy
	}
	if len(status.Warnings) > 0 {
		result["warnings"] = append([]string(nil), status.Warnings...)
	}
	return result
}

func publicCommandStatus(status string) string {
	switch status {
	case "killed":
		return "cancelled"
	case "unknown":
		return "outcome_unknown"
	default:
		return status
	}
}
