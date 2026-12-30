package httpx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	root := t.TempDir()
	cfg := config.Config{AgentDockDefaultDir: root, AgentDockHome: filepath.Join(root, ".actovo")}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	return cfg
}

func newMCPRequest(method, target string, body io.Reader) *http.Request {
	request := httptest.NewRequest(method, target, body)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	return request
}

func TestHTTPServerHasDefensiveConnectionLimits(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	server := newHTTPServer("127.0.0.1:0", handler)
	if server.Addr != "127.0.0.1:0" || server.Handler == nil {
		t.Fatalf("server = %#v", server)
	}
	if server.ReadHeaderTimeout != 10*time.Second || server.ReadTimeout != 15*time.Second || server.IdleTimeout != 60*time.Second {
		t.Fatalf("timeouts = header:%s read:%s idle:%s", server.ReadHeaderTimeout, server.ReadTimeout, server.IdleTimeout)
	}
	if server.MaxHeaderBytes != 1<<20 {
		t.Fatalf("MaxHeaderBytes = %d, want %d", server.MaxHeaderBytes, 1<<20)
	}
}

func TestMCPEndpointNotificationReturnsAcceptedWithEmptyBody(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := mcpEndpointHandler(mcp.NewServer(runtime, cfg), cfg, auth.NewOAuthStore())

	req := newMCPRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusAccepted)
	}
	if body := recorder.Body.String(); body != "" {
		t.Fatalf("body = %q, want empty", body)
	}
}

func TestMCPEndpointRejectsTrailingJSONValue(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := mcpEndpointHandler(mcp.NewServer(runtime, cfg), cfg, auth.NewOAuthStore())
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"} {"jsonrpc":"2.0","id":2,"method":"ping"}`
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, newMCPRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if !strings.Contains(recorder.Body.String(), `"code":-32700`) || !strings.Contains(recorder.Body.String(), "exactly one JSON value") {
		t.Fatalf("response = %s", recorder.Body.String())
	}
}

func TestMCPEndpointRejectsOversizedBody(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := mcpEndpointHandler(mcp.NewServer(runtime, cfg), cfg, auth.NewOAuthStore())
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}` + strings.Repeat(" ", (1<<20)+1)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, newMCPRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d; response=%s", recorder.Code, http.StatusRequestEntityTooLarge, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "request body exceeds 1048576 bytes") {
		t.Fatalf("response = %s", recorder.Body.String())
	}
}

func TestRuntimeAPIRequiresBearerWhenConfigured(t *testing.T) {
	cfg := testConfig(t)
	cfg.AuthToken = "secret-token"
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := runtimeAPIHandler(runtime, cfg, auth.NewOAuthStore())

	req := httptest.NewRequest(http.MethodGet, "/internal/runtime/status", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestRuntimeAPIStatusWithBearer(t *testing.T) {
	cfg := testConfig(t)
	cfg.AuthToken = "secret-token"
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := runtimeAPIHandler(runtime, cfg, auth.NewOAuthStore())

	req := httptest.NewRequest(http.MethodGet, "/internal/runtime/status", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"source":"agentdock-api"`) {
		t.Fatalf("body missing source: %s", body)
	}
	if strings.Contains(body, "secret-token") {
		t.Fatalf("status response leaked token: %s", body)
	}
}

func TestRuntimeAPISkillsNoAuthWhenUnconfigured(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := runtimeAPIHandler(runtime, cfg, auth.NewOAuthStore())

	req := httptest.NewRequest(http.MethodGet, "/internal/runtime/skills", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"skills"`) {
		t.Fatalf("body missing skills: %s", recorder.Body.String())
	}
}

func TestRuntimeAPIRejectsInvalidTaskQuery(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := runtimeAPIHandler(runtime, cfg, auth.NewOAuthStore())
	tests := []struct {
		name string
		url  string
		code string
	}{
		{name: "non-integer limit", url: "/internal/runtime/tasks?limit=many", code: "INVALID_LIMIT"},
		{name: "negative limit", url: "/internal/runtime/tasks?limit=-1", code: "INVALID_LIMIT"},
		{name: "excessive limit", url: "/internal/runtime/tasks?limit=201", code: "INVALID_LIMIT"},
		{name: "invalid status", url: "/internal/runtime/tasks?status=paused", code: "INVALID_STATUS"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.url, nil))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusBadRequest, recorder.Body.String())
			}
			if !strings.Contains(recorder.Body.String(), `"code":"`+test.code+`"`) {
				t.Fatalf("body missing code %s: %s", test.code, recorder.Body.String())
			}
		})
	}
}

func TestRuntimeAPIDeletesOnlySelectedTask(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	createTask := func(title string) string {
		t.Helper()
		created, err := runtime.Call(context.Background(), "task_manage", map[string]any{
			"action":                "create",
			"title":                 title,
			"goal":                  "Verify Runtime API task deletion",
			"steps":                 []map[string]any{{"id": "verify", "title": "Verify deletion"}},
			"completion_conditions": []string{"only the selected task is deleted"},
		})
		if err != nil {
			t.Fatalf("create task: %v", err)
		}
		taskID, _ := created["task_id"].(string)
		if taskID == "" {
			t.Fatalf("created task missing id: %#v", created)
		}
		return taskID
	}
	deletedTaskID := createTask("Delete me")
	keptTaskID := createTask("Keep me")

	handler := runtimeAPIHandler(runtime, cfg, auth.NewOAuthStore())
	if _, err := runtime.RuntimeManagementBatch(context.Background(), "task", app.BatchRequest{IDs: []string{deletedTaskID}, Action: "trash"}); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodDelete, "/internal/runtime/tasks/"+deletedTaskID, nil)
	request.RemoteAddr = "127.0.0.1:12000"
	request.Host = "127.0.0.1"
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var payload struct {
		Action      string `json:"action"`
		TaskID      string `json:"task_id"`
		DeletedTask struct {
			Title string `json:"title"`
		} `json:"deleted_task"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Action != "delete" || payload.TaskID != deletedTaskID || payload.DeletedTask.Title != "Delete me" {
		t.Fatalf("unexpected delete response: %#v", payload)
	}

	deletedRecorder := httptest.NewRecorder()
	handler.ServeHTTP(deletedRecorder, httptest.NewRequest(http.MethodGet, "/internal/runtime/tasks/"+deletedTaskID, nil))
	if deletedRecorder.Code != http.StatusNotFound || !strings.Contains(deletedRecorder.Body.String(), `"code":"TASK_NOT_FOUND"`) {
		t.Fatalf("deleted task lookup status=%d body=%s", deletedRecorder.Code, deletedRecorder.Body.String())
	}
	keptRecorder := httptest.NewRecorder()
	handler.ServeHTTP(keptRecorder, httptest.NewRequest(http.MethodGet, "/internal/runtime/tasks/"+keptTaskID, nil))
	if keptRecorder.Code != http.StatusOK {
		t.Fatalf("kept task lookup status=%d body=%s", keptRecorder.Code, keptRecorder.Body.String())
	}
}

func TestRuntimeAPIUnknownRouteReturnsNotFound(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := runtimeAPIHandler(runtime, cfg, auth.NewOAuthStore())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/internal/runtime/unknown", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"code":"NOT_FOUND"`) {
		t.Fatalf("body missing NOT_FOUND code: %s", recorder.Body.String())
	}
}

func TestRuntimeAPIMethodContract(t *testing.T) {
	cfg := testConfig(t)
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := runtimeAPIHandler(runtime, cfg, auth.NewOAuthStore())
	tests := []struct {
		method string
		path   string
		status int
		allow  string
	}{
		{method: http.MethodGet, path: "/internal/runtime/status", status: http.StatusOK},
		{method: http.MethodPost, path: "/internal/runtime/capabilities", status: http.StatusOK},
		{method: http.MethodPost, path: "/internal/runtime/status", status: http.StatusMethodNotAllowed, allow: "GET"},
		{method: http.MethodPost, path: "/internal/runtime/tasks/tsk_1234567890abcdef", status: http.StatusMethodNotAllowed, allow: "GET, DELETE"},
		{method: http.MethodDelete, path: "/internal/runtime/tasks", status: http.StatusMethodNotAllowed, allow: "GET, POST"},
		{method: http.MethodDelete, path: "/internal/runtime/capabilities", status: http.StatusMethodNotAllowed, allow: "GET, POST"},
	}
	for _, test := range tests {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, nil))
			if recorder.Code != test.status {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, test.status, recorder.Body.String())
			}
			if got := recorder.Header().Get("Allow"); got != test.allow {
				t.Fatalf("Allow = %q, want %q", got, test.allow)
			}
		})
	}
}

func TestAgentDockContextRequiresBearerEvenOnLoopback(t *testing.T) {
	cfg := testConfig(t)
	cfg.Host = "127.0.0.1"
	cfg.AuthToken = "secret-token"
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := agentDockContextHandler(mcp.NewServer(runtime, cfg), cfg, auth.NewOAuthStore())

	req := httptest.NewRequest(http.MethodGet, "/capabilities/context", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
}

func TestAgentDockContextAcceptsBearer(t *testing.T) {
	cfg := testConfig(t)
	cfg.AuthToken = "secret-token"
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := agentDockContextHandler(mcp.NewServer(runtime, cfg), cfg, auth.NewOAuthStore())

	req := httptest.NewRequest(http.MethodGet, "/capabilities/context", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
}

func TestServerURLAloneDoesNotRequireAuthOrDeclareOAuth(t *testing.T) {
	cfg := testConfig(t)
	cfg.OAuthServerURL = "https://agentdock.example.com"
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	handler := mcpEndpointHandler(mcp.NewServer(runtime, cfg), cfg, auth.NewOAuthStore())

	req := newMCPRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusAccepted, recorder.Body.String())
	}

	card := serverCard(cfg, httptest.NewRequest(http.MethodGet, "/.well-known/mcp.json", nil))
	authInfo := card["auth"].(map[string]any)
	if authInfo["type"] != "none" {
		t.Fatalf("auth type = %v, want none", authInfo["type"])
	}
}

