package httpx

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/peer"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/publicartifacts"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/runtimeapi"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/snapshot"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
	"golang.org/x/sync/errgroup"
)

func Serve(ctx context.Context, server *mcp.Server, runtime runtimeapi.Runtime, cfg config.Config) error {
	authRequired := cfg.AuthRequired()
	oauthStore := auth.NewOAuthStore()
	if cfg.OAuthEnabled {
		persistentStore, err := auth.NewPersistentOAuthStore(filepath.Join(cfg.ACTOVOHome, "oauth", "state-v1.json"), oauthSigningKey())
		if err != nil {
			return fmt.Errorf("initialize OAuth token store: %w", err)
		}
		oauthStore = persistentStore
	}
	pairingCodes := auth.NewPairingCodeManager()
	publicMux := http.NewServeMux()
	adminMux := http.NewServeMux()
	interconnect := http.NewServeMux()
	isolateAdminPort := cfg.AdminPort > 0 && cfg.AdminPort != cfg.Port
	managementTarget := publicMux
	if isolateAdminPort {
		managementTarget = adminMux
	}
	if provider, ok := runtime.(interface{ PeerMonitor() *peer.Service }); ok && provider.PeerMonitor() != nil {
		monitor := provider.PeerMonitor()
		monitor.Register(managementTarget)
		monitor.Register(interconnect)
		registerLocalPeerRoutes(managementTarget, monitor, cfg)
	}
	if router, ok := runtime.(interface{ RecallRouter() *recall.Router }); ok {
		authority := router.RecallRouter()
		if authority != nil {
			authority.Register(managementTarget)
			authority.Register(interconnect)
			registerLocalRecallRoutes(managementTarget, authority, cfg)
		}
	}
	if cfg.SettingsFile != "" {
		registerSettingsRoutes(managementTarget, cfg)
	}
	publicArtifactStore := publicartifacts.New(cfg.ACTOVOHome, cfg.OAuthServerURL, cfg.Port)
	if err := publicArtifactStore.EnsureSecret(); err != nil {
		return fmt.Errorf("ensure public artifact secret: %w", err)
	}
	if err := publicArtifactStore.Cleanup(time.Now().UTC()); err != nil {
		return fmt.Errorf("clean public artifacts: %w", err)
	}
	slog.Info("http server configured", "host", cfg.Host, "port", cfg.Port, "admin_port", cfg.AdminPort, "admin_isolated", isolateAdminPort, "auth_required", authRequired, "endpoint", "/mcp")
	healthzHandler := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		writeJSON(w, map[string]any{"ok": true, "version": buildinfo.Version})
	}
	publicMux.HandleFunc("/", statusPageHandler(server, cfg))
	publicMux.HandleFunc("/healthz", healthzHandler)
	publicMux.HandleFunc("/.well-known/mcp.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, serverCard(cfg, r))
	})
	publicMux.HandleFunc("/.well-known/mcp/server-card.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, serverCard(cfg, r))
	})
	publicMux.HandleFunc("/artifacts/public/", func(w http.ResponseWriter, r *http.Request) {
		publicArtifactStore.ServeHTTP(w, r, "/artifacts/public/")
	})
	if provider, ok := runtime.(interface{ PublicPreviewHandler() http.Handler }); ok {
		publicMux.Handle("/preview/", provider.PublicPreviewHandler())
	}
	registerOAuthRoutesWithPairing(publicMux, cfg, oauthStore, pairingCodes)
	emergencyRO := &EmergencyReadOnlyState{}
	if target, ok := runtime.(interface{ SetEmergencyReadOnly(bool) }); ok {
		emergencyRO.onSet = target.SetEmergencyReadOnly
	}
	slices := NewVirtualSliceRegistry()
	observability := NewObservabilityCollector()
	telemetry, err := configuredTelemetry(ctx)
	if err != nil {
		return fmt.Errorf("initialize telemetry exporter: %w", err)
	}
	if telemetry != nil {
		observability.tracer = telemetry.Tracer("actovo/http")
		defer func() {
			shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := telemetry.Shutdown(shutdown); err != nil {
				slog.Warn("关闭诊断导出器失败", "error", err)
			}
		}()
	}
	undoStore := snapshot.NewUndoStore(cfg.ACTOVOHome, snapshot.DefaultUndoHistoryLimit)
	if provider, ok := runtime.(interface{ UndoStore() *snapshot.UndoStore }); ok {
		undoStore = provider.UndoStore()
	}

	baseMCP := mcpEndpointHandler(server, cfg, oauthStore)
	publicMux.HandleFunc("/context", actovoContextHandler(server, cfg, oauthStore))
	publicMux.HandleFunc("/mcp", mcpScopedHandler(baseMCP, false, slices, emergencyRO))
	publicMux.HandleFunc(mcp.HubPath, mcpScopedHandler(baseMCP, false, slices, emergencyRO))
	publicMux.HandleFunc(mcp.HubDirectPath, mcpScopedHandler(baseMCP, false, slices, emergencyRO))
	publicMux.HandleFunc("/mcp/ro", mcpScopedHandler(baseMCP, true, slices, emergencyRO))
	publicMux.HandleFunc("/mcp/s/", mcpScopedHandler(baseMCP, false, slices, emergencyRO))

	registerRuntimeAPI(managementTarget, runtime, cfg, oauthStore)
	if provider, ok := runtime.(taskWorktreeRuntime); ok {
		registerLocalTaskWorktrees(managementTarget, cfg, provider)
	}
	registerLocalOAuthAdminRoutes(managementTarget, cfg, oauthStore, pairingCodes)
	if provider, ok := runtime.(interface {
		ManagedMCPToolReview() *toolmcp.QuarantineStore
	}); ok {
		activeServers := func(ctx context.Context) (map[string]bool, error) {
			result, err := runtime.RuntimeMCPServers(ctx)
			if err != nil {
				return nil, err
			}
			active := map[string]bool{}
			raw, err := json.Marshal(result["servers"])
			if err != nil {
				return active, nil
			}
			var servers []struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &servers) == nil {
				for _, srv := range servers {
					if name := strings.TrimSpace(srv.Name); name != "" {
						active[name] = true
					}
				}
			}
			return active, nil
		}
		registerLocalMCPToolReview(managementTarget, cfg, provider.ManagedMCPToolReview(), activeServers)
	}
	registerLocalUndoAndSafetyRoutes(managementTarget, cfg, undoStore, emergencyRO)
	registerObservabilityRoutes(managementTarget, cfg, observability)
	if isolateAdminPort {
		adminMux.HandleFunc("/healthz", healthzHandler)
	}

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	publicRoutes := mountPublicPrefix(cfg, publicMux)
	httpServer := newHTTPServer(addr, observability.middleware(publicMux, loggingMiddleware(dnsRebindingProtectionMiddleware(cfg, publicRoutes))))

	var adminServer *http.Server
	if isolateAdminPort {
		adminAddr := fmt.Sprintf("127.0.0.1:%d", cfg.AdminPort)
		adminServer = newHTTPServer(adminAddr, observability.middleware(adminMux, loggingMiddleware(dnsRebindingProtectionMiddleware(cfg, adminMux))))
	}
	return serveHTTPServers(ctx, httpServer, adminServer, interconnect, cfg.Interconnect)
}

