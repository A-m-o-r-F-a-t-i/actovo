package httpx

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
)

func TestPhase0OAuthClientSecretPostAndRFC7009RevokeAndRFC9207Iss(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_PASSWORD", "")
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "phase0-token-signing-secret-32bytes!!")
	cfg := oauthTestConfig(t)
	cfg.AuthToken = "local-phase0-admin-token"
	store := auth.NewOAuthStore()
	pairing := auth.NewPairingCodeManager()

	mux := http.NewServeMux()
	registerOAuthRoutesWithPairing(mux, cfg, store, pairing)
	adminMux := http.NewServeMux()
	registerLocalOAuthAdminRoutes(adminMux, cfg, store, pairing)
	localRequest := func(method, path string, body io.Reader) *http.Request {
		req := httptest.NewRequest(method, "http://127.0.0.1:8766"+path, body)
		req.RemoteAddr = "127.0.0.1:30000"
		req.Header.Set("Authorization", "Bearer "+cfg.AuthToken)
		return req
	}

	// 1. Root PRM (/.well-known/oauth-protected-resource) matches /mcp PRM
	rootPRM := httptest.NewRecorder()
	mux.ServeHTTP(rootPRM, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil))
	if rootPRM.Code != http.StatusOK || !strings.Contains(rootPRM.Body.String(), `"scopes_supported"`) {
		t.Fatalf("root PRM status=%d body=%s", rootPRM.Code, rootPRM.Body.String())
	}

	// 2. Authorization server metadata advertises CIMD, iss, client_secret_post, revoke
	asMeta := httptest.NewRecorder()
	mux.ServeHTTP(asMeta, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	for _, want := range []string{
		`"client_id_metadata_document_supported":true`,
		`"authorization_response_iss_parameter_supported":true`,
		`"client_secret_post"`,
		`/oauth/revoke"`,
	} {
		if !strings.Contains(asMeta.Body.String(), want) {
			t.Fatalf("oauth metadata missing %s: %s", want, asMeta.Body.String())
		}
	}

	// 覆盖不同回调和客户端认证组合。此处使用协议样本，不连接第三方账户。
	for _, profile := range []struct {
		name, callback, method string
	}{
		{"Claude", "https://claude.ai/api/mcp/auth_callback", "client_secret_post"},
		{"ChatGPT", "https://chatgpt.com/connector_platform_oauth_redirect", "none"},
		{"Gemini", "https://oauth-redirect.googleusercontent.com/r/actovo-test", "none"},
		{"Codex", "http://127.0.0.1:49152/callback", "none"},
	} {
		t.Run(profile.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"client_name": profile.name, "redirect_uris": []string{profile.callback},
				"token_endpoint_auth_method": profile.method, "grant_types": []string{"authorization_code"}, "response_types": []string{"code"},
			})
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(string(body)))
			request.Header.Set("Content-Type", "application/json")
			result := httptest.NewRecorder()
			mux.ServeHTTP(result, request)
			var registered struct {
				ClientID     string `json:"client_id"`
				ClientSecret string `json:"client_secret"`
				Method       string `json:"token_endpoint_auth_method"`
			}
			if result.Code != http.StatusCreated || json.Unmarshal(result.Body.Bytes(), &registered) != nil ||
				registered.ClientID == "" || registered.Method != profile.method ||
				(registered.ClientSecret != "") != (profile.method == "client_secret_post") ||
				!store.ValidateClientRedirect(registered.ClientID, profile.callback) ||
				store.ValidateClientRedirect(registered.ClientID, profile.callback+"-different") {
				t.Fatalf("OAuth 客户端回调或认证方式绑定错误: %d", result.Code)
			}
		})
	}

	// 拒绝未登记的 HTTPS 回调域。
	evilReg := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(`{
		"client_name":"Evil",
		"redirect_uris":["https://evil.invalid/callback"],
		"token_endpoint_auth_method":"none"
	}`))
	evilReg.Header.Set("Content-Type", "application/json")
	evilRec := httptest.NewRecorder()
	mux.ServeHTTP(evilRec, evilReg)
	if evilRec.Code != http.StatusBadRequest {
		t.Fatalf("unknown redirect URI accepted: status=%d body=%s", evilRec.Code, evilRec.Body.String())
	}

	claudeRedirect := "https://claude.ai/api/mcp/auth_callback"
	regReq := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(`{
		"client_name":"Claude Connector",
		"redirect_uris":["`+claudeRedirect+`"],
		"token_endpoint_auth_method":"client_secret_post",
		"grant_types":["authorization_code","refresh_token"],
		"response_types":["code"]
	}`))
	regReq.Header.Set("Content-Type", "application/json")
	regRec := httptest.NewRecorder()
	mux.ServeHTTP(regRec, regReq)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("client_secret_post register status=%d body=%s", regRec.Code, regRec.Body.String())
	}
	var reg struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(regRec.Body.Bytes(), &reg); err != nil || reg.ClientID == "" || reg.ClientSecret == "" {
		t.Fatalf("invalid registration response: %s", regRec.Body.String())
	}

	// 4. Generate one-time pairing code via local admin API
	pairReq := localRequest(http.MethodPost, "/api/oauth/pairing-code", strings.NewReader(`{"scope":"mcp:write"}`))
	pairRec := httptest.NewRecorder()
	adminMux.ServeHTTP(pairRec, pairReq)
	if pairRec.Code != http.StatusOK {
		t.Fatalf("pairing code status=%d body=%s", pairRec.Code, pairRec.Body.String())
	}
	var pairResp struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(pairRec.Body.Bytes(), &pairResp); err != nil || pairResp.Code == "" {
		t.Fatalf("invalid pairing code response: %s", pairRec.Body.String())
	}

	// 5. Authorize with one-time pairing code and verify RFC 9207 iss parameter on 302 Location
	authForm := url.Values{
		"response_type":         {"code"},
		"client_id":             {reg.ClientID},
		"redirect_uri":          {claudeRedirect},
		"code_challenge":        {oauthTestChallenge},
		"code_challenge_method": {"S256"},
		"resource":              {cfg.OAuthServerURL + "/mcp"},
		"state":                 {"claude-state"},
		"password":              {pairResp.Code},
	}
	authReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(authForm.Encode()))
	authReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	authRec := httptest.NewRecorder()
	mux.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusFound {
		t.Fatalf("authorize status=%d body=%s", authRec.Code, authRec.Body.String())
	}
	loc, err := url.Parse(authRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect Location: %v", err)
	}
	if loc.Query().Get("iss") != cfg.OAuthServerURL {
		t.Fatalf("RFC 9207 iss = %q, want %q", loc.Query().Get("iss"), cfg.OAuthServerURL)
	}
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("missing authorization code in %s", loc.String())
	}

	// Reusing the same pairing code must fail
	replayRec := httptest.NewRecorder()
	replayReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(authForm.Encode()))
	replayReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	mux.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusOK || replayRec.Header().Get("Location") != "" {
		t.Fatalf("replayed pairing code was not rejected: status=%d location=%q", replayRec.Code, replayRec.Header().Get("Location"))
	}

	// 6. Token exchange requires valid client_secret
	badTokenForm := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {reg.ClientID},
		"client_secret": {"wrong-secret"},
		"redirect_uri":  {claudeRedirect},
		"code_verifier": {oauthTestVerifier},
		"resource":      {cfg.OAuthServerURL + "/mcp"},
	}
	badTokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(badTokenForm.Encode()))
	badTokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badTokenRec := httptest.NewRecorder()
	mux.ServeHTTP(badTokenRec, badTokenReq)
	if badTokenRec.Code != http.StatusBadRequest {
		t.Fatalf("wrong client_secret status=%d body=%s", badTokenRec.Code, badTokenRec.Body.String())
	}

	goodTokenForm := cloneValues(badTokenForm)
	goodTokenForm.Set("client_secret", reg.ClientSecret)
	goodTokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(goodTokenForm.Encode()))
	goodTokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	goodTokenRec := httptest.NewRecorder()
	mux.ServeHTTP(goodTokenRec, goodTokenReq)
	if goodTokenRec.Code != http.StatusOK {
		t.Fatalf("valid client_secret_post token status=%d body=%s", goodTokenRec.Code, goodTokenRec.Body.String())
	}
	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(goodTokenRec.Body.Bytes(), &tokenResp); err != nil || tokenResp.AccessToken == "" {
		t.Fatalf("invalid token response: %s", goodTokenRec.Body.String())
	}

	// Verify session appears in /api/oauth/sessions
	sessRec := httptest.NewRecorder()
	adminMux.ServeHTTP(sessRec, localRequest(http.MethodGet, "/api/oauth/sessions", nil))
	if sessRec.Code != http.StatusOK || !strings.Contains(sessRec.Body.String(), "Claude Connector") {
		t.Fatalf("sessions list=%d body=%s", sessRec.Code, sessRec.Body.String())
	}
	for _, tc := range []struct {
		header string
		value  string
		status int
	}{
		{"Authorization", "", http.StatusUnauthorized},
		{"X-Forwarded-Host", "public.example", http.StatusForbidden},
	} {
		req := localRequest(http.MethodGet, "/api/oauth/sessions", nil)
		req.Header.Set(tc.header, tc.value)
		rec := httptest.NewRecorder()
		adminMux.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("local OAuth session status=%d, want %d", rec.Code, tc.status)
		}
	}

	// 7. RFC 7009 /oauth/revoke invalidates the token immediately
	revokeForm := url.Values{
		"token":         {tokenResp.AccessToken},
		"client_id":     {reg.ClientID},
		"client_secret": {reg.ClientSecret},
	}
	revokeReq := httptest.NewRequest(http.MethodPost, "/oauth/revoke", strings.NewReader(revokeForm.Encode()))
	revokeReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	revokeRec := httptest.NewRecorder()
	mux.ServeHTTP(revokeRec, revokeReq)
	if revokeRec.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", revokeRec.Code, revokeRec.Body.String())
	}

	checkReq := httptest.NewRequest(http.MethodPost, cfg.OAuthServerURL+"/mcp", nil)
	checkReq.Header.Set("Authorization", "Bearer "+tokenResp.AccessToken)
	if authorizedOAuth(checkReq, cfg, store) {
		t.Fatal("revoked access token was still accepted")
	}
}

