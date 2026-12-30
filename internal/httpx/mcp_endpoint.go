package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/httpx/requestmeta"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/requesttrace"
)

func agentDockContextHandler(server *mcp.Server, cfg config.Config, oauthStore *auth.OAuthStore) http.HandlerFunc {
	authorizer := auth.Bearer{Token: cfg.AuthToken}
	authRequired := cfg.AuthRequired()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		requesttrace.Stage(r.Context(), "authentication")
		staticOK := cfg.AuthToken != "" && authorizer.Authorized(r)
		verifyCtx, endVerify := requesttrace.StartSpan(r.Context(), "oauth.verify")
		principal, oauthOK := oauthExecutionPrincipal(r.WithContext(verifyCtx), cfg, oauthStore)
		endVerify()
		if authRequired && !staticOK && !oauthOK {
			server.ObserveClientRequest(clientCredentialDigest(r), false)()
			setBearerChallenge(w, cfg, r, strings.TrimSpace(r.Header.Get("Authorization")) != "")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if staticOK {
			principal = "http:static"
		} else if !oauthOK {
			principal = "http:local"
		}
		if staticOK || oauthOK {
			defer server.ObserveClientRequest(clientCredentialDigest(r), true)()
		}
		sourceCtx := activity.WithSource(r.Context(), activity.Source{Principal: principal, Namespace: "mcp:http"})
		ctx, cancel := context.WithTimeout(sourceCtx, cfg.ContextBudget())
		defer cancel()
		result, err := server.WorkspaceContext(ctx)
		if err != nil {
			trace := requesttrace.Read(ctx)
			failure := map[string]any{"ok": false, "error": err.Error(), "request_id": trace.RequestID, "call_id": trace.CallID, "stage": trace.Stage, "retryable": false}
			var toolErr *app.ToolError
			if errors.As(err, &toolErr) {
				failure["code"], failure["category"], failure["retryable"] = toolErr.Code, toolErr.Category, toolErr.Retryable
			}
			writeJSON(w, failure)
			return
		}
		requesttrace.Stage(ctx, "response_encode")
		writeJSON(w, result)
	}
}
func mcpEndpointHandler(server *mcp.Server, cfg config.Config, oauthStore *auth.OAuthStore) http.HandlerFunc {
	authorizer := auth.Bearer{Token: cfg.AuthToken}
	authRequired := cfg.AuthRequired()
	transport := server.HTTPHandler()
	readOnlyTransport := mcpScopedHandler(transport, true, nil, nil)
	return func(w http.ResponseWriter, r *http.Request) {
		requesttrace.Stage(r.Context(), "authentication")
		staticOK := cfg.AuthToken != "" && authorizer.Authorized(r)
		principal, readOnly, oauthOK := oauthExecutionCredential(r, cfg, oauthStore)
		if authRequired && !staticOK && !oauthOK {
			server.ObserveClientRequest(clientCredentialDigest(r), false)()
			setBearerChallenge(w, cfg, r, strings.TrimSpace(r.Header.Get("Authorization")) != "")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		requesttrace.Stage(r.Context(), "mcp_decode")
		if r.Method == http.MethodPost && !prepareMCPRequestBody(w, r) {
			return
		}
		if staticOK {
			principal = "http:static"
		} else if !oauthOK {
			principal = "http:local"
		}
		if staticOK || oauthOK {
			defer server.ObserveClientRequest(clientCredentialDigest(r), true)()
		}
		sourceCtx := activity.WithSource(r.Context(), activity.Source{Principal: principal, Namespace: "mcp:http"})
		ctx := requestmeta.WithBaseURL(sourceCtx, requestPublicBaseURL(cfg, r))
		requesttrace.Stage(ctx, "mcp_dispatch")
		if oauthOK && readOnly && !staticOK {
			readOnlyTransport(w, r.WithContext(ctx))
			return
		}
		transport.ServeHTTP(w, r.WithContext(ctx))
	}
}

const maxMCPRequestBytes = 1 << 20

func prepareMCPRequestBody(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPRequestBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			http.Error(w, "request body exceeds 1048576 bytes", http.StatusRequestEntityTooLarge)
			return false
		}
		writeJSON(w, map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32700, "message": "Parse error", "data": err.Error()},
		})
		return false
	}
	var payload json.RawMessage
	if err := decodeSingleJSON(bytes.NewReader(body), &payload); err != nil {
		writeJSON(w, map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32700, "message": "Parse error", "data": err.Error()},
		})
		return false
	}
	if err := validateMCPHeaderBodyConsistency(r, payload); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	return true
}

// validateMCPHeaderBodyConsistency 校验 Mcp-Method、Mcp-Name、MCP-Protocol-Version
// 请求头与 JSON-RPC Body 一致，防止反代路由层与后端网关出现鉴权绕过。
func validateMCPHeaderBodyConsistency(r *http.Request, payload json.RawMessage) error {
	headerMethod := strings.TrimSpace(r.Header.Get("Mcp-Method"))
	headerName := strings.TrimSpace(r.Header.Get("Mcp-Name"))
	headerVersion := strings.TrimSpace(r.Header.Get("MCP-Protocol-Version"))
	if headerMethod == "" && headerName == "" && headerVersion == "" {
		return nil
	}
	var envelope struct {
		Method string `json:"method"`
		Params struct {
			Name            string          `json:"name"`
			URI             json.RawMessage `json:"uri"`
			ProtocolVersion string          `json:"protocolVersion"`
		} `json:"params"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return nil
	}
	if headerMethod != "" && envelope.Method != "" && headerMethod != envelope.Method {
		return errors.New("Mcp-Method header does not match JSON-RPC method")
	}
	if headerName != "" {
		if envelope.Method == "resources/read" {
			var uri string
			if err := json.Unmarshal(envelope.Params.URI, &uri); err != nil || uri != headerName {
				return errors.New("Mcp-Name header does not match JSON-RPC params.uri")
			}
		} else if envelope.Params.Name != headerName {
			return errors.New("Mcp-Name header does not match JSON-RPC params.name")
		}
	}
	if headerVersion != "" && envelope.Method == "initialize" && envelope.Params.ProtocolVersion != "" && headerVersion != envelope.Params.ProtocolVersion {
		return errors.New("MCP-Protocol-Version header does not match initialize protocolVersion")
	}
	return nil
}
func requestPublicBaseURL(cfg config.Config, r *http.Request) string {
	configured := strings.TrimRight(strings.TrimSpace(cfg.OAuthServerURL), "/")
	if configured != "" {
		return configured
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return ""
	}
	scheme := "http"
	if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); forwarded != "" {
		parts := strings.Split(forwarded, ",")
		candidate := strings.ToLower(strings.TrimSpace(parts[0]))
		if candidate == "http" || candidate == "https" {
			scheme = candidate
		}
	} else if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + host
}
func serverCard(cfg config.Config, r *http.Request) map[string]any {
	issuer := issuerFor(cfg, r)
	authInfo := map[string]any{"type": "none"}
	if cfg.AuthToken != "" {
		authInfo = map[string]any{"type": "bearer", "scheme": "Bearer", "header": "Authorization"}
	}
	if cfg.OAuthEnabled {
		authInfo = map[string]any{"type": "oauth2", "scheme": "Bearer", "header": "Authorization", "authorizationUrl": issuer + "/oauth/authorize", "tokenUrl": issuer + "/oauth/token"}
	}
	return map[string]any{"name": config.ServerName, "title": "ACTOVO", "version": buildinfo.Version, "description": "Local coding tools MCP server", "transport": map[string]any{"type": "streamable-http", "url": issuer + "/mcp"}, "auth": authInfo}
}