func TestServerCardDeclaresOAuthOnlyWhenOAuthEnabled(t *testing.T) {
	cfg := testConfig(t)
	cfg.OAuthEnabled = true
	cfg.OAuthServerURL = "https://agentdock.example.com"
	card := serverCard(cfg, httptest.NewRequest(http.MethodGet, "/.well-known/mcp.json", nil))
	authInfo := card["auth"].(map[string]any)
	if authInfo["type"] != "oauth2" {
		t.Fatalf("auth type = %v, want oauth2", authInfo["type"])
	}
	if authInfo["authorizationUrl"] != "https://agentdock.example.com/oauth/authorize" {
		t.Fatalf("authorizationUrl = %v", authInfo["authorizationUrl"])
	}
	metadata := oauthMetadata(cfg, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	if metadata["issuer"] != "https://agentdock.example.com" {
		t.Fatalf("issuer = %v", metadata["issuer"])
	}
	if metadata["token_endpoint"] != "https://agentdock.example.com/oauth/token" {
		t.Fatalf("token_endpoint = %v", metadata["token_endpoint"])
	}
	if metadata["registration_endpoint"] != "https://agentdock.example.com/register" {
		t.Fatalf("registration_endpoint = %v", metadata["registration_endpoint"])
	}
}

func TestOAuthMetadataUsesPublicPKCEClients(t *testing.T) {
	cfg := testConfig(t)
	cfg.OAuthEnabled = true
	cfg.OAuthServerURL = "https://agentdock.example.com"

	metadata := oauthMetadata(cfg, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
	methods, ok := metadata["token_endpoint_auth_methods_supported"].([]string)
	if !ok || !containsString(methods, "none") || !containsString(methods, "client_secret_post") || !containsString(methods, "private_key_jwt") {
		t.Fatalf("auth methods = %#v, want none, client_secret_post and private_key_jwt", metadata["token_endpoint_auth_methods_supported"])
	}
	if supported, ok := metadata["resource_indicators_supported"].(bool); !ok || !supported {
		t.Fatalf("resource_indicators_supported = %#v", metadata["resource_indicators_supported"])
	}
	grantTypes, ok := metadata["grant_types_supported"].([]string)
	if !ok || !containsString(grantTypes, "authorization_code") || !containsString(grantTypes, "refresh_token") {
		t.Fatalf("grant_types_supported = %#v", metadata["grant_types_supported"])
	}
}

func TestClientAuthenticationFailureReasonRequiresRegisteredPublicClient(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "token-secret")
	redirectURI := "https://client.example/callback"
	store := auth.NewOAuthStore()
	clientID, err := store.RegisterClient(
		"test client",
		[]string{redirectURI},
		[]string{"authorization_code", "refresh_token"},
	)
	if err != nil {
		t.Fatal(err)
	}

	request := func(values url.Values) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return r
	}
	validValues := url.Values{"client_id": {clientID}, "redirect_uri": {redirectURI}}
	if reason := clientAuthenticationFailureReason(request(validValues), "authorization_code", store, config.Config{}); reason != "" {
		t.Fatalf("registered public client rejected: %s", reason)
	}

	withAuthorization := request(validValues)
	withAuthorization.Header.Set("Authorization", "Bearer redacted")
	if reason := clientAuthenticationFailureReason(withAuthorization, "authorization_code", store, config.Config{}); reason != "authorization_header_present" {
		t.Fatalf("authorization header reason = %q", reason)
	}

	withEmptySecretValues := url.Values{"client_id": {clientID}, "redirect_uri": {redirectURI}, "client_secret": {""}}
	if reason := clientAuthenticationFailureReason(request(withEmptySecretValues), "authorization_code", store, config.Config{}); reason != "client_secret_present" {
		t.Fatalf("empty client_secret field reason = %q", reason)
	}

	unknownClientValues := url.Values{"client_id": {"unknown-client"}, "redirect_uri": {redirectURI}}
	if reason := clientAuthenticationFailureReason(request(unknownClientValues), "authorization_code", store, config.Config{}); reason != "client_id_unregistered" {
		t.Fatalf("unknown client reason = %q", reason)
	}

	wrongRedirectValues := url.Values{"client_id": {clientID}, "redirect_uri": {"https://other.example/callback"}}
	if reason := clientAuthenticationFailureReason(request(wrongRedirectValues), "authorization_code", store, config.Config{}); reason != "redirect_uri_mismatch" {
		t.Fatalf("redirect mismatch reason = %q", reason)
	}
}

func TestBearerChallengeReferencesPathSpecificResourceMetadata(t *testing.T) {
	cfg := testConfig(t)
	cfg.OAuthEnabled = true
	cfg.OAuthServerURL = "https://agentdock.example.com"
	recorder := httptest.NewRecorder()
	request := newMCPRequest(http.MethodPost, "/mcp", nil)
	setBearerChallenge(recorder, cfg, request, false)
	want := `Bearer resource_metadata="https://agentdock.example.com/.well-known/oauth-protected-resource/mcp"`
	if got := recorder.Header().Get("WWW-Authenticate"); got != want {
		t.Fatalf("WWW-Authenticate = %q, want %q", got, want)
	}
	recorder = httptest.NewRecorder()
	setBearerChallenge(recorder, cfg, request, true)
	want = `Bearer resource_metadata="https://agentdock.example.com/.well-known/oauth-protected-resource/mcp", error="invalid_token"`
	if got := recorder.Header().Get("WWW-Authenticate"); got != want {
		t.Fatalf("invalid-token WWW-Authenticate = %q, want %q", got, want)
	}
}

func TestFixedWindowLimiterResetsAfterWindow(t *testing.T) {
	limiter := newFixedWindowLimiter(2, time.Minute)
	now := time.Now()
	if !limiter.Allow("client", now) || !limiter.Allow("client", now) {
		t.Fatal("limiter rejected requests within allowance")
	}
	if limiter.Allow("client", now) {
		t.Fatal("limiter accepted request above allowance")
	}
	if !limiter.Allow("client", now.Add(time.Minute)) {
		t.Fatal("limiter did not reset after its window")
	}
}

func TestRegisterOAuthRoutesExposesOnlyCanonicalEndpoints(t *testing.T) {
	cfg := testConfig(t)
	cfg.OAuthEnabled = true
	cfg.OAuthServerURL = "https://agentdock.example.com"
	mux := http.NewServeMux()
	registerOAuthRoutes(mux, cfg, auth.NewOAuthStore())

	canonical := []struct {
		path       string
		wantStatus int
	}{
		{path: "/.well-known/oauth-authorization-server", wantStatus: http.StatusOK},
		{path: "/.well-known/oauth-protected-resource", wantStatus: http.StatusOK},
		{path: "/.well-known/oauth-protected-resource/mcp", wantStatus: http.StatusOK},
		{path: "/register", wantStatus: http.StatusMethodNotAllowed},
		{path: "/oauth/authorize", wantStatus: http.StatusBadRequest},
		{path: "/oauth/token", wantStatus: http.StatusMethodNotAllowed},
	}
	for _, endpoint := range canonical {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, endpoint.path, nil))
		if recorder.Code != endpoint.wantStatus {
			t.Fatalf("canonical endpoint %s status = %d, want %d", endpoint.path, recorder.Code, endpoint.wantStatus)
		}
	}

	for _, oldPath := range []string{
		"/authorize",
		"/token",
		"/.well-known/openid-configuration",
		"/mcp/.well-known/oauth-protected-resource",
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, oldPath, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("old OAuth endpoint %s status = %d, want %d", oldPath, recorder.Code, http.StatusNotFound)
		}
	}
}

func TestOAuthMetadataEndpointsAllowGetAndHead(t *testing.T) {
	cfg := oauthTestConfig(t)
	mux := http.NewServeMux()
	registerOAuthRoutes(mux, cfg, auth.NewOAuthStore())
	for _, path := range []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-protected-resource/mcp",
	} {
		getResponse := httptest.NewRecorder()
		mux.ServeHTTP(getResponse, httptest.NewRequest(http.MethodGet, path, nil))
		if getResponse.Code != http.StatusOK || getResponse.Header().Get("Content-Type") != "application/json" || getResponse.Body.Len() == 0 {
			t.Fatalf("GET %s status=%d Content-Type=%q bodyLen=%d", path, getResponse.Code, getResponse.Header().Get("Content-Type"), getResponse.Body.Len())
		}

		headResponse := httptest.NewRecorder()
		mux.ServeHTTP(headResponse, httptest.NewRequest(http.MethodHead, path, nil))
		if headResponse.Code != http.StatusOK || headResponse.Header().Get("Content-Type") != "application/json" || headResponse.Body.Len() != 0 {
			t.Fatalf("HEAD %s status=%d Content-Type=%q bodyLen=%d", path, headResponse.Code, headResponse.Header().Get("Content-Type"), headResponse.Body.Len())
		}

		postResponse := httptest.NewRecorder()
		mux.ServeHTTP(postResponse, httptest.NewRequest(http.MethodPost, path, nil))
		if postResponse.Code != http.StatusMethodNotAllowed || postResponse.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("POST %s status=%d Allow=%q", path, postResponse.Code, postResponse.Header().Get("Allow"))
		}
	}
}

