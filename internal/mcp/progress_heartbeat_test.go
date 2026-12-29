package mcp

import (
	"context"
	"sync"
	"testing"
	"time"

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