func serveHTTPServers(ctx context.Context, publicServer, adminServer *http.Server, interconnectHandler http.Handler, settings config.InterconnectSettings) error {
	if adminServer == nil && settings.Address == "" {
		return serveHTTP(ctx, publicServer)
	}
	requests, running := errgroup.WithContext(ctx)
	requests.Go(func() error { return serveHTTP(running, publicServer) })
	if adminServer != nil {
		requests.Go(func() error { return serveHTTP(running, adminServer) })
	}
	if settings.Address != "" {
		certificate, err := tls.LoadX509KeyPair(settings.TLSCertificateFile, settings.TLSKeyFile)
		if err != nil {
			return fmt.Errorf("load interconnect TLS key pair: %w", err)
		}
		listener, err := net.Listen("tcp", settings.Address)
		if err != nil {
			return fmt.Errorf("listen interconnect on %s: %w", settings.Address, err)
		}
		secure := tls.NewListener(listener, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}})
		requests.Go(func() error {
			return serveHTTPListener(running, newHTTPServer(settings.Address, interconnectHandler), secure)
		})
	}
	return requests.Wait()
}

func serveHTTP(ctx context.Context, server *http.Server) error {
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("listen HTTP server on %s: %w", server.Addr, err)
	}
	return serveHTTPListener(ctx, server, listener)
}

func serveHTTPListener(ctx context.Context, server *http.Server, listener net.Listener) error {
	slog.Info("http server listening", "addr", listener.Addr().String())
	if server.BaseContext == nil {
		server.BaseContext = func(net.Listener) context.Context { return ctx }
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return fmt.Errorf("shutdown HTTP server: %w", err)
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}