func TestPhase0DNSRebindingMiddleware(t *testing.T) {
	cfg := config.Config{
		OAuthServerURL: "https://my-tunnel.example.com",
		TrustedHosts:   []string{"custom.internal"},
	}
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	protected := dnsRebindingProtectionMiddleware(cfg, okHandler)

	cases := []struct {
		name       string
		method     string
		host       string
		origin     string
		fetchSite  string
		wantStatus int
	}{
		{"loopback host", http.MethodPost, "127.0.0.1:8765", "", "", http.StatusOK},
		{"tunnel host", http.MethodPost, "my-tunnel.example.com", "https://my-tunnel.example.com", "same-origin", http.StatusOK},
		{"trusted host", http.MethodGet, "custom.internal:8765", "", "", http.StatusOK},
		{"evil host", http.MethodPost, "evil.attacker.com", "", "", http.StatusForbidden},
		{"evil origin", http.MethodPost, "127.0.0.1:8765", "https://evil.attacker.com", "", http.StatusForbidden},
		{"cross-site POST blocked", http.MethodPost, "127.0.0.1:8765", "", "cross-site", http.StatusForbidden},
		{"cross-site GET allowed", http.MethodGet, "127.0.0.1:8765", "", "cross-site", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/mcp", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.fetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			rec := httptest.NewRecorder()
			protected.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
		})
	}
}

