package command

import (
	"time"
)

type commandExecutionMode string

const (
	commandExecutionModeAuto  commandExecutionMode = "auto"
	commandExecutionModeSync  commandExecutionMode = "sync"
	commandExecutionModeAsync commandExecutionMode = "async"

	completedSessionRetention       = time.Hour
	sessionKillWait                 = 3 * time.Second
	defaultCommandYield             = 10 * time.Second
	maxCommandYield                 = 30 * time.Second
	minSessionObserveDelay          = 5 * time.Second
	intermediateSessionObserveDelay = 15 * time.Second
	maxSessionObserveDelay          = 60 * time.Second
	maxSessionObserveWaitMS         = 300000
	maxCommandTimeout               = 24 * time.Hour
	maxCommandOutputBytes           = 4 << 20
	maxConcurrentCommandSessions    = 32
	maxRetainedCommandSessions      = 128
)

func commandExecutionModeArg(raw string) (commandExecutionMode, error) {
	if raw == "" {
		raw = string(commandExecutionModeAuto)
	}
	mode := commandExecutionMode(raw)
	switch mode {
	case commandExecutionModeAuto, commandExecutionModeSync, commandExecutionModeAsync:
		return mode, nil
	default:
		return "", toolErrorDetails(
			"INVALID_EXECUTION_MODE",
			"execution_mode must be auto, sync, or async",
			"validation",
			map[string]any{"execution_mode": mode, "allowed": []string{"auto", "sync", "async"}},
		)
	}
}

func commandTimeout(requested *int) (time.Duration, error) {
	timeoutMS := intValue(requested, 30000)
	if timeoutMS <= 0 {
		return 0, toolErrorDetails(
			"INVALID_TIMEOUT",
			"timeout_ms must be a positive integer",
			"validation",
			map[string]any{"timeout_ms": timeoutMS},
		)
	}
	maximumMS := int(maxCommandTimeout / time.Millisecond)
	if timeoutMS > maximumMS {
		timeoutMS = maximumMS
	}
	return time.Duration(timeoutMS) * time.Millisecond, nil
}

func commandOutputLimit(requested *int) int {
	return boundedInt(intValue(requested, 65536), 65536, 1, maxCommandOutputBytes)
}
