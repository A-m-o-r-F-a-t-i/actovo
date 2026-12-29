package httpx

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type routeMetric struct {
	calls   atomic.Int64
	errors  atomic.Int64
	totalMs atomic.Int64
	maxMs   atomic.Int64
}

// ObservabilityCollector 采集本机 HTTP/MCP 延迟、错误率、截断与审批计数，并透传 W3C traceparent。
type ObservabilityCollector struct {
	startedAt     time.Time
	mu            sync.RWMutex
	routes        map[string]*routeMetric
	truncations   atomic.Int64
	approvals     atomic.Int64
	tunnelRetries atomic.Int64
	tracer        trace.Tracer
}

func NewObservabilityCollector() *ObservabilityCollector {
	return &ObservabilityCollector{
		startedAt: time.Now().UTC(),
		routes:    map[string]*routeMetric{},
	}
}

func (c *ObservabilityCollector) Middleware(next http.Handler) http.Handler {
	mux, _ := next.(*http.ServeMux)
	return c.middleware(mux, next)
}

func (c *ObservabilityCollector) middleware(mux *http.ServeMux, next http.Handler) http.Handler {
	if c == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var pattern string
		if mux != nil {
			_, pattern = mux.Handler(r)
		}
		traceparent := strings.TrimSpace(r.Header.Get("traceparent"))
		var span trace.Span
		if c.tracer != nil {
			propagator := propagation.TraceContext{}
			ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span = c.tracer.Start(ctx, "http.request",
				trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(attribute.String("http.request.method", r.Method), attribute.String("http.route", normalizeMetricRoute(pattern))))
			r = r.WithContext(ctx)
			propagator.Inject(ctx, propagation.HeaderCarrier(r.Header))
			traceparent = r.Header.Get("traceparent")
			defer span.End()
		} else if !validTraceparent(traceparent) {
			traceparent = generateTraceparent()
		}
		r.Header.Set("traceparent", traceparent)
		w.Header().Set("traceparent", traceparent)
		started := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		c.Record(pattern, rec.status, time.Since(started))
		if span != nil {
			span.SetAttributes(attribute.Int("http.response.status_code", rec.status))
			if rec.status >= 500 {
				span.SetStatus(codes.Error, "HTTP server error")
			}
		}
	})
}

func (c *ObservabilityCollector) Record(path string, status int, dur time.Duration) {
	if c == nil {
		return
	}
	key := normalizeMetricRoute(path)
	c.mu.RLock()
	m, ok := c.routes[key]
	c.mu.RUnlock()
	if !ok {
		c.mu.Lock()
		if m, ok = c.routes[key]; !ok {
			m = &routeMetric{}
			c.routes[key] = m
		}
		c.mu.Unlock()
	}
	m.calls.Add(1)
	if status >= 400 {
		m.errors.Add(1)
	}
	ms := dur.Milliseconds()
	m.totalMs.Add(ms)
	for {
		prev := m.maxMs.Load()
		if ms <= prev || m.maxMs.CompareAndSwap(prev, ms) {
			break
		}
	}
}

func (c *ObservabilityCollector) Summary() map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	routes := map[string]any{}
	var totalCalls, totalErrors int64
	for k, m := range c.routes {
		calls := m.calls.Load()
		errs := m.errors.Load()
		totalMs := m.totalMs.Load()
		avgMs := int64(0)
		if calls > 0 {
			avgMs = totalMs / calls
		}
		totalCalls += calls
		totalErrors += errs
		routes[k] = map[string]any{
			"calls":  calls,
			"errors": errs,
			"avg_ms": avgMs,
			"max_ms": m.maxMs.Load(),
		}
	}
	return map[string]any{
		"uptime_seconds":  int64(time.Since(c.startedAt).Seconds()),
		"total_calls":     totalCalls,
		"total_errors":    totalErrors,
		"truncations":     c.truncations.Load(),
		"approvals_total": c.approvals.Load(),
		"tunnel_retries":  c.tunnelRetries.Load(),
		"routes":          routes,
	}
}

func (c *ObservabilityCollector) PrometheusText() string {
	c.mu.RLock()
	keys := make([]string, 0, len(c.routes))
	for k := range c.routes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# HELP actovo_http_requests_total Total HTTP requests handled by Actovo.\n")
	b.WriteString("# TYPE actovo_http_requests_total counter\n")
	for _, k := range keys {
		m := c.routes[k]
		fmt.Fprintf(&b, "actovo_http_requests_total{route=%q} %d\n", k, m.calls.Load())
	}
	b.WriteString("# HELP actovo_http_errors_total Total HTTP 4xx/5xx responses.\n")
	b.WriteString("# TYPE actovo_http_errors_total counter\n")
	for _, k := range keys {
		m := c.routes[k]
		fmt.Fprintf(&b, "actovo_http_errors_total{route=%q} %d\n", k, m.errors.Load())
	}
	fmt.Fprintf(&b, "actovo_uptime_seconds %d\n", int64(time.Since(c.startedAt).Seconds()))
	c.mu.RUnlock()
	return b.String()
}

func registerObservabilityRoutes(mux *http.ServeMux, cfg config.Config, collector *ObservabilityCollector) {
	if mux == nil || collector == nil {
		return
	}
	mux.HandleFunc("/api/observability/summary", localAdminHandler(cfg, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, collector.Summary())
	}))
	mux.HandleFunc("/metrics", localAdminHandler(cfg, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(collector.PrometheusText()))
	}))
}

func normalizeMetricRoute(path string) string {
	switch {
	case path == "":
		return "unmatched"
	case strings.HasPrefix(path, "/mcp/s/"):
		return "/mcp/s/:slug"
	case strings.HasPrefix(path, "/api/v1/undo/entries/"):
		return "/api/v1/undo/entries/:id"
	default:
		return path
	}
}

func validTraceparent(v string) bool {
	parts := strings.Split(v, "-")
	if len(parts) != 4 || parts[0] != "00" || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return false
	}
	for _, field := range parts[1:] {
		if field != strings.ToLower(field) {
			return false
		}
		if _, err := hex.DecodeString(field); err != nil {
			return false
		}
	}
	return strings.Trim(parts[1], "0") != "" && strings.Trim(parts[2], "0") != ""
}

func generateTraceparent() string {
	var traceID [16]byte
	var spanID [8]byte
	_, _ = rand.Read(traceID[:])
	_, _ = rand.Read(spanID[:])
	return fmt.Sprintf("00-%s-%s-01", hex.EncodeToString(traceID[:]), hex.EncodeToString(spanID[:]))
}
