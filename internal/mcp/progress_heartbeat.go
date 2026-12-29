package mcp

import (
	"context"
	"fmt"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// startProgressHeartbeat 在工具执行超过 progressHeartbeatInitialDelay（默认 5 秒）后，
// 每隔 progressHeartbeatInterval（默认 10 秒）向客户端推送一次 notifications/progress 心跳，
// 防止云端代理网关在长任务或等待桌面审批期间因长时间无字节返回而断连。
func startProgressHeartbeat(ctx context.Context, request *mcpsdk.CallToolRequest, toolName string, started time.Time) func() {
	if request == nil || request.Session == nil || request.Params == nil {
		return func() {}
	}
	token := request.Params.GetProgressToken()
	if token == nil {
		return func() {}
	}
	initialDelay := progressHeartbeatInitialDelay
	interval := progressHeartbeatInterval
	if initialDelay <= 0 || interval <= 0 {
		return func() {}
	}

	done := make(chan struct{})
	go func() {
		timer := time.NewTimer(initialDelay)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		step := 1.0
		send := func() {
			elapsed := int(time.Since(started).Seconds())
			_ = request.Session.NotifyProgress(ctx, &mcpsdk.ProgressNotificationParams{
				ProgressToken: token,
				Progress:      step,
				Message:       fmt.Sprintf("%s running (%ds elapsed)", toolName, elapsed),
			})
			step++
		}
		send()

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				send()
			}
		}
	}()

	return func() {
		select {
		case <-done:
		default:
			close(done)
		}
	}
}