func TestPhase0MCPHeaderBodyConsistencyAndSSENegotiation(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := mcpEndpointHandler(mcp.NewServer(runtime, cfg), cfg, auth.NewOAuthStore())

	// Mismatched Mcp-Method header -> 400
	badMethodReq := newMCPRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	badMethodReq.Header.Set("Mcp-Method", "tools/call")
	badMethodRec := httptest.NewRecorder()
	handler.ServeHTTP(badMethodRec, badMethodReq)
	if badMethodRec.Code != http.StatusBadRequest {
		t.Fatalf("mismatched Mcp-Method status = %d, want 400", badMethodRec.Code)
	}

	// Mismatched Mcp-Name header -> 400
	badNameReq := newMCPRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_file","arguments":{}}}`))
	badNameReq.Header.Set("Mcp-Method", "tools/call")
	badNameReq.Header.Set("Mcp-Name", "run_command")
	badNameRec := httptest.NewRecorder()
	handler.ServeHTTP(badNameRec, badNameReq)
	if badNameRec.Code != http.StatusBadRequest {
		t.Fatalf("mismatched Mcp-Name status = %d, want 400", badNameRec.Code)
	}

	// Accept: text/event-stream negotiates SSE stream
	sseReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	sseReq.Header.Set("Content-Type", "application/json")
	sseReq.Header.Set("Accept", "application/json, text/event-stream")
	sseReq.Header.Set("Mcp-Method", "ping")
	sseRec := httptest.NewRecorder()
	handler.ServeHTTP(sseRec, sseReq)
	if sseRec.Code != http.StatusOK || !strings.Contains(sseRec.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE negotiation status=%d content-type=%q body=%s", sseRec.Code, sseRec.Header().Get("Content-Type"), sseRec.Body.String())
	}

	// Accept: application/json negotiates JSON response
	jsonReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	jsonReq.Header.Set("Content-Type", "application/json")
	jsonReq.Header.Set("Accept", "application/json")
	jsonRec := httptest.NewRecorder()
	handler.ServeHTTP(jsonRec, jsonReq)
	if jsonRec.Code != http.StatusOK || !strings.Contains(jsonRec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("JSON negotiation status=%d content-type=%q body=%s", jsonRec.Code, jsonRec.Header().Get("Content-Type"), jsonRec.Body.String())
	}
}
