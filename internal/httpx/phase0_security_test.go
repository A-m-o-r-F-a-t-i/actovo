package httpx

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDevelopmentPreviewMCPToolForwardsAndRevokes(t *testing.T) {
	development := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/assets/demo.js" || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("X-HTTP-Method-Override") != "" {
			http.Error(w, "unexpected upstream request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Set-Cookie", "preview-test=upstream")
		_, _ = io.WriteString(w, "dev-server-response")
	}))
	defer development.Close()
	_, portText, err := net.SplitHostPort(development.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(t)
	cfg.OAuthServerURL = "https://preview.example/win"
	cfg.AdminPort = 8766
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	permissions, err := rt.RuntimePermissions(t.Context(), activity.Binding{})
	if err != nil {
		t.Fatal(err)
	}
	policy := permissions["policy"].(permission.Policy)
	if _, err := rt.RuntimePermissionsUpdate(activity.WithLocalManagement(t.Context()), permission.Change{
		Scope: "global", Mode: permission.Full, ConfirmFull: true, ExpectedRevision: policy.Revision,
	}); err != nil {
		t.Fatal(err)
	}
	ctx := activity.WithSource(t.Context(), activity.Source{Principal: "preview-fixture", Namespace: "test"})
	if _, err := rt.Call(ctx, "expose_port", map[string]any{"action": "start", "local_port": cfg.AdminPort}); err == nil {
		t.Fatal("管理端口被错误暴露")
	}
	result, err := rt.Call(ctx, "expose_port", map[string]any{"action": "start", "local_port": port, "ttl_seconds": 120})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(result["preview"])
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		ID        string `json:"id"`
		PublicURL string `json:"public_url"`
	}
	if json.Unmarshal(raw, &info) != nil || info.ID == "" || !strings.HasPrefix(info.PublicURL, cfg.OAuthServerURL+"/preview/") {
		t.Fatalf("预览工具未返回公网地址: %+v", result)
	}
	mux := http.NewServeMux()
	mux.Handle("/preview/", rt.PublicPreviewHandler())
	handler := mountPublicPrefix(cfg, mux)
	request := func(method string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, info.PublicURL+"assets/demo.js", nil)
		req.Header.Set("Authorization", "Bearer fixture")
		req.Header.Set("Cookie", "session=fixture")
		req.Header.Set("X-HTTP-Method-Override", "DELETE")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := request(http.MethodGet); rec.Code != http.StatusOK || rec.Body.String() != "dev-server-response" ||
		rec.Header().Get("Set-Cookie") != "" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("预览没有正确隔离或转发: %d %s", rec.Code, rec.Body.String())
	}
	if rec := request(http.MethodPost); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("预览允许写入: %d", rec.Code)
	}
	if result, err := rt.Call(ctx, "expose_port", map[string]any{"action": "stop", "id": info.ID}); err != nil || result["stopped"] != true {
		t.Fatalf("关闭预览失败: %+v %v", result, err)
	}
	if rec := request(http.MethodGet); rec.Code != http.StatusNotFound {
		t.Fatalf("结束后的预览仍可访问: %d", rec.Code)
	}
}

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
		{"Gemini sandbox", "https://oauth-redirect-sandbox.googleusercontent.com/r/actovo-test", "none"},
		{"Gemini test", "https://oauth-redirect-test.googleusercontent.com/a/actovo-test", "none"},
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

	readCode, err := pairing.Generate("mcp:read", 0)
	if err != nil {
		t.Fatal(err)
	}
	readAuth := cloneValues(authForm)
	readAuth.Set("password", readCode.Code)
	readAuth.Set("scope", "mcp:write")
	readAuthReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(readAuth.Encode()))
	readAuthReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	readAuthRec := httptest.NewRecorder()
	mux.ServeHTTP(readAuthRec, readAuthReq)
	readLocation, err := url.Parse(readAuthRec.Header().Get("Location"))
	if err != nil || readAuthRec.Code != http.StatusFound || readLocation.Query().Get("code") == "" {
		t.Fatalf("只读配对授权失败: %d", readAuthRec.Code)
	}
	readToken := cloneValues(goodTokenForm)
	readToken.Set("code", readLocation.Query().Get("code"))
	readTokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(readToken.Encode()))
	readTokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	readTokenRec := httptest.NewRecorder()
	mux.ServeHTTP(readTokenRec, readTokenReq)
	var readTokenResponse struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Scope   string `json:"scope"`
	}
	if readTokenRec.Code != http.StatusOK || json.Unmarshal(readTokenRec.Body.Bytes(), &readTokenResponse) != nil ||
		readTokenResponse.Access == "" || readTokenResponse.Refresh == "" || readTokenResponse.Scope != "mcp:read" {
		t.Fatalf("只读配对令牌签发失败: %d scope=%q", readTokenRec.Code, readTokenResponse.Scope)
	}
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	protected := mcpEndpointHandler(mcp.NewServer(runtime, cfg), cfg, store)
	for _, tc := range []struct {
		payload string
		status  int
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"ping"}`, http.StatusOK},
		{`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"apply_patch","arguments":{}}}`, http.StatusForbidden},
	} {
		req := newMCPRequest(http.MethodPost, "/mcp", strings.NewReader(tc.payload))
		req.Header.Set("Authorization", "Bearer "+readTokenResponse.Access)
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("只读配对访问状态=%d，期望 %d: %s", rec.Code, tc.status, rec.Body.String())
		}
	}
	refresh := url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {readTokenResponse.Refresh},
		"client_id": {reg.ClientID}, "client_secret": {reg.ClientSecret},
		"scope": {"mcp:write"},
	}
	refreshRequest := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := refreshRequest(refresh); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_scope") {
		t.Fatalf("刷新流程未拒绝扩大权限: %d", rec.Code)
	}
	refresh.Del("scope")
	if rec := refreshRequest(refresh); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"scope":"mcp:read"`) {
		t.Fatalf("拒绝扩大权限后无法按原权限刷新: %d", rec.Code)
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
	cfg.MCPAppsEnabled = true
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

	for _, tc := range []struct {
		label      string
		headerName string
		uri        string
		status     int
	}{
		{"资源 URI 匹配", protocol.ContextUIResourceURI, protocol.ContextUIResourceURI, http.StatusOK},
		{"资源请求不带名称头", "", protocol.ContextUIResourceURI, http.StatusOK},
		{"资源 URI 不匹配", "ui://actovo/other", protocol.ContextUIResourceURI, http.StatusBadRequest},
	} {
		t.Run(tc.label, func(t *testing.T) {
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":%q}}`, tc.uri)
			req := newMCPRequest(http.MethodPost, "/mcp/ro", strings.NewReader(body))
			req.Header.Set("Accept", "application/json")
			req.Header.Set("Mcp-Method", "resources/read")
			if tc.headerName != "" {
				req.Header.Set("Mcp-Name", tc.headerName)
			}
			rec := httptest.NewRecorder()
			mcpScopedHandler(handler, true, nil, nil).ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("读取资源状态码 = %d，预期 %d：%s", rec.Code, tc.status, rec.Body.String())
			}
			if tc.status == http.StatusOK && (!strings.Contains(rec.Body.String(), `"uri":"`+tc.uri+`"`) ||
				!strings.Contains(rec.Body.String(), protocol.MCPAppMIMEType)) {
				t.Fatal("响应缺少 Workspace context 的 HTML 资源")
			}
		})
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

func TestPhase0OAuthScopesHubAndReadOnlyResources(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "phase0-resource-fixture-secret")
	t.Setenv("ACTOVO_TEST_HUB_STDIO", "1")
	cfg := oauthTestConfig(t)
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	if err := rt.EnableManagedMCPToolReview(); err != nil {
		t.Fatal(err)
	}
	permissions, err := rt.RuntimePermissions(t.Context(), activity.Binding{})
	if err != nil {
		t.Fatal(err)
	}
	policy := permissions["policy"].(permission.Policy)
	if _, err := rt.RuntimePermissionsUpdate(activity.WithLocalManagement(t.Context()), permission.Change{
		Scope: "global", Mode: permission.Full, ConfirmFull: true, ExpectedRevision: policy.Revision,
	}); err != nil {
		t.Fatal(err)
	}
	upstreams := []string{"hub-notes", "hub-tasks", "hub-documents"}
	for _, name := range upstreams {
		if _, err := rt.RuntimeMCPManage(t.Context(), map[string]any{
			"action": "add", "name": name, "description": "Hub STDIO fixture", "transport": "stdio", "command": os.Args[0],
			"args": []string{"-test.run=^TestHubStdioFixture$"}, "enabled": true,
			"env_from_env": map[string]any{"ACTOVO_TEST_HUB_STDIO_CHILD": "ACTOVO_TEST_HUB_STDIO"},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.RuntimeMCPManage(t.Context(), map[string]any{"action": "refresh", "name": name}); err != nil {
			t.Fatalf("STDIO 上游 %s 没有成功加载目录: %v", name, err)
		}
		if _, err := rt.Call(t.Context(), "device_mcp_list_tools", map[string]any{"server": name}); err != nil {
			t.Fatalf("STDIO 上游 %s 没有完成工具发现: %v", name, err)
		}
	}
	review := rt.ManagedMCPToolReview()
	records, err := review.Records(t.Context())
	if err != nil || len(records) != len(upstreams) {
		t.Fatalf("缺少 STDIO 定义审核记录: %v %v", records, err)
	}
	for _, record := range records {
		if _, err := review.ApproveDefinition(record.ServerID, record.ToolName, record.LastSeenHash); err != nil {
			t.Fatal(err)
		}
	}
	store := auth.NewOAuthStore()
	mux := http.NewServeMux()
	registerOAuthRoutes(mux, cfg, store)
	base := mcpEndpointHandler(mcp.NewServer(rt, cfg), cfg, store)
	mux.Handle("/mcp", mcpScopedHandler(base, false, nil, nil))
	mux.Handle("/mcp/ro", mcpScopedHandler(base, true, nil, nil))
	mux.Handle(mcp.HubPath, mcpScopedHandler(base, false, nil, nil))
	mux.Handle(mcp.HubDirectPath, mcpScopedHandler(base, false, nil, nil))

	call := func(path, token, payload string) *httptest.ResponseRecorder {
		t.Helper()
		req := newMCPRequest(http.MethodPost, path, strings.NewReader(payload))
		req.Header.Set("Accept", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/mcp/ro", mcp.HubPath, mcp.HubDirectPath} {
		t.Run(path, func(t *testing.T) {
			const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
			failed := call(path, "", ping)
			metadataPath := "/.well-known/oauth-protected-resource" + path
			if failed.Code != http.StatusUnauthorized || !strings.Contains(failed.Header().Get("WWW-Authenticate"), metadataPath) {
				t.Fatalf("专用资源未提供匹配的授权发现: %d", failed.Code)
			}
			meta := httptest.NewRecorder()
			mux.ServeHTTP(meta, httptest.NewRequest(http.MethodGet, metadataPath, nil))
			if meta.Code != http.StatusOK || !strings.Contains(meta.Body.String(), cfg.OAuthServerURL+path) {
				t.Fatalf("受保护资源元数据不匹配: %d", meta.Code)
			}
			tokenResponse := issueOAuthTokenForResourceTest(t, cfg, store, cfg.OAuthServerURL+path)
			var token struct {
				Access string `json:"access_token"`
			}
			if err := json.Unmarshal(tokenResponse.Body.Bytes(), &token); err != nil || token.Access == "" {
				t.Fatal("未生成专用资源令牌")
			}
			if rec := call(path, token.Access, ping); rec.Code != http.StatusOK {
				t.Fatalf("专用令牌无法访问所属端点: %d", rec.Code)
			}
			if rec := call("/mcp", token.Access, ping); rec.Code != http.StatusUnauthorized {
				t.Fatalf("专用令牌能够访问普通 MCP: %d", rec.Code)
			}
			if path == "/mcp/ro" {
				rec := call(path, token.Access, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
				var list struct {
					Result struct{ Tools []mcpsdk.Tool } `json:"result"`
				}
				if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list.Result.Tools) == 0 {
					t.Fatalf("只读工具目录未返回工具: %d %.700s", rec.Code, rec.Body.String())
				}
				for _, tool := range list.Result.Tools {
					if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || !readOnlyToolWhitelist[tool.Name] {
						t.Fatalf("只读工具目录暴露了不允许的工具: %s", tool.Name)
					}
				}
			}
			if path == mcp.HubDirectPath {
				const listPayload = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
				approved := records[0]
				update := func(enabled bool) {
					t.Helper()
					if _, err := review.SetDirect(t.Context(), approved.ServerID, approved.ToolName, approved.LastSeenHash, enabled); err != nil {
						t.Fatal(err)
					}
				}
				alias := approved.DirectName()
				payload := fmt.Sprintf(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, alias)
				if rec := call(path, token.Access, listPayload); strings.Contains(rec.Body.String(), alias) {
					t.Fatal("Direct 提前发布了未映射的工具")
				}
				update(true)
				if rec := call(mcp.HubPath, token.Access, ping); rec.Code != http.StatusUnauthorized {
					t.Fatalf("Direct 令牌能够访问 Catalog: %d", rec.Code)
				}
				list := call(path, token.Access, listPayload)
				if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), alias) ||
					strings.Count(list.Body.String(), "hub_direct_") != 1 || strings.Contains(list.Body.String(), "mcp_hub_call") {
					t.Fatalf("Direct 目录泄漏或遗漏映射: %s", list.Body.String())
				}
				executed := call(path, token.Access, payload)
				var response struct {
					Result struct {
						Meta struct {
							Actovo struct {
								State    string `json:"execution_state"`
								Delivery struct {
									Continuation struct{ Cursor string } `json:"continuation"`
								} `json:"delivery"`
							} `json:"actovo"`
						} `json:"_meta"`
					} `json:"result"`
				}
				if executed.Code != http.StatusOK || executed.Body.Len() > 48<<10 ||
					json.Unmarshal(executed.Body.Bytes(), &response) != nil || response.Result.Meta.Actovo.State != "succeeded" ||
					response.Result.Meta.Actovo.Delivery.Continuation.Cursor == "" {
					t.Fatalf("Direct 调用或分页失败: %d %.700s", executed.Code, executed.Body.String())
				}
				next := fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"continue_tool_result","arguments":{"cursor":%q}}}`,
					response.Result.Meta.Actovo.Delivery.Continuation.Cursor)
				if rec := call(path, token.Access, next); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "诊断") || rec.Body.Len() > 48<<10 {
					t.Fatalf("Direct 续页没有返回上游结果: %d %.700s", rec.Code, rec.Body.String())
				}
				update(false)
				assertUnavailable := func() {
					t.Helper()
					if rec := call(path, token.Access, payload); !strings.Contains(rec.Body.String(), "DIRECT_TOOL_UNAVAILABLE") {
						t.Fatalf("已失效的映射仍可调用: %.700s", rec.Body.String())
					}
				}
				assertUnavailable()
				update(true)
				changed := approved.Definition
				changed.Description += " changed"
				review.ObserveTool(approved.ServerID, changed)
				assertUnavailable()
				return
			}
			if path != mcp.HubPath {
				return
			}
			list := call(path, token.Access, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
			var catalog struct {
				Result struct {
					Tools []struct{ Name string } `json:"tools"`
				} `json:"result"`
			}
			if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &catalog) != nil || len(catalog.Result.Tools) != 4 {
				t.Fatalf("Hub 初始目录未限制为四项: %d %s", list.Code, list.Body.String())
			}
			for _, tool := range catalog.Result.Tools {
				if !mcp.HubCatalogTool(tool.Name) {
					t.Fatalf("Hub 暴露了目录外工具 %s", tool.Name)
				}
			}
			search := call(path, token.Access, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"mcp_hub_search","arguments":{"query":"office"}}}`)
			if search.Code != http.StatusOK || !strings.Contains(search.Body.String(), "actovo_device_mcp") {
				t.Fatalf("Hub 搜索没有进入目录处理器: %d %s", search.Code, search.Body.String())
			}
			for _, name := range upstreams {
				if !strings.Contains(search.Body.String(), name) {
					t.Fatalf("Hub 目录遗漏 STDIO 上游 %s: %s", name, search.Body.String())
				}
			}
			type page struct {
				IsError bool                    `json:"isError"`
				Content []struct{ Text string } `json:"content"`
				Meta    struct {
					Actovo struct {
						Delivery struct {
							Complete     bool                    `json:"complete"`
							Continuation struct{ Cursor string } `json:"continuation"`
						} `json:"delivery"`
					} `json:"actovo"`
				} `json:"_meta"`
			}
			readPage := func(name string, args map[string]any) page {
				t.Helper()
				payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
				if err != nil {
					t.Fatal(err)
				}
				response := call(path, token.Access, string(payload))
				var decoded struct {
					Result *page `json:"result"`
				}
				if response.Code != http.StatusOK || response.Body.Len() > 48<<10 || json.Unmarshal(response.Body.Bytes(), &decoded) != nil || decoded.Result == nil || decoded.Result.IsError {
					t.Fatalf("Hub 返回无效或超出 48 KiB: %d bytes=%d body=%.512s", response.Code, response.Body.Len(), response.Body.String())
				}
				return *decoded.Result
			}
			first := readPage("mcp_hub_call", map[string]any{"server": upstreams[0], "tool": "fixture_read", "arguments": map[string]any{}, "effect": "read", "intent_reason": "读取测试文本"})
			delivery := first.Meta.Actovo.Delivery
			var joined strings.Builder
			for count := 0; !delivery.Complete; count++ {
				if count >= 20 || delivery.Continuation.Cursor == "" {
					t.Fatalf("Hub 没有提供有效续页: %+v content=%v", delivery, first.Content)
				}
				next := readPage("continue_tool_result", map[string]any{"cursor": delivery.Continuation.Cursor})
				if len(next.Content) != 1 {
					t.Fatalf("Hub 续页未返回预期 JSON 片段: %+v", next)
				}
				joined.WriteString(next.Content[0].Text)
				delivery = next.Meta.Actovo.Delivery
			}
			var restored page
			if json.Unmarshal([]byte(joined.String()), &restored) != nil || len(restored.Content) != 1 || restored.Content[0].Text != strings.Repeat("诊断😀", 9000) {
				t.Fatalf("Hub 续页未完整保留 STDIO 文本: bytes=%d", joined.Len())
			}
			blocked := call(path, token.Access, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"test.txt"}}}`)
			if blocked.Code != http.StatusForbidden {
				t.Fatalf("Hub 允许了目录外调用: %d", blocked.Code)
			}
		})
	}
}

func TestHubStdioFixture(t *testing.T) {
	if os.Getenv("ACTOVO_TEST_HUB_STDIO_CHILD") != "1" {
		return
	}
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "hub-fixture", Version: "1.0.0"}, nil)
	server.AddTool(&mcpsdk.Tool{
		Name: "fixture_read", Description: "Read the fixture", InputSchema: map[string]any{"type": "object"},
		Meta:        mcpsdk.Meta{"actovo/tags": []string{"office"}},
		Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		return &mcpsdk.CallToolResult{Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: strings.Repeat("诊断😀", 9000)}}}, nil
	})
	if err := server.Run(t.Context(), &mcpsdk.StdioTransport{}); err != nil {
		t.Fatal(err)
	}
}
