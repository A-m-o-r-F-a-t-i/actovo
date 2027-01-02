package httpx

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/requesttrace"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func TestMCPToolReviewRequiresAuthenticatedLocalApproval(t *testing.T) {
	store := toolmcp.NewQuarantineStore(t.TempDir())
	record, _ := store.ObserveTool("fixture", toolmcp.ToolDigestInput{Name: "read", Description: "A fixture tool"})
	mux := http.NewServeMux()
	registerLocalMCPToolReview(mux, config.Config{AuthToken: "workbench-token"}, store, nil)
	for _, tc := range []struct {
		address, token string
		code           int
	}{
		{"192.0.2.10:19500", "workbench-token", http.StatusForbidden},
		{"127.0.0.1:19500", "", http.StatusUnauthorized},
		{"127.0.0.1:19500", "workbench-token", http.StatusOK},
	} {
		body := `{"server_id":"fixture","tool_name":"read","definition_sha256":"` + record.LastSeenHash + `"}`
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8766/api/mcp/tool-review", strings.NewReader(body))
		req.RemoteAddr = tc.address
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		if response.Code != tc.code {
			t.Fatalf("审核请求状态为 %d，期望 %d: %s", response.Code, tc.code, response.Body.String())
		}
		if approved := store.List()[0].Status == toolmcp.QuarantineStatusApproved; approved != (tc.code == http.StatusOK) {
			t.Fatalf("审核状态与鉴权结果不符，状态码 %d", tc.code)
		}
	}
}

func TestMCPToolReviewDeleteAndPruneStale(t *testing.T) {
	store := toolmcp.NewQuarantineStore(t.TempDir())
	store.ObserveTool("active", toolmcp.ToolDigestInput{Name: "t1", Description: "active"})
	store.ObserveTool("stale-a", toolmcp.ToolDigestInput{Name: "p1", Description: "stale"})
	store.ObserveTool("stale-b", toolmcp.ToolDigestInput{Name: "p2", Description: "stale"})

	mux := http.NewServeMux()
	registerLocalMCPToolReview(mux, config.Config{AuthToken: "tok"}, store, func(context.Context) (map[string]bool, error) {
		return map[string]bool{"active": true}, nil
	})

	req := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:8766/api/mcp/tool-review?server_id=stale-a&tool_name=p1", nil)
	req.RemoteAddr = "127.0.0.1:19500"
	req.Header.Set("Authorization", "Bearer tok")
	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"removed":true`) {
		t.Fatalf("single delete failed: %d %s", resp.Code, resp.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:8766/api/mcp/tool-review?stale=true", nil)
	req.RemoteAddr = "127.0.0.1:19500"
	req.Header.Set("Authorization", "Bearer tok")
	resp = httptest.NewRecorder()
	mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), `"removed":1`) {
		t.Fatalf("stale prune failed: %d %s", resp.Code, resp.Body.String())
	}
	records := store.List()
	if len(records) != 1 || records[0].ServerID != "active" {
		t.Fatalf("unexpected remaining records: %+v", records)
	}
}

func TestTaskWorktreeManagementIsRestrictedToAuthenticatedLoopback(t *testing.T) {
	cfg := testConfig(t)
	cfg.AuthToken = "worktree-fixture-token"
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	mux := http.NewServeMux()
	registerLocalTaskWorktrees(mux, cfg, rt)
	for _, tc := range []struct {
		address, token string
		status         int
	}{{"192.0.2.10:19500", cfg.AuthToken, http.StatusForbidden}, {"127.0.0.1:19500", "", http.StatusUnauthorized}, {"127.0.0.1:19500", cfg.AuthToken, http.StatusOK}} {
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8766/api/v1/task-worktrees?limit=10", nil)
		request.RemoteAddr = tc.address
		if tc.token != "" {
			request.Header.Set("Authorization", "Bearer "+tc.token)
		}
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != tc.status || tc.status == http.StatusOK && !strings.Contains(response.Body.String(), `"tasks":[]`) {
			t.Fatalf("任务看板状态为 %d，期望 %d: %s", response.Code, tc.status, response.Body.String())
		}
	}
}

func TestObservabilityExportsCorrelatedSpansOnlyWhenConfigured(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_COMPRESSION", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_COMPRESSION", "")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if disabled, err := configuredTelemetry(ctx); disabled != nil || err != nil {
		t.Fatalf("没有端点时不应启动导出器: %v, %v", disabled, err)
	}
	received := make(chan string, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" || r.Method != http.MethodPost {
			t.Errorf("意外的 OTLP 请求: %s %s", r.Method, r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("读取 OTLP 请求失败: %v", err)
		}
		select {
		case received <- string(body):
		default:
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	provider, err := configuredTelemetry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Shutdown(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		_, end := requesttrace.StartSpan(r.Context(), "tool.execute")
		defer end()
		w.WriteHeader(http.StatusNoContent)
	})
	obs := NewObservabilityCollector()
	obs.tracer = provider.Tracer("test/http")
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	const traceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	req.Header.Set("traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
	response := httptest.NewRecorder()
	obs.Middleware(mux).ServeHTTP(response, req)
	if header := response.Header().Get("traceparent"); !validTraceparent(header) || !strings.Contains(header, traceID) {
		t.Fatalf("响应未延续上游追踪: %s", header)
	}
	if err := provider.ForceFlush(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-received:
		for _, name := range []string{"http.request", "tool.execute"} {
			if !strings.Contains(body, name) {
				t.Fatalf("导出缺少跨度 %s", name)
			}
		}
	case <-ctx.Done():
		t.Fatal("未收到 OTLP 数据")
	}
}

func TestEmergencyReadOnlyCancelsPendingMCPWrites(t *testing.T) {
	state := &EmergencyReadOnlyState{}
	started := make(chan struct{})
	stopped := make(chan error, 1)
	handler := mcpScopedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Pending") == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		close(started)
		<-r.Context().Done()
		stopped <- r.Context().Err()
	}), false, nil, state)

	const write = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"edit_file"}}`
	const read = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_file"}}`
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(write))
	request.Header.Set("X-Test-Pending", "true")
	go handler.ServeHTTP(httptest.NewRecorder(), request)
	t.Cleanup(func() { state.Set(true) })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("写调用未进入处理器")
	}
	state.Set(true)
	select {
	case err := <-stopped:
		if err == nil {
			t.Fatal("写调用完成时未收到取消")
		}
	case <-time.After(time.Second):
		t.Fatal("急停未取消进行中的写调用")
	}
	for _, tc := range []struct {
		body string
		code int
	}{
		{body: "[" + read + "," + write + "]", code: http.StatusForbidden},
		{body: read, code: http.StatusNoContent},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(tc.body)))
		if rec.Code != tc.code {
			t.Fatalf("急停状态下预期 %d，实际 %d: %s", tc.code, rec.Code, rec.Body.String())
		}
	}
}

