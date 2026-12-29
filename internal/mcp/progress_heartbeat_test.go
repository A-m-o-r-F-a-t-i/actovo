package mcp

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProgressHeartbeatSendsNotifications(t *testing.T) {
	origDelay := progressHeartbeatInitialDelay
	origInterval := progressHeartbeatInterval
	progressHeartbeatInitialDelay = 25 * time.Millisecond
	progressHeartbeatInterval = 30 * time.Millisecond
	t.Cleanup(func() {
		progressHeartbeatInitialDelay = origDelay
		progressHeartbeatInterval = origInterval
	})

	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "test-server", Version: "1.0.0"}, nil)
	server.AddTool(&mcpsdk.Tool{
		Name:        "slow_tool",
		Description: "sleeps briefly",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, req *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		stop := startProgressHeartbeat(ctx, req, "slow_tool", time.Now())
		defer stop()
		time.Sleep(100 * time.Millisecond)
		return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "ok"}}}, nil
	})

	var mu sync.Mutex
	var received []*mcpsdk.ProgressNotificationParams
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test-client", Version: "1.0.0"}, &mcpsdk.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcpsdk.ProgressNotificationClientRequest) {
			mu.Lock()
			received = append(received, req.Params)
			mu.Unlock()
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	clientTransport, serverTransport := mcpsdk.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer serverSession.Close()

	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer clientSession.Close()

	params := &mcpsdk.CallToolParams{Name: "slow_tool"}
	params.SetProgressToken("tok-1")
	if _, err := clientSession.CallTool(ctx, params); err != nil {
		t.Fatalf("CallTool: %v", err)
	}

	mu.Lock()
	count := len(received)
	mu.Unlock()
	if count < 2 {
		t.Fatalf("expected at least 2 progress heartbeat notifications, got %d", count)
	}
}

func TestStreamableHTTPKeepsLongCallsAliveWithProgress(t *testing.T) {
	if testing.Short() {
		t.Skip("需要验证超过 45 秒的真实 HTTP 流")
	}
	const workTime = 46 * time.Second
	server := NewServer(nil, config.Config{})
	server.sdk.AddTool(&mcpsdk.Tool{
		Name: "duration_probe", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(ctx context.Context, req *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		stop := startProgressHeartbeat(ctx, req, "duration_probe", time.Now())
		defer stop()
		timer := time.NewTimer(workTime)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: "completed"}}}, nil
		}
	})
	endpoint := httptest.NewServer(server.HTTPHandler())
	defer endpoint.Close()
	type progressEvent struct {
		at     time.Time
		params mcpsdk.ProgressNotificationParams
	}
	progress := make(chan progressEvent, 16)
	client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "long-call-probe", Version: "1.0"}, &mcpsdk.ClientOptions{
		ProgressNotificationHandler: func(ctx context.Context, req *mcpsdk.ProgressNotificationClientRequest) {
			select {
			case progress <- progressEvent{at: time.Now(), params: *req.Params}:
			case <-ctx.Done():
			}
		},
	})
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	clientSession, err := client.Connect(ctx, &mcpsdk.StreamableClientTransport{Endpoint: endpoint.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()
	params := &mcpsdk.CallToolParams{Name: "duration_probe"}
	params.SetProgressToken("long-call")
	started := time.Now()
	result, err := clientSession.CallTool(ctx, params)
	if err != nil || result == nil || result.IsError || len(result.Content) != 1 {
		t.Fatalf("长调用失败: %+v, %v", result, err)
	}
	completed := time.Now()
	if completed.Sub(started) < 45*time.Second {
		t.Fatal("长调用未达到 45 秒")
	}
	previous, lastStep := started, float64(0)
	for len(progress) > 0 {
		event := <-progress
		if event.params.ProgressToken != "long-call" || event.params.Progress <= lastStep || event.at.Sub(previous) > 20*time.Second {
			t.Fatalf("流式进度中断或顺序异常: %+v, 间隔 %s", event.params, event.at.Sub(previous))
		}
		previous, lastStep = event.at, event.params.Progress
	}
	if lastStep < 4 || completed.Sub(previous) > 20*time.Second {
		t.Fatalf("长调用未收到持续进度: %v, 最后间隔 %s", lastStep, completed.Sub(previous))
	}
}
