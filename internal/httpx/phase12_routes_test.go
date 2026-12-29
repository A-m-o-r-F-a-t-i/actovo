package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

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
	okMCP := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":"ok","extra":"drop-me","meta":"keep-me"}}`))
	})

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

	projReq := httptest.NewRequest(http.MethodPost, "/mcp/s/docs", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_file","arguments":{"_fields":["content","meta"]}}}`))
	projRec := httptest.NewRecorder()
	sliceHandler.ServeHTTP(projRec, projReq)
	if projRec.Code != http.StatusOK || strings.Contains(projRec.Body.String(), "drop-me") || !strings.Contains(projRec.Body.String(), "keep-me") {
		t.Fatalf("_fields projection failed: status=%d body=%s", projRec.Code, projRec.Body.String())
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
