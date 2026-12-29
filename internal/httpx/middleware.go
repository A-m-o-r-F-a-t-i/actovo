package httpx

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/requesttrace"
)

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int
	writeFailed bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status != 0 {
		return
	}
	// Informational headers do not commit the final status.
	if status >= 100 && status < 200 {
		r.ResponseWriter.WriteHeader(status)
		return
	}
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
func (r *statusRecorder) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	// This recorder is a transparent transport wrapper. The downstream handler
	// selects the content type and performs any context-specific encoding.
	// codeql[go/reflected-xss]
	n, err := r.ResponseWriter.Write(data)
	r.bytes += n
	if err != nil {
		r.writeFailed = true
	}
	return n, err
}
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		logPath := r.URL.Path
		if prefix, _, found := strings.Cut(logPath, "/preview/"); found {
			logPath = prefix + "/preview/{id}"
		}
		tracked := r.URL.Path == "/mcp" || r.URL.Path == "/context"
		if tracked {
			candidate := ""
			if values := r.Header.Values(requesttrace.Header); len(values) == 1 {
				candidate = values[0]
			}
			ctx, err := requesttrace.Ensure(r.Context(), candidate)
			if err != nil {
				http.Error(w, "request correlation unavailable", http.StatusInternalServerError)
				return
			}
			r = r.WithContext(ctx)
			w.Header().Set(requesttrace.Header, requesttrace.ID(ctx))
			slog.Info("http request received", "request_id", requesttrace.ID(ctx), "method", r.Method, "path", r.URL.Path)
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		recorder := &statusRecorder{ResponseWriter: w}
		panicked := true
		defer func() {
			status := recorder.status
			if status == 0 && !panicked {
				status = http.StatusOK
			}
			attrs := []any{"method", r.Method, "path", logPath, "status", status, "bytes", recorder.bytes, "duration_ms", time.Since(started).Milliseconds(), "remote", r.RemoteAddr}
			if tracked {
				trace := requesttrace.Read(r.Context())
				attrs = append(attrs, "request_id", trace.RequestID, "call_id", trace.CallID, "stage", trace.Stage,
					"handler_dispatched", trace.HandlerDispatched, "request_cancelled", r.Context().Err() != nil,
					"response_write_failed", recorder.writeFailed, "handler_panicked", panicked)
			}
			// Never log headers, body, panic values, tokens or callback error text.
			slog.Info("http request", attrs...)
		}()
		next.ServeHTTP(recorder, r)
		panicked = false
	})
}

// dnsRebindingProtectionMiddleware 校验 Host、Origin 与 Sec-Fetch-Site 请求头，
// 防范恶意网页通过 DNS Rebinding 访问本机 MCP 端口或管理端口。
func dnsRebindingProtectionMiddleware(cfg config.Config, next http.Handler) http.Handler {
	trustedHosts := buildTrustedHostSet(cfg)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedRequestHost(r.Host, trustedHosts) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || parsed.Host == "" || !isAllowedRequestHost(parsed.Host, trustedHosts) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}
		if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
				http.Error(w, "cross-site request forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func buildTrustedHostSet(cfg config.Config) map[string]struct{} {
	allowed := map[string]struct{}{
		"localhost": {},
		"127.0.0.1": {},
		"::1":       {},
	}
	if cfg.OAuthServerURL != "" {
		if parsed, err := url.Parse(strings.TrimSpace(cfg.OAuthServerURL)); err == nil {
			if h := strings.ToLower(strings.TrimSpace(parsed.Hostname())); h != "" {
				allowed[h] = struct{}{}
			}
		}
	}
	for _, raw := range cfg.TrustedHosts {
		h := strings.ToLower(strings.TrimSpace(raw))
		if hostOnly, _, err := net.SplitHostPort(h); err == nil {
			h = hostOnly
		}
		h = strings.Trim(h, "[]")
		if h != "" {
			allowed[h] = struct{}{}
		}
	}
	return allowed
}

func isAllowedRequestHost(rawHost string, trusted map[string]struct{}) bool {
	rawHost = strings.TrimSpace(rawHost)
	if rawHost == "" {
		return false
	}
	hostname := rawHost
	if hostOnly, _, err := net.SplitHostPort(rawHost); err == nil {
		hostname = hostOnly
	}
	hostname = strings.ToLower(strings.Trim(hostname, "[]"))
	if _, ok := trusted[hostname]; ok {
		return true
	}
	if ip := net.ParseIP(hostname); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}