func TestPhase12ReadOnlyEndpointVirtualSliceProjectionAndObservability(t *testing.T) {
	cfg := testConfig(t)
	if err := os.WriteFile(filepath.Join(cfg.ACTOVODefaultDir, "keep-me.txt"), []byte("drop-me"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	okMCP := mcpEndpointHandler(mcp.NewServer(rt, cfg), cfg, nil)

	slices := NewVirtualSliceRegistry()
	slices.Set(VirtualSliceConfig{Slug: "docs", ReadOnly: false, AllowedTools: []string{"read_file"}})
	emergencyRO := &EmergencyReadOnlyState{}

	// 1. /mcp/ro blocks non-read-only tools
	roHandler := mcpScopedHandler(okMCP, true, slices, emergencyRO)
	writeReq := httptest.NewRequest(http.MethodPost, "/mcp/ro", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run_command","arguments":{}}}`))
	writeRec := httptest.NewRecorder()
	roHandler.ServeHTTP(writeRec, writeReq)
	if writeRec.Code != http.StatusForbidden || !strings.Contains(writeRec.Body.String(), "READ_ONLY_MODE") {
		t.Fatalf("/mcp/ro should block write tool, got status=%d body=%s", writeRec.Code, writeRec.Body.String())
	}

	// 2. /mcp/s/docs blocks tools outside slice allowlist, allows read_file with _fields projection
	sliceHandler := mcpScopedHandler(okMCP, false, slices, emergencyRO)
	blockedSliceReq := httptest.NewRequest(http.MethodPost, "/mcp/s/docs", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"edit_file","arguments":{}}}`))
	blockedSliceRec := httptest.NewRecorder()
	sliceHandler.ServeHTTP(blockedSliceRec, blockedSliceReq)
	if blockedSliceRec.Code != http.StatusForbidden || !strings.Contains(blockedSliceRec.Body.String(), "SLICE_FORBIDDEN") {
		t.Fatalf("/mcp/s/docs should block edit_file, got status=%d body=%s", blockedSliceRec.Code, blockedSliceRec.Body.String())
	}

	for _, accept := range []string{"application/json", "application/json, text/event-stream"} {
		const body = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"keep-me.txt"%s}}}`
		for _, tc := range []struct {
			fields  string
			content bool
		}{{"", true}, {`,"_fields":["path"]`, false}} {
			projReq := newMCPRequest(http.MethodPost, "/mcp/s/docs", strings.NewReader(fmt.Sprintf(body, tc.fields)))
			projReq.Header.Set("Accept", accept)
			projRec := httptest.NewRecorder()
			sliceHandler.ServeHTTP(projRec, projReq)
			response := projRec.Body.String()
			if projRec.Code != http.StatusOK || strings.Contains(response, "drop-me") != tc.content || !strings.Contains(response, "keep-me.txt") ||
				strings.Contains(response, `"isError":true`) {
				t.Fatalf("_fields projection failed via %s: status=%d body=%s", accept, projRec.Code, response)
			}
			if strings.Contains(accept, "text/event-stream") && !strings.HasPrefix(projRec.Header().Get("Content-Type"), "text/event-stream") {
				t.Fatalf("expected an SSE response, got %s", projRec.Header().Get("Content-Type"))
			}
		}
	}

	// 3. Emergency Read-Only kill switch blocks write tools on /mcp immediately
	adminMux := http.NewServeMux()
	registerLocalUndoAndSafetyRoutes(adminMux, config.Config{AuthToken: "local-read-only-token"}, nil, emergencyRO)
	toggleReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8766/api/v1/runtime/read-only", strings.NewReader(`{"read_only":true}`))
	toggleReq.RemoteAddr = "127.0.0.1:30000"
	unauthed := httptest.NewRecorder()
	adminMux.ServeHTTP(unauthed, toggleReq)
	if unauthed.Code != http.StatusUnauthorized || emergencyRO.Enabled() {
		t.Fatalf("unauthorized read-only toggle changed state: status=%d", unauthed.Code)
	}
	toggleReq.Header.Set("Authorization", "Bearer local-read-only-token")
	toggleRec := httptest.NewRecorder()
	adminMux.ServeHTTP(toggleRec, toggleReq)
	if toggleRec.Code != http.StatusOK || !emergencyRO.Enabled() {
		t.Fatalf("emergency read-only toggle failed: status=%d body=%s", toggleRec.Code, toggleRec.Body.String())
	}

	rwHandler := mcpScopedHandler(okMCP, false, slices, emergencyRO)
	killedReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"edit_file","arguments":{}}}`))
	killedRec := httptest.NewRecorder()
	rwHandler.ServeHTTP(killedRec, killedReq)
	if killedRec.Code != http.StatusForbidden {
		t.Fatalf("emergency read-only did not block edit_file: status=%d", killedRec.Code)
	}

	// 4. Observability middleware propagates traceparent and exposes /api/observability/summary & /metrics
	collector := NewObservabilityCollector()
	obsMux := http.NewServeMux()
	registerObservabilityRoutes(obsMux, config.Config{AuthToken: "metrics-token"}, collector)
	obsMux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		if !validTraceparent(r.Header.Get("traceparent")) {
			t.Error("处理器未收到有效的 traceparent")
		}
		w.WriteHeader(http.StatusOK)
	})
	obsMux.HandleFunc("/protected", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	wrapped := collector.Middleware(obsMux)

	pingRec := httptest.NewRecorder()
	wrapped.ServeHTTP(pingRec, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if !validTraceparent(pingRec.Header().Get("traceparent")) {
		t.Fatalf("expected valid W3C traceparent header, got %q", pingRec.Header().Get("traceparent"))
	}

	protectedRec := httptest.NewRecorder()
	wrapped.ServeHTTP(protectedRec, httptest.NewRequest(http.MethodGet, "/protected", nil))
	if protectedRec.Code != http.StatusUnauthorized {
		t.Fatalf("observability changed the protected route status: %d", protectedRec.Code)
	}

	localProbe := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8766"+path, nil)
		req.RemoteAddr = "127.0.0.1:30000"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		obsMux.ServeHTTP(rec, req)
		return rec
	}
	if rec := localProbe("/metrics", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("诊断接口缺少本机鉴权: %d", rec.Code)
	}
	sumRec := localProbe("/api/observability/summary", "metrics-token")
	var summary map[string]any
	if err := json.Unmarshal(sumRec.Body.Bytes(), &summary); err != nil || summary["total_calls"] == nil {
		t.Fatalf("invalid observability summary: %s", sumRec.Body.String())
	}

	if summary["total_errors"] != float64(1) {
		t.Fatalf("observability did not record the unauthorized response: %s", sumRec.Body.String())
	}

	metricsRec := localProbe("/metrics", "metrics-token")
	if metricsRec.Code != http.StatusOK || !strings.Contains(metricsRec.Body.String(), "actovo_http_requests_total") {
		t.Fatalf("invalid /metrics output: status=%d body=%s", metricsRec.Code, metricsRec.Body.String())
	}
}