func TestRegisterOAuthRoutesDoesNothingWhenOAuthDisabled(t *testing.T) {
	cfg := testConfig(t)
	cfg.OAuthServerURL = "https://agentdock.example.com"
	mux := http.NewServeMux()
	registerOAuthRoutes(mux, cfg, auth.NewOAuthStore())

	for _, path := range []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/oauth-protected-resource/mcp",
		"/register",
		"/oauth/authorize",
		"/oauth/token",
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("disabled OAuth endpoint %s status = %d, want %d", path, recorder.Code, http.StatusNotFound)
		}
	}
}

func TestAuthorizedOAuthFalseWhenOAuthDisabled(t *testing.T) {
	cfg := testConfig(t)
	cfg.OAuthServerURL = "https://agentdock.example.com"
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "token-secret")
	req := newMCPRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer disabled-oauth-token")
	if authorizedOAuth(req, cfg, auth.NewOAuthStore()) {
		t.Fatalf("authorizedOAuth() = true when OAuth is disabled")
	}
}

func TestServeHTTPStopsCleanlyWhenContextIsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	server := newHTTPServer("127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	done := make(chan error, 1)
	go func() { done <- serveHTTP(ctx, server) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveHTTP() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serveHTTP did not stop after context cancellation")
	}
}

func TestRequestRemoteIPOnlyTrustsConfiguredProxyChain(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		forwarded  string
		trusted    []string
		want       string
	}{
		{name: "untrusted direct peer ignores spoofed header", remoteAddr: "198.51.100.10:443", forwarded: "203.0.113.99", trusted: []string{"127.0.0.0/8"}, want: "198.51.100.10"},
		{name: "trusted proxy uses nearest untrusted hop", remoteAddr: "127.0.0.1:1234", forwarded: "203.0.113.9, 10.1.2.3", trusted: []string{"127.0.0.0/8", "10.0.0.0/8"}, want: "203.0.113.9"},
		{name: "attacker prefix cannot replace nearest client", remoteAddr: "127.0.0.1:1234", forwarded: "192.0.2.123, 198.51.100.25", trusted: []string{"127.0.0.0/8"}, want: "198.51.100.25"},
		{name: "invalid chain falls back to direct proxy", remoteAddr: "127.0.0.1:1234", forwarded: "bad-value", trusted: []string{"127.0.0.0/8"}, want: "127.0.0.1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://agent.test/oauth/authorize", nil)
			req.RemoteAddr = test.remoteAddr
			req.Header.Set("X-Forwarded-For", test.forwarded)
			if got := requestRemoteIP(req, config.Config{TrustedProxyCIDRs: test.trusted}); got != test.want {
				t.Fatalf("requestRemoteIP() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestPeerAndRecallCredentialsAndRecallRevisions(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()
	cfg.AuthToken = "mcp-secret"
	cfg.SettingsFile = filepath.Join(t.TempDir(), "config.toml")
	cfg.PeerMonitor.Enabled = true
	cfg.PeerMonitor.Credentials = []config.PeerCredential{
		{ID: "remote", TokenFile: "peer.secret", Scopes: []string{wire.ScopeMonitor}},
		{ID: "project", TokenFile: "project.secret", Scopes: []string{wire.ScopeMonitor, wire.ScopeDetail, wire.ScopeInsert}, WorkspaceIDs: []string{"wsp_visible"}},
	}
	cfg.Recall.Mode = "host"
	cfg.Recall.Credentials = []config.RecallCredential{
		{ID: "remote", TokenFile: "recall.secret", Scopes: []string{"read", "write"}},
		{ID: "entries", TokenFile: "entries.secret", Scopes: []string{"read", "write", "maintain", "capture"}, EntryScopes: []string{"project"}, EntryKinds: []string{"markdown"}},
		{ID: "expired", TokenFile: "expired.secret", Scopes: []string{"read"}, ExpiresAt: time.Unix(1, 0).UTC().Format(time.RFC3339)},
	}
	for file, secret := range map[string]string{"peer.secret": "peer-secret", "project.secret": "project-secret", "recall.secret": "recall-secret", "entries.secret": "entries-secret", "expired.secret": "expired-secret"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(cfg.SettingsFile), file), []byte(secret), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	router := runtime.RecallRouter()
	status, err := router.Status(ctx)
	if err != nil || status.ID == "" || status.Epoch != 1 {
		t.Fatalf("authority = %#v, err = %v", status, err)
	}
	mux := http.NewServeMux()
	runtime.PeerMonitor().Register(mux)
	router.Register(mux)
	request := func(method, target, token, body string, epoch string) *httptest.ResponseRecorder {
		t.Helper()
		input := httptest.NewRequest(method, target, strings.NewReader(body))
		input.RemoteAddr = "127.0.0.1:17111"
		input.Header.Set("Authorization", "Bearer "+token)
		input.Header.Set("X-Recall-Authority", status.ID)
		input.Header.Set("X-Recall-Epoch", epoch)
		input.Header.Set("Idempotency-Key", "request-one")
		result := httptest.NewRecorder()
		mux.ServeHTTP(result, input)
		return result
	}
	check := func(code int, result *httptest.ResponseRecorder) {
		t.Helper()
		if result.Code != code {
			t.Fatalf("HTTP status = %d, want %d, body = %s", result.Code, code, result.Body)
		}
	}
	check(http.StatusOK, request(http.MethodGet, "/api/peer/v1/summary", "peer-secret", "", "1"))
	check(http.StatusForbidden, request(http.MethodGet, "/api/peer/v1/conversations/private", "peer-secret", "", "1"))
	check(http.StatusForbidden, request(http.MethodGet, "/api/peer/v1/tasks/tsk_fixture/insertions?conversation_id=conv_fixture&submission_id=fixture", "peer-secret", "", "1"))
	check(http.StatusConflict, request(http.MethodPost, "/api/peer/v1/tasks/tsk_fixture/insertions", "project-secret",
		`{"conversation_id":"conv_fixture","thread_id":"main","submission_id":"fixture","text":"review project","target_device_id":"different-device"}`, "1"))
	check(http.StatusUnauthorized, request(http.MethodGet, "/api/peer/v1/summary", "recall-secret", "", "1"))
	check(http.StatusUnauthorized, request(http.MethodGet, "/api/recall/v1/status", "peer-secret", "", "1"))
	check(http.StatusUnauthorized, request(http.MethodGet, "/api/recall/v1/status", "mcp-secret", "", "1"))
	check(http.StatusConflict, request(http.MethodGet, "/api/recall/v1/status", "recall-secret", "", "2"))
	store, err := taskstate.New(filepath.Join(cfg.AgentDockHome, "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ title, workspace string }{{"Visible first", "wsp_visible"}, {"Visible second", "wsp_visible"}, {"Other project", "wsp_other"}} {
		task, err := store.Create(item.title, "Verify peer project scope", []string{"Task is recorded"}, []taskstate.TaskStepInput{{ID: "check", Title: "Check summary"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.SetWorkspace(task.ID, item.workspace); err != nil {
			t.Fatal(err)
		}
	}
	project := request(http.MethodGet, "/api/peer/v1/summary", "project-secret", "", "1")
	check(http.StatusOK, project)
	var summary wire.Summary
	if err := json.Unmarshal(project.Body.Bytes(), &summary); err != nil || summary.TaskCount != 2 {
		t.Fatalf("project summary = %+v, err = %v", summary, err)
	}
	const tasksPath = "/api/peer/v1/devices/self/tasks"
	pageResponse := request(http.MethodGet, tasksPath+"?limit=1", "project-secret", "", "1")
	check(http.StatusOK, pageResponse)
	var page wire.TaskPage
	if err := json.Unmarshal(pageResponse.Body.Bytes(), &page); err != nil || len(page.Tasks) != 1 || page.Tasks[0].WorkspaceID != "wsp_visible" || page.Tasks[0].PlanTotal != 1 || page.Platform != goruntime.GOOS || page.NextCursor == "" {
		t.Fatalf("project task page = %+v, err = %v", page, err)
	}
	continuation := url.Values{"snapshot": {page.Snapshot}, "cursor": {page.NextCursor}}
	check(http.StatusOK, request(http.MethodGet, tasksPath+"?"+continuation.Encode(), "project-secret", "", "1"))
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfg.SettingsFile), "project.secret"), []byte("rotated-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	check(http.StatusGone, request(http.MethodGet, tasksPath+"?"+continuation.Encode(), "rotated-secret", "", "1"))
	const create = `{"path":"project/notes.md","action":"create","content":"ACTOVO tungsten calibration"}`
	check(http.StatusOK, request(http.MethodPost, "/api/recall/v1/write", "recall-secret", strings.TrimSuffix(create, "}")+`,"preview":true}`, "1"))
	check(http.StatusNotFound, request(http.MethodGet, "/api/recall/v1/entries?path=project%2Fnotes.md", "recall-secret", "", "1"))
	check(http.StatusOK, request(http.MethodPost, "/api/recall/v1/write", "recall-secret", create, "1"))
	retry := request(http.MethodPost, "/api/recall/v1/write", "recall-secret", create, "1")
	check(http.StatusOK, retry)
	var duplicate recall.Response
	if err := json.Unmarshal(retry.Body.Bytes(), &duplicate); err != nil || duplicate.Write == nil || !duplicate.Write.Duplicate || duplicate.StoreRevision != 1 {
		t.Fatalf("retry = %#v, err = %v", duplicate, err)
	}
	found, err := router.Search(ctx, recall.SearchRequest{Query: "tungsten calibration", IncludeSnippet: true})
	if err != nil || len(found.Entries) != 1 || found.Entries[0].Path != "project/notes.md" || found.Entries[0].Snippet == "" {
		t.Fatalf("search = %#v, err = %v", found, err)
	}
	rev := uint64(0)
	if _, err := router.Write(ctx, recall.WriteRequest{Path: "project/notes.md", Action: "append", Content: "next", ExpectedRevision: &rev}, "second"); err != recall.ErrRevisionConflict {
		t.Fatalf("write at wrong revision: %v", err)
	}
	check(http.StatusUnauthorized, request(http.MethodGet, "/api/recall/v1/status", "expired-secret", "", "1"))
	const visible = `{"path":"visible.md","scope":"project","action":"create","content":"shared calibration"}`
	check(http.StatusOK, request(http.MethodPost, "/api/recall/v1/write", "entries-secret", visible, "1"))
	for _, input := range []recall.WriteRequest{
		{Path: "other.card", Kind: "card", Scope: "project", Action: "create", Content: "shared calibration"},
		{Path: "global.md", Scope: "global", Action: "create", Content: "shared calibration"},
	} {
		if _, err := router.Write(ctx, input, ""); err != nil {
			t.Fatal(err)
		}
	}
	check(http.StatusOK, request(http.MethodGet, "/api/recall/v1/entries?path=visible.md", "entries-secret", "", "1"))
	check(http.StatusNotFound, request(http.MethodGet, "/api/recall/v1/entries?path=global.md", "entries-secret", "", "1"))
	check(http.StatusNotFound, request(http.MethodGet, "/api/recall/v1/entries?path=other.card", "entries-secret", "", "1"))
	for _, query := range []string{`{"query":"shared calibration","max_results":1}`, `{"query":"","max_results":1}`} {
		response := request(http.MethodPost, "/api/recall/v1/search", "entries-secret", query, "1")
		check(http.StatusOK, response)
		var filtered recall.Response
		if err := json.Unmarshal(response.Body.Bytes(), &filtered); err != nil || len(filtered.Entries) != 1 || filtered.Entries[0].Path != "visible.md" {
			t.Fatalf("credential must filter before ranking and limiting: %#v, err = %v", filtered, err)
		}
	}
	check(http.StatusForbidden, request(http.MethodPost, "/api/recall/v1/write", "entries-secret", `{"path":"visible.md","scope":"global","action":"replace","preview":true}`, "1"))
	check(http.StatusForbidden, request(http.MethodPost, "/api/recall/v1/write", "entries-secret", `{"path":"global.md","scope":"project","action":"replace","preview":true}`, "1"))
	check(http.StatusForbidden, request(http.MethodPost, "/api/recall/v1/inbox/capture", "entries-secret", `{"draft":{"path":"draft.md","scope":"global"}}`, "1"))
	check(http.StatusOK, request(http.MethodPost, "/api/recall/v1/inbox/capture", "entries-secret", `{"draft":{"path":"draft.md","scope":"project"}}`, "1"))
	check(http.StatusForbidden, request(http.MethodPost, "/api/recall/v1/inbox/review", "entries-secret", `{"action":"list"}`, "1"))
	check(http.StatusForbidden, request(http.MethodPost, "/api/recall/v1/maintain", "entries-secret", `{"action":"snapshot"}`, "1"))
	prior, err := router.Write(ctx, recall.WriteRequest{Path: "visible.md", Scope: "global", Action: "replace", Content: "other scope"}, "")
	if err != nil {
		t.Fatal(err)
	}
	check(http.StatusForbidden, request(http.MethodPost, "/api/recall/v1/write", "entries-secret", visible, "1"))
	history := request(http.MethodPost, "/api/recall/v1/maintain", "entries-secret", `{"action":"versions","path":"visible.md"}`, "1")
	check(http.StatusOK, history)
	var versions recall.Response
	if err := json.Unmarshal(history.Body.Bytes(), &versions); err != nil || len(versions.Versions) != 1 || versions.Versions[0].Scope != "project" {
		t.Fatalf("credential leaked a historical version: %#v, err = %v", versions.Versions, err)
	}
	check(http.StatusNotFound, request(http.MethodPost, "/api/recall/v1/maintain", "entries-secret", fmt.Sprintf(`{"action":"restore","path":"visible.md","revision":%d,"expected_revision":%d}`, prior.StoreRevision, prior.StoreRevision), "1"))
}

func TestLocalPeerTaskDirectoryMergesPagesAndReportsDeniedSource(t *testing.T) {
	cfg := testConfig(t)
	cfg.AuthToken = "local-secret"
	token := filepath.Join(t.TempDir(), "peer.secret")
	if err := os.WriteFile(token, []byte("monitor-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"reader", "other"} {
		if err := os.WriteFile(filepath.Join(filepath.Dir(token), name), []byte(name+"-recall-secret"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	makePeer := func(handler http.HandlerFunc) string {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		return server.URL
	}
	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer monitor-secret" {
			http.Error(w, "Expected monitor credential", http.StatusUnauthorized)
			return
		}
		page := wire.TaskPage{Tasks: []wire.Task{{TaskID: "recent", Title: "Recent", UpdatedAt: time.Unix(3, 0)}}}
		if r.URL.Query().Get("cursor") == "" {
			page.Snapshot, page.NextCursor = "stable", "next"
		} else if r.URL.Query().Get("snapshot") == "stable" {
			page.Tasks = []wire.Task{{TaskID: "old", Title: "Old", UpdatedAt: time.Unix(1, 0)}}
		}
		writeJSON(w, page)
	}))
	t.Cleanup(first.Close)
	firstCertificate := first.Certificate()
	trustFile := filepath.Join(filepath.Dir(token), "peer-trust.pem")
	if err := os.WriteFile(trustFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: firstCertificate.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.Sum256(firstCertificate.Raw)
	second := makePeer(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, wire.TaskPage{Tasks: []wire.Task{{TaskID: "middle", Title: "Middle", UpdatedAt: time.Unix(2, 0)}}})
	})
	denied := makePeer(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	cfg.PeerMonitor.Enabled = true
	cfg.PeerMonitor.Peers = []config.PeerEndpoint{
		{ID: "first", URL: first.URL, TokenFile: token, TrustCertificateFile: trustFile, Fingerprint: hex.EncodeToString(fingerprint[:])},
		{ID: "second", URL: second, TokenFile: token},
		{ID: "denied", URL: denied, TokenFile: token},
	}
	cfg.Recall.Mode = "host"
	cfg.Recall.TaskDirectory = config.RecallTaskDirectorySettings{
		Enabled: true, PageSize: 1, IndexRetentionDays: 7, Sources: []string{"first", "second"},
	}
	cfg.Recall.Credentials = []config.RecallCredential{
		{ID: "reader", TokenFile: filepath.Join(filepath.Dir(token), "reader"), Scopes: []string{recall.ScopeTasksQuery}, TaskSources: []string{"first"}},
		{ID: "other", TokenFile: filepath.Join(filepath.Dir(token), "other"), Scopes: []string{recall.ScopeTasksQuery}, TaskSources: []string{"first", "second"}},
	}
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	mux := http.NewServeMux()
	registerLocalPeerRoutes(mux, runtime.PeerMonitor(), cfg)
	get := func(q, credential string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/v1/peer-tasks?limit=1"+q, nil)
		r.RemoteAddr = "127.0.0.1:10000"
		r.Header.Set("Authorization", "Bearer "+credential)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if got := get("", "monitor-secret"); got.Code != http.StatusUnauthorized {
		t.Fatalf("monitor credential reached the local directory: %d", got.Code)
	}
	deniedRequest := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/v1/peers/denied/tasks", nil)
	deniedRequest.RemoteAddr = "127.0.0.1:10000"
	deniedRequest.Header.Set("Authorization", "Bearer local-secret")
	deniedReply := httptest.NewRecorder()
	mux.ServeHTTP(deniedReply, deniedRequest)
	if deniedReply.Code != http.StatusForbidden || !strings.Contains(deniedReply.Body.String(), "PEER_ACCESS_DENIED") {
		t.Fatalf("peer permission response: HTTP %d, %s", deniedReply.Code, deniedReply.Body)
	}
	var cursor string
	for _, id := range []string{"recent", "middle", "old"} {
		q := ""
		if cursor != "" {
			q = "&cursor=" + cursor
			if got := get(q+"&query=changed", "local-secret"); got.Code != http.StatusBadRequest {
				t.Fatalf("changed filters were accepted: %d", got.Code)
			}
		}
		got := get(q, "local-secret")
		var page wire.DirectoryPage
		if err := json.Unmarshal(got.Body.Bytes(), &page); got.Code != http.StatusOK || err != nil ||
			len(page.Tasks) != 1 || page.Tasks[0].TaskID != id || len(page.Coverage) != 4 || page.Coverage[3].State != "denied" {
			t.Fatalf("page for %s = %#v, HTTP %d, error %v", id, page, got.Code, err)
		}
		cursor = page.NextCursor
	}
	if cursor != "" {
		t.Fatalf("unexpected cursor after all tasks: %s", cursor)
	}

	store, err := taskstate.New(filepath.Join(cfg.AgentDockHome, "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	localIDs := make(map[string]bool)
	for _, title := range []string{"Local one", "Local two"} {
		task, err := store.Create(title, "Check local directory", []string{"Visible locally"},
			[]taskstate.TaskStepInput{{ID: "check", Title: "Read task"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		localIDs[task.ID] = true
	}
	for _, query := range []string{"&source=self&status=active", ""} {
		if query == "" {
			query = "&cursor=" + url.QueryEscape(cursor)
			if got := get(query+"&source=self", "local-secret"); got.Code != http.StatusBadRequest {
				t.Fatalf("continued cursor with source filter: HTTP %d", got.Code)
			}
		}
		got := get(query, "local-secret")
		var page wire.DirectoryPage
		err := json.Unmarshal(got.Body.Bytes(), &page)
		if got.Code != http.StatusOK || err != nil || len(page.Tasks) != 1 || !localIDs[page.Tasks[0].TaskID] ||
			page.Tasks[0].SourceID != "" || len(page.Coverage) != 1 || page.Coverage[0].Platform != goruntime.GOOS {
			t.Fatalf("local-only page = %#v, HTTP %d, error %v", page, got.Code, err)
		}
		delete(localIDs, page.Tasks[0].TaskID)
		cursor = page.NextCursor
	}
	if cursor != "" || len(localIDs) != 0 {
		t.Fatalf("local-only directory did not finish: cursor %q, remaining %v", cursor, localIDs)
	}

	router := runtime.RecallRouter()
	router.Register(mux)
	identity, err := router.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	recallRequest := func(method, path, body, credential string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1/api/recall/v1/"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:10000"
		r.Header.Set("Authorization", "Bearer "+credential)
		r.Header.Set("X-Recall-Authority", identity.ID)
		r.Header.Set("X-Recall-Epoch", "1")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	directory := recallRequest(http.MethodGet, "tasks", "", "reader-recall-secret")
	var response recall.Response
	if err := json.Unmarshal(directory.Body.Bytes(), &response); directory.Code != http.StatusOK || err != nil ||
		response.TaskDirectory == nil || len(response.TaskDirectory.Coverage) != 1 ||
		response.TaskDirectory.Coverage[0].SourceID != "first" || response.TaskDirectory.NextCursor == "" {
		t.Fatalf("scoped directory = %#v, HTTP %d, error %v", response, directory.Code, err)
	}
	continuation := "tasks?cursor=" + response.TaskDirectory.NextCursor
	coverage := "task-queries/" + response.TaskDirectory.QueryRevision + "/coverage"
	if got := recallRequest(http.MethodGet, coverage, "", "other-recall-secret"); got.Code != http.StatusGone {
		t.Fatalf("query coverage crossed Recall credentials: HTTP %d", got.Code)
	}
	if got := recallRequest(http.MethodGet, continuation, "", "other-recall-secret"); got.Code != http.StatusGone {
		t.Fatalf("directory cursor crossed Recall credentials: HTTP %d", got.Code)
	}
	if got := recallRequest(http.MethodGet, continuation, "", "reader-recall-secret"); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Old") {
		t.Fatalf("authorized Recall continuation: HTTP %d, body = %s", got.Code, got.Body)
	}
	report := recallRequest(http.MethodGet, coverage, "", "reader-recall-secret")
	var coverageResponse recall.Response
	if err := json.Unmarshal(report.Body.Bytes(), &coverageResponse); report.Code != http.StatusOK || err != nil ||
		coverageResponse.TaskDirectory == nil || len(coverageResponse.TaskDirectory.Tasks) != 0 ||
		coverageResponse.TaskDirectory.QueryRevision != response.TaskDirectory.QueryRevision ||
		coverageResponse.TaskDirectory.CoverageTotals != (wire.DirectoryCoverageTotals{Requested: 1, Completed: 1}) {
		t.Fatalf("coverage after last page = %#v, HTTP %d, error %v", coverageResponse, report.Code, err)
	}
	if got := recallRequest(http.MethodPost, "task-queries", `{"refresh":true}`, "reader-recall-secret"); got.Code != http.StatusForbidden {
		t.Fatalf("query scope allowed refresh: HTTP %d", got.Code)
	}
	first.Close()
	cached := recallRequest(http.MethodGet, "tasks?query=Recent", "", "reader-recall-secret")
	response = recall.Response{}
	if err := json.Unmarshal(cached.Body.Bytes(), &response); cached.Code != http.StatusOK || err != nil ||
		response.TaskDirectory == nil || len(response.TaskDirectory.Tasks) != 1 ||
		response.TaskDirectory.Tasks[0].Freshness != "cached" || response.TaskDirectory.Coverage[0].FetchedAt.IsZero() ||
		response.TaskDirectory.CoverageTotals != (wire.DirectoryCoverageTotals{Requested: 1, Unavailable: 1, Cached: 1}) {
		t.Fatalf("offline directory = %#v, HTTP %d, error %v", response, cached.Code, err)
	}
}

func TestConfigDocumentRejectsExternalChangesAndPreservesComments(t *testing.T) {
	cfg := testConfig(t)
	cfg.SettingsFile = filepath.Join(t.TempDir(), "config.toml")
	service := config.FileService{Path: cfg.SettingsFile}
	settings := config.DefaultFileSettings()
	const expires = "2030-01-02T03:04:05Z"
	settings.Recall.Credentials = []config.RecallCredential{
		{ID: "project", TokenFile: "project.secret", Scopes: []string{"read"}, EntryScopes: []string{"project"}, EntryKinds: []string{"markdown"}, ExpiresAt: expires},
		{ID: "local-reader", TokenFile: "reader.secret", Scopes: []string{"read"}},
	}
	if _, err := service.Save(context.Background(), settings, 0); err != nil {
		t.Fatal(err)
	}
	doc, err := service.Document()
	if err != nil {
		t.Fatal(err)
	}
	draft := strings.Replace(doc.TOML, "revision = 1", "revision = 1 # revision marker", 1)
	if err := os.WriteFile(service.Path, []byte("# edited externally\n"+doc.TOML), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveDocument(context.Background(), doc.Revision, draft); !errors.Is(err, config.ErrSettingsConflict) {
		t.Fatalf("stale save = %v", err)
	}
	current, err := service.Document()
	if err != nil {
		t.Fatal(err)
	}
	final, err := service.SaveDocument(context.Background(), current.Revision, "# editor note\n"+draft)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(final.TOML, "# editor note") || !strings.Contains(final.TOML, "revision = 2 # revision marker") {
		t.Fatalf("saved document lost comments or version: %s", final.TOML)
	}
	saved, err := service.Load()
	if err != nil || len(saved.Recall.Credentials) != 2 {
		t.Fatalf("saved scoped credentials = %#v, err = %v", saved.Recall.Credentials, err)
	}
	first, second := saved.Recall.Credentials[0], saved.Recall.Credentials[1]
	if first.ExpiresAt != expires || second.ExpiresAt != "" || !slices.Equal(first.EntryScopes, []string{"project"}) || !slices.Equal(first.EntryKinds, []string{"markdown"}) {
		t.Fatalf("TOML changed credential restrictions: %#v %#v", first, second)
	}
}

func TestRecallLocalCredentialsRotateAndRevokeImmediately(t *testing.T) {
	cfg := testConfig(t)
	cfg.Recall.Mode = "host"
	cfg.SettingsFile = filepath.Join(cfg.AgentDockHome, config.ConfigFileName)
	ctx := t.Context()
	settings := config.DefaultFileSettings()
	settings.Runtime.StateRoot, settings.Runtime.WorkspaceRoot = cfg.AgentDockHome, cfg.AgentDockDefaultDir
	settings.Recall.Mode = "host"
	if _, err := (config.FileService{Path: cfg.SettingsFile}).Save(ctx, settings, 0); err != nil {
		t.Fatal(err)
	}
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close()
	status, err := router.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	router.Register(mux)
	access := func(token string) int {
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/recall/v1/status", nil)
		request.RemoteAddr = "127.0.0.1:4000"
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("X-Recall-Authority", status.ID)
		request.Header.Set("X-Recall-Epoch", fmt.Sprint(status.Epoch))
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		return response.Code
	}
	list, err := router.LocalCredentials()
	if err != nil || list.Revision == "" {
		t.Fatalf("read credentials: %+v, %v", list, err)
	}
	created, err := router.ChangeLocalCredential(ctx, recall.CredentialRequest{Action: "create", ExpectedRevision: list.Revision,
		CredentialDescriptor: recall.CredentialDescriptor{ID: "workstation", Scopes: []string{"read"}}})
	if err != nil || created.Token == "" || access(created.Token) != http.StatusOK {
		t.Fatalf("create local Recall credential: %v", err)
	}
	readback, err := router.LocalCredentials()
	if err != nil || readback.Token != "" || len(readback.Recent) != 1 || readback.Recent[0].ID != "workstation" || readback.Recent[0].Status != http.StatusOK {
		t.Fatalf("credential readback or access evidence: %+v, %v", readback.Recent, err)
	}
	rotated, err := router.ChangeLocalCredential(ctx, recall.CredentialRequest{Action: "rotate", ExpectedRevision: created.Revision,
		CredentialDescriptor: recall.CredentialDescriptor{ID: "workstation"}})
	if err != nil || rotated.Token == "" || access(created.Token) != http.StatusUnauthorized || access(rotated.Token) != http.StatusOK {
		t.Fatalf("rotating the credential did not switch access: %v", err)
	}
	if _, err := router.ChangeLocalCredential(ctx, recall.CredentialRequest{Action: "revoke", ExpectedRevision: rotated.Revision,
		CredentialDescriptor: recall.CredentialDescriptor{ID: "workstation"}}); err != nil || access(rotated.Token) != http.StatusUnauthorized {
		t.Fatalf("revoking the credential did not end access: %v", err)
	}
}

func TestRecallLocalDraftSurvivesRestartAndRequiresExplicitSubmission(t *testing.T) {
	cfg := testConfig(t)
	cfg.Recall.Mode = "host"
	ctx := t.Context()
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	request := recall.SaveDraftRequest{Entry: recall.WriteRequest{Path: "offline.md", Content: "consented knowledge"}}
	draft, saveErr := router.SaveLocalDraft(ctx, request)
	if err := errors.Join(saveErr, router.Close()); err != nil {
		t.Fatal(err)
	}
	router, err = recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close()
	if _, err := router.Read(ctx, recall.ReadRequest{Path: request.Entry.Path}); !errors.Is(err, recall.ErrEntryNotFound) {
		t.Fatalf("saving a local draft reached the authority: %v", err)
	}
	saved, err := router.LocalDraft(ctx, draft.ID)
	if err != nil || saved.State != "local_draft" || saved.Entry.Content != request.Entry.Content {
		t.Fatalf("draft after restart: %+v, %v", saved, err)
	}
	request.ID, request.ExpectedRevision = draft.ID, draft.LocalRevision
	unchanged, err := router.SaveLocalDraft(ctx, request)
	if err != nil || unchanged.LocalRevision != draft.LocalRevision {
		t.Fatalf("unchanged save advanced the local revision: %+v, %v", unchanged, err)
	}
	if _, err := router.SubmitLocalDraft(ctx, draft.ID, draft.LocalRevision+1); !errors.Is(err, recall.ErrDraftConflict) {
		t.Fatalf("obsolete local revision: %v", err)
	}
	sent, err := router.SubmitLocalDraft(ctx, draft.ID, draft.LocalRevision)
	if err != nil || sent.State != "submitted" || sent.StoreRevision != 1 || sent.Entry.Content != "" {
		t.Fatalf("submit result: %+v, %v", sent, err)
	}
	repeated, err := router.SubmitLocalDraft(ctx, draft.ID, draft.LocalRevision)
	if err != nil || repeated.StoreRevision != sent.StoreRevision {
		t.Fatalf("submit retry: %+v, %v", repeated, err)
	}
	entry, err := router.Read(ctx, recall.ReadRequest{Path: request.Entry.Path})
	if err != nil || entry.Entry == nil || entry.Entry.Content != request.Entry.Content || entry.StoreRevision != sent.StoreRevision {
		t.Fatalf("authority content: %+v, %v", entry, err)
	}
}

func TestRecallOfflineKnowledgeCopiesAreRedactedAndCredentialBound(t *testing.T) {
	cfg := testConfig(t)
	identity := recall.Authority{ID: "offline-authority", Epoch: 1, DeviceName: "Recall host"}
	entry := recall.Entry{Path: "notes.md", Title: "Notes", Revision: 7, Content: "body", Snippet: "snippet"}
	entry.EntryMetadata.Summary = "summary"
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer recall-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		result := recall.Response{Authority: identity, StoreRevision: 7}
		if r.URL.Path == "/api/recall/v1/search" {
			result.Entries = []recall.Entry{entry}
		} else {
			result.Entry = &entry
		}
		writeJSON(w, result)
	}))
	t.Cleanup(host.Close)
	certificate := host.Certificate().Raw
	fingerprint := sha256.Sum256(certificate)
	root := t.TempDir()
	trustFile, secretFile := filepath.Join(root, "trust.pem"), filepath.Join(root, "secret")
	if err := os.WriteFile(trustFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte("recall-token"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Recall = config.RecallSettings{Mode: "client", AuthorityURL: host.URL, AuthorityID: identity.ID,
		AuthorityEpoch: identity.Epoch, AuthorityFingerprint: hex.EncodeToString(fingerprint[:]),
		AuthorityCertificateFile: trustFile, CredentialFile: secretFile}
	ctx := t.Context()
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close()
	search, read := recall.SearchRequest{Query: "notes"}, recall.ReadRequest{Path: entry.Path}
	if result, err := router.LocalKnowledgeSearch(ctx, search); err != nil || result.Connection != "client" || len(result.Entries) != 1 {
		t.Fatalf("online search: %+v, %v", result, err)
	}
	if result, err := router.LocalKnowledgeRead(ctx, read); err != nil || result.Entry == nil || result.Entry.Content != entry.Content {
		t.Fatalf("online read: %+v, %v", result, err)
	}
	host.Close()
	cached, err := router.LocalKnowledgeSearch(ctx, search)
	if err != nil || cached.Connection != "offline_copy" || cached.CachedAt == nil || len(cached.Entries) != 1 ||
		cached.Entries[0].Revision != entry.Revision || cached.Entries[0].Snippet != "" || cached.Entries[0].Summary != "" {
		t.Fatalf("offline search: %+v, %v", cached, err)
	}
	cached, err = router.LocalKnowledgeRead(ctx, read)
	if err != nil || cached.ID != identity.ID || cached.Entry == nil || cached.Entry.Content != "" || cached.Entry.Title != entry.Title {
		t.Fatalf("offline read: %+v, %v", cached, err)
	}
	if _, err := router.Search(ctx, search); !errors.Is(err, recall.ErrHostUnavailable) {
		t.Fatalf("normal route served an offline copy: %v", err)
	}
	if err := os.WriteFile(secretFile, []byte("rotated-token"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := router.LocalKnowledgeRead(ctx, read); !errors.Is(err, recall.ErrHostUnavailable) {
		t.Fatalf("rotated credential reused offline content: %v", err)
	}
}

func TestRecallHybridSearchIndexesLocallyAndRespectsScope(t *testing.T) {
	t.Run("word vectors", func(t *testing.T) { testRecallHybridSearch(t, false) })
	t.Run("local embeddings API", func(t *testing.T) { testRecallHybridSearch(t, true) })
}

func testRecallHybridSearch(t *testing.T, localAPI bool) {
	cfg := testConfig(t)
	cfg.Recall.Mode = "host"
	var endpoint *httptest.Server
	if localAPI {
		endpoint = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var input struct {
				Model string   `json:"model"`
				Input []string `json:"input"`
			}
			if r.Method != http.MethodPost || r.URL.Path != "/v1/embeddings" ||
				json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != "test-embeddings" {
				http.Error(w, "unexpected embeddings request", http.StatusBadRequest)
				return
			}
			data := make([]map[string]any, 0, len(input.Input))
			for i := len(input.Input) - 1; i >= 0; i-- {
				vector := []int{0, 1}
				if strings.Contains(input.Input[i], "vehicle") || input.Input[i] == "automobile" {
					vector = []int{1, 0}
				}
				data = append(data, map[string]any{"index": i, "embedding": vector})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		}))
		defer endpoint.Close()
		cfg.Recall.EmbeddingURL = endpoint.URL + "/v1/embeddings"
		cfg.Recall.EmbeddingModel = "test-embeddings"
	} else {
		cfg.Recall.EmbeddingModelFile = filepath.Join(t.TempDir(), "vectors.txt")
		model := "3 2\nautomobile 1 0\nvehicle 1 0\norchard 0 1\n"
		if err := os.WriteFile(cfg.Recall.EmbeddingModelFile, []byte(model), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close()
	for _, entry := range []recall.WriteRequest{
		{Path: "manual.md", Scope: "global", Content: "vehicle maintenance"},
		{Path: "private-work.md", Scope: "project", Content: "vehicle selection"},
		{Path: "other.md", Scope: "global", Content: "kiln settings"},
	} {
		entry.Action = "create"
		if _, err := router.Write(ctx, entry, ""); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.After(8 * time.Second)
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := router.LocalStatus(ctx)
		if err != nil || status.Storage == nil || status.Storage.EmbeddingError != "" {
			t.Fatalf("embedding status = %+v, %v", status.Storage, err)
		}
		if pending := status.Storage.EmbeddingPending; pending != nil && *pending == 0 {
			break
		}
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("Recall embedding worker did not index all entries")
		}
	}
	semantic, err := router.Search(ctx, recall.SearchRequest{Query: "automobile", Scope: "global"})
	if err != nil || len(semantic.Entries) != 1 || semantic.Entries[0].Path != "manual.md" || semantic.Entries[0].Revision != 1 {
		t.Fatalf("scoped semantic results: %+v, %v", semantic.Entries, err)
	}
	if endpoint != nil {
		endpoint.Close()
		substring, err := router.Search(ctx, recall.SearchRequest{Query: "mainten", IncludeSnippet: true})
		if err != nil || len(substring.Entries) != 1 || substring.Entries[0].Path != "manual.md" {
			t.Fatalf("substring search with embedding service offline: %+v, %v", substring.Entries, err)
		}
	}
	lexical, err := router.Search(ctx, recall.SearchRequest{Query: "kiln", IncludeSnippet: true})
	if err != nil || len(lexical.Entries) != 1 || !strings.Contains(lexical.Entries[0].Snippet, "kiln") {
		t.Fatalf("lexical results for an out-of-vocabulary query: %+v, %v", lexical.Entries, err)
	}
}

func TestRecallCapacityRejectsGrowthAndAllowsDeletion(t *testing.T) {
	cfg := testConfig(t)
	cfg.Recall.Mode = "host"
	cfg.Recall.Capacity.KindBytes = map[string]int64{"document": 8}
	ctx := t.Context()
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Close() })
	created, err := router.Write(ctx, recall.WriteRequest{
		Path: "notes.md", Kind: "markdown", Action: "create", Content: "测试ab",
	}, "create-at-limit")
	if err != nil {
		t.Fatal(err)
	}
	_, err = router.Write(ctx, recall.WriteRequest{
		Path: "notes.md", Action: "append", Content: "+", ExpectedRevision: &created.StoreRevision,
	}, "")
	if !errors.Is(err, recall.ErrStorageQuota) {
		t.Fatalf("kind quota: %v", err)
	}
	status, err := router.LocalStatus(ctx)
	if err != nil || status.Storage == nil || !status.Storage.NearLimit ||
		status.Storage.Kinds["document"].Bytes != 8 || status.StoreRevision != created.StoreRevision {
		t.Fatalf("storage status: %+v, %v", status, err)
	}
	if err := router.Close(); err != nil {
		t.Fatal(err)
	}

	cfg.Recall.Capacity.MaxStorageBytes = 1
	capped, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer capped.Close()
	_, err = capped.Write(ctx, recall.WriteRequest{
		Path: "card.md", Kind: "card", Action: "create", Content: "New card",
	}, "")
	if !errors.Is(err, recall.ErrStorageQuota) {
		t.Fatalf("total quota: %v", err)
	}
	if _, err := capped.Write(ctx, recall.WriteRequest{
		Path: "notes.md", Action: "delete", ExpectedRevision: &created.StoreRevision,
	}, ""); err != nil {
		t.Fatalf("delete at capacity: %v", err)
	}
}

func TestRecallSchedulesSnapshotSeparatelyFromManualSnapshots(t *testing.T) {
	cfg := testConfig(t)
	cfg.Recall.Mode = "host"
	ctx := t.Context()
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	written, writeErr := router.Write(ctx, recall.WriteRequest{Path: "scheduled.md", Action: "create", Content: "Scheduled content"}, "")
	mux := http.NewServeMux()
	registerLocalRecallRoutes(mux, router, cfg)
	request := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/v1/recall/maintain", strings.NewReader(`{"action":"snapshot"}`))
	request.RemoteAddr = "127.0.0.1:49301"
	request.Header.Set("Content-Type", "application/json")
	writer := httptest.NewRecorder()
	mux.ServeHTTP(writer, request)
	var manual recall.Response
	decodeErr := json.Unmarshal(writer.Body.Bytes(), &manual)
	if err := errors.Join(writeErr, decodeErr, router.Close()); err != nil {
		t.Fatal(err)
	}
	if writer.Code != http.StatusOK || manual.Snapshot == nil || manual.StoreRevision != written.StoreRevision {
		t.Fatalf("local snapshot: %d %s", writer.Code, writer.Body.String())
	}

	backupKey, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	backupDestination := t.TempDir()
	cfg.Recall.Snapshots = config.RecallSnapshotSettings{IntervalHours: 24, Keep: 1,
		BackupDirectory: backupDestination, BackupRecipient: backupKey.Recipient().String()}
	router, err = recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Close() })
	base := filepath.Join(cfg.AgentDockHome, "recall", "snapshots")
	deadline := time.Now().Add(10 * time.Second)
	var manifest []byte
	for len(manifest) == 0 && time.Now().Before(deadline) {
		entries, _ := os.ReadDir(filepath.Join(base, "scheduled"))
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
				manifest, err = os.ReadFile(filepath.Join(base, "scheduled", entry.Name(), "manifest.json"))
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if len(manifest) == 0 {
			time.Sleep(20 * time.Millisecond)
		}
	}
	var actual recall.Snapshot
	if err := json.Unmarshal(manifest, &actual); err != nil {
		t.Fatalf("scheduled snapshot manifest: %v", err)
	}
	if actual.SchemaVersion != 1 || actual.StoreRevision != written.StoreRevision || actual.Authority != written.Authority || actual.ID == manual.Snapshot.ID {
		t.Fatalf("unexpected scheduled snapshot: %+v", actual)
	}
	if _, err := os.Stat(filepath.Join(base, manual.Snapshot.ID, "manifest.json")); err != nil {
		t.Fatalf("manual snapshot: %v", err)
	}
	status, err := router.LocalStatus(ctx)
	if err != nil || status.Storage == nil || status.Storage.LastSnapshot == nil || status.Storage.LastSnapshot.ID != actual.ID {
		t.Fatalf("latest local snapshot: %+v, %v", status, err)
	}
	archive := filepath.Join(backupDestination, "actovo-recall-"+actual.ID+".tar.age")
	var digest []byte
	for time.Now().Before(deadline) {
		digest, err = os.ReadFile(archive + ".manifest-sha256")
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if want := sha256.Sum256(manifest); err != nil || strings.TrimSpace(string(digest)) != hex.EncodeToString(want[:]) {
		t.Fatalf("encrypted backup manifest receipt: %q, %v", digest, err)
	}
	identity := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(identity, []byte(backupKey.String()), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := recall.RestoreBackup(ctx, t.TempDir(), archive, recall.BackupRestoreOptions{
		ImportOptions: recall.ImportOptions{ManifestDigest: strings.TrimSpace(string(digest))}, IdentityFile: identity, Preview: true})
	if err != nil || preview != actual {
		t.Fatalf("scheduled backup preview: %+v, %v", preview, err)
	}
}

func TestRecallMaintainsHistoryAndPrivateCiphertext(t *testing.T) {
	cfg := testConfig(t)
	cfg.Recall.Mode = "host"
	cfg.Recall.PrivateKeyFile = filepath.Join(t.TempDir(), "notes.key")
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.Recall.PrivateKeyFile, []byte(identity.String()), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Close() })
	first, err := router.Write(ctx, recall.WriteRequest{Path: "m.md", Action: "create", Content: "First revision"}, "one")
	if err != nil {
		t.Fatal(err)
	}
	second, err := router.Write(ctx, recall.WriteRequest{Path: "m.md", Action: "replace", Content: "Second revision", ExpectedRevision: &first.StoreRevision}, "two")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := router.Maintain(ctx, recall.MaintenanceRequest{Path: "m.md", Action: "restore", Revision: first.StoreRevision, ExpectedRevision: &second.StoreRevision}, "three")
	if err != nil || restored.StoreRevision != 3 {
		t.Fatalf("result = %#v, err = %v", restored, err)
	}
	history, err := router.Maintain(ctx, recall.MaintenanceRequest{Path: "m.md", Action: "versions"}, "")
	if err != nil || len(history.Versions) != 3 {
		t.Fatalf("history = %#v, err = %v", history, err)
	}
	if _, err := router.Maintain(ctx, recall.MaintenanceRequest{Action: "reindex"}, ""); err != nil {
		t.Fatal(err)
	}
	found, err := router.Search(ctx, recall.SearchRequest{Query: "First"})
	if err != nil || len(found.Entries) != 1 {
		t.Fatalf("search = %#v, err = %v", found, err)
	}
	zero := uint64(0)
	const plaintext = "this private message stays encrypted"
	written, err := router.PrivateNote(ctx, recall.PrivateRequest{Action: "write", Path: "notes/one", Title: "Confidential", Content: plaintext, ExpectedRevision: &zero})
	if err != nil || written.Private == nil || written.Private.Note == nil {
		t.Fatalf("write = %#v, err = %v", written, err)
	}
	read, err := router.PrivateNote(ctx, recall.PrivateRequest{Action: "read", Path: "notes/one"})
	if err != nil || read.Private == nil || read.Private.Content != plaintext {
		t.Fatalf("read = %#v, err = %v", read, err)
	}
	entries, err := router.PrivateNote(ctx, recall.PrivateRequest{Action: "search", Query: "notes/"})
	if err != nil || len(entries.Private.Entries) != 1 || entries.Private.Content != "" || entries.Private.Title != "" {
		t.Fatalf("private search = %#v, err = %v", entries, err)
	}
	snapshot, err := router.Maintain(ctx, recall.MaintenanceRequest{Action: "snapshot"}, "")
	if err != nil || snapshot.Snapshot == nil {
		t.Fatalf("snapshot = %#v, err = %v", snapshot, err)
	}
	raw, err := os.ReadFile(filepath.Join(cfg.AgentDockHome, "recall", "snapshots", snapshot.Snapshot.ID, "private-notes", written.Private.Note.ID+"-4.age"))
	if err != nil || strings.Contains(string(raw), plaintext) || strings.Contains(string(raw), "Confidential") || !strings.HasPrefix(string(raw), "age-encryption.org/v1") {
		t.Fatalf("snapshot note ciphertext invalid, err = %v", err)
	}
	backupKey, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	backupIdentity := filepath.Join(t.TempDir(), "backup.key")
	if err := os.WriteFile(backupIdentity, []byte(backupKey.String()), 0600); err != nil {
		t.Fatal(err)
	}
	backupAction, err := router.LocalHostAction(ctx, recall.HostActionRequest{Action: "backup", Path: t.TempDir(), Recipient: backupKey.Recipient().String()})
	if err != nil || backupAction.Backup == nil {
		t.Fatalf("local backup: %+v, %v", backupAction, err)
	}
	backup := *backupAction.Backup
	if status, err := router.LocalStatus(ctx); err != nil || status.Storage == nil || status.Storage.LastBackup == nil || status.Storage.LastBackup.ID != backup.ID {
		t.Fatalf("local backup status: %+v, %v", status, err)
	}
	if staged, err := os.ReadDir(filepath.Join(cfg.AgentDockHome, "recall", "exports")); err != nil || len(staged) != 0 {
		t.Fatalf("backup left staging data: %v, %v", staged, err)
	}
	ciphertext, err := os.ReadFile(backup.Path)
	if err != nil || !strings.HasPrefix(string(ciphertext), "age-encryption.org/v1") || strings.Contains(string(ciphertext), "First revision") {
		t.Fatalf("backup did not encrypt public Recall content: %v", err)
	}
	backupDestination := t.TempDir()
	backupConfig := cfg
	backupConfig.AgentDockHome, backupConfig.Recall.Mode = backupDestination, "disabled"
	backupRouter, err := recall.NewRouter(ctx, backupConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backupRouter.Close() })
	backupOptions := recall.HostActionRequest{Action: "restore-backup", Path: backup.Path,
		ManifestDigest: backup.ManifestDigest, IdentityFile: backupIdentity, Preview: true}
	preview, err := backupRouter.LocalHostAction(ctx, backupOptions)
	if err != nil || preview.Snapshot == nil || preview.Snapshot.Authority != backup.Authority || preview.Snapshot.StoreRevision != backup.StoreRevision {
		t.Fatalf("backup preview = %+v, err = %v", preview, err)
	}
	if _, err := os.Stat(filepath.Join(backupDestination, "recall")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview changed the destination: %v", err)
	}
	oversizedIdentity := filepath.Join(t.TempDir(), "oversized.key")
	if err := os.WriteFile(oversizedIdentity, []byte(backupKey.String()+strings.Repeat(" ", 1024)), 0600); err != nil {
		t.Fatal(err)
	}
	invalidPreview := backupOptions
	invalidPreview.IdentityFile = oversizedIdentity
	if _, err := backupRouter.LocalHostAction(ctx, invalidPreview); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("preview did not reject oversized backup identity: %v", err)
	}
	backupOptions.Preview = false
	backupOptions.ManifestDigest = "unexpected"
	if _, err := backupRouter.LocalHostAction(ctx, backupOptions); !errors.Is(err, recall.ErrHostActionInvalid) {
		t.Fatal("restore accepted the wrong backup digest")
	}
	backupOptions.ManifestDigest = backup.ManifestDigest
	recoveredBackup, err := backupRouter.LocalHostAction(ctx, backupOptions)
	if err != nil || recoveredBackup.Snapshot == nil || recoveredBackup.Snapshot.Authority.ID != backup.Authority.ID || recoveredBackup.Snapshot.Epoch != backup.Epoch+1 {
		t.Fatalf("backup restore = %+v, err = %v", recoveredBackup, err)
	}
	freeze := recall.HostActionRequest{Action: "freeze", AuthorityID: backup.Authority.ID, AuthorityEpoch: backup.Epoch}
	frozen, err := router.LocalHostAction(ctx, freeze)
	if err != nil || frozen.Transfer == nil || frozen.Transfer.StoreRevision != 4 {
		t.Fatalf("transfer = %+v, err = %v", frozen, err)
	}
	transfer := frozen.Transfer
	if repeated, err := router.LocalHostAction(ctx, freeze); err != nil || repeated.Transfer == nil || repeated.Transfer.ID != transfer.ID {
		t.Fatalf("repeated freeze = %+v, err = %v", repeated, err)
	}
	if status, err := router.Status(ctx); err != nil || !status.Frozen {
		t.Fatalf("host did not expose persisted freeze: %+v %v", status, err)
	}
	late := recall.WriteRequest{Path: "late.md", Action: "create", Content: "archive cannot diverge"}
	if _, err := router.Write(ctx, late, "late"); !errors.Is(err, recall.ErrAuthorityFrozen) {
		t.Fatalf("write to frozen authority = %v", err)
	}
	if _, err := router.Inbox(ctx, recall.CaptureRequest{Action: "submit", Draft: &late}, "late"); !errors.Is(err, recall.ErrAuthorityFrozen) {
		t.Fatalf("capture to frozen authority = %v", err)
	}
	if _, err := router.PrivateNote(ctx, recall.PrivateRequest{Action: "write", Path: "notes/late"}); !errors.Is(err, recall.ErrAuthorityFrozen) {
		t.Fatalf("private write to frozen authority = %v", err)
	}
	if existing, err := router.Read(ctx, recall.ReadRequest{Path: "m.md"}); err != nil || existing.Entry.Content != "First revision" {
		t.Fatalf("archive read = %+v, err = %v", existing, err)
	}
	path := frozen.SnapshotPath
	destination := t.TempDir()
	if _, err := recall.ImportSnapshot(ctx, destination, path, recall.ImportOptions{ManifestDigest: "unexpected"}); err == nil {
		t.Fatal("changed manifest identity was accepted")
	}
	if _, err := recall.ImportSnapshot(ctx, destination, path, recall.ImportOptions{ManifestDigest: transfer.ManifestDigest}); !errors.Is(err, recall.ErrPrivateKeyUnavailable) {
		t.Fatalf("import with missing private key = %v", err)
	}
	options := recall.ImportOptions{ManifestDigest: transfer.ManifestDigest, PrivateKeyFile: cfg.Recall.PrivateKeyFile}
	imported, err := recall.ImportSnapshot(ctx, destination, path, options)
	if err != nil || imported.Authority.ID != transfer.Authority.ID || imported.Epoch != transfer.Epoch+1 || imported.StoreRevision != transfer.StoreRevision {
		t.Fatalf("imported = %+v, err = %v", imported, err)
	}
	if _, err := recall.ImportSnapshot(ctx, destination, path, options); err == nil {
		t.Fatal("an existing authority was overwritten")
	}
	newConfig := cfg
	newConfig.AgentDockHome = destination
	newRouter, err := recall.NewRouter(ctx, newConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = newRouter.Close() })
	if found, err := newRouter.Search(ctx, recall.SearchRequest{Query: "First"}); err != nil || found.Frozen || len(found.Entries) != 1 || found.Epoch != imported.Epoch {
		t.Fatalf("new authority search = %+v, err = %v", found, err)
	}
	if read, err := newRouter.PrivateNote(ctx, recall.PrivateRequest{Action: "read", Path: "notes/one"}); err != nil || read.Private.Content != plaintext {
		t.Fatalf("new authority private read failed: %v", err)
	}
	if written, err := newRouter.Write(ctx, late, "late"); err != nil || written.StoreRevision != 5 {
		t.Fatalf("new authority write = %+v, err = %v", written, err)
	}
	options.Recovery = true
	if recovered, err := recall.ImportSnapshot(ctx, t.TempDir(), path, options); err != nil || recovered.Authority.ID == transfer.Authority.ID {
		t.Fatalf("recovered = %+v, err = %v", recovered, err)
	}
}

func TestRecallInboxRequiresExplicitReview(t *testing.T) {
	cfg := testConfig(t)
	cfg.Recall.Mode = "host"
	ctx := context.Background()
	router, err := recall.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = router.Close() })
	proposal := recall.CaptureRequest{Action: "submit", Draft: &recall.WriteRequest{Path: "inbox/record.md", Title: "Review me", Content: "separate from the indexed library"}}
	first, err := router.Inbox(ctx, proposal, "submit-once")
	if err != nil || first.Capture == nil || first.StoreRevision != 0 {
		t.Fatalf("capture = %#v err=%v", first, err)
	}
	again, err := router.Inbox(ctx, proposal, "submit-once")
	if err != nil || again.Capture == nil || again.Capture.ID != first.Capture.ID {
		t.Fatalf("retry = %#v err=%v", again, err)
	}
	if _, err := router.Read(ctx, recall.ReadRequest{Path: proposal.Draft.Path}); !errors.Is(err, recall.ErrEntryNotFound) {
		t.Fatalf("candidate was indexed before being accepted: %v", err)
	}
	list, err := router.Inbox(ctx, recall.CaptureRequest{Action: "list"}, "")
	if err != nil || len(list.Inbox) != 1 || list.Inbox[0].Draft.Content != "" {
		t.Fatalf("inbox=%#v err=%v", list, err)
	}
	accept := recall.CaptureRequest{Action: "accept", ID: first.Capture.ID}
	for i := 0; i < 2; i++ {
		result, err := router.Inbox(ctx, accept, "")
		if err != nil || result.Capture == nil || result.Capture.State != "accepted" || result.StoreRevision != 1 {
			t.Fatalf("accept = %#v err=%v", result, err)
		}
	}
	stored, err := router.Read(ctx, recall.ReadRequest{Path: proposal.Draft.Path})
	if err != nil || stored.Entry == nil || stored.Entry.Content != proposal.Draft.Content {
		t.Fatalf("read=%#v err=%v", stored, err)
	}
}
