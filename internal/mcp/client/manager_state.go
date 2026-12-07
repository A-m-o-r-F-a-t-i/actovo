package client

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

type serverState struct {
	runtimeAcquire       func(context.Context, ServerConfig) (func(), error)
	runtimeRelease       func()
	catalogRetained      func(indexSnapshot)
	catalogChanged       func(protocolClient)
	catalogPublished     func()
	catalogRefreshQueued atomic.Bool
	catalogGeneration    uint64
	clientGeneration     uint64
	snapshot             atomic.Pointer[indexSnapshot]
	discovered           bool
	indexRevision        uint64
	serverVersion        string
	mu                   sync.Mutex
	client               protocolClient
	tools                map[string]Tool
	lastError            string
	lastErrorCode        string
	refreshedAt          time.Time
}

func summaryFor(cfg ServerConfig, state *serverState) ServerSummary {
	if state != nil {
		if snapshot := state.snapshot.Load(); snapshot != nil {
			return summaryForSnapshot(cfg, *snapshot)
		}
	}
	return summaryForSnapshot(cfg, indexSnapshot{})
}

func summaryForLocked(cfg ServerConfig, state *serverState) ServerSummary {
	return summaryForSnapshot(cfg, stateSnapshotLocked(state))
}

func recordStateError(state *serverState, err error) {
	state.lastError = err.Error()
	state.lastErrorCode = "MCP_ERROR"
	var mcpErr *Error
	if errors.As(err, &mcpErr) {
		state.lastErrorCode = mcpErr.Code
	}
	publishStateLocked(state)
}
