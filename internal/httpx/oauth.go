package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp"
	gooauth2 "github.com/go-oauth2/oauth2/v4"
	oautherrors "github.com/go-oauth2/oauth2/v4/errors"
	oauthserver "github.com/go-oauth2/oauth2/v4/server"
)

const (
	defaultOAuthAccessTokenTTLSeconds = int64(time.Hour / time.Second)
	neverOAuthClientExpiresInSeconds  = int64(999999 * 24 * 60 * 60)
	oauthRefreshTokenTTL              = 90 * 24 * time.Hour
	oauthFormBodyLimit                = 64 << 10
)

var errInvalidOAuthRedirectURI = errors.New("invalid OAuth redirect URI")

type clientRegistrationMetadata struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
}

var authorizationParameterNames = []string{
	"response_type", "client_id", "redirect_uri", "code_challenge",
	"code_challenge_method", "resource", "state", "scope",
}

func registerOAuthRoutes(mux *http.ServeMux, cfg config.Config, store *auth.OAuthStore) {
	registerOAuthRoutesWithPairing(mux, cfg, store, nil)
}

func registerOAuthRoutesWithPairing(mux *http.ServeMux, cfg config.Config, store *auth.OAuthStore, pairingCodes *auth.PairingCodeManager) {
	if !cfg.OAuthEnabled {
		return
	}
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		writeOAuthMetadata(w, r, oauthMetadata(cfg, r))
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource", func(w http.ResponseWriter, r *http.Request) {
		writeOAuthMetadata(w, r, protectedResourceMetadata(cfg, r))
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		writeOAuthMetadata(w, r, protectedResourceMetadata(cfg, r))
	})
	for _, path := range []string{"/mcp/ro", mcp.HubPath, mcp.HubDirectPath} {
		mux.HandleFunc("/.well-known/oauth-protected-resource"+path, func(w http.ResponseWriter, r *http.Request) {
			writeOAuthMetadata(w, r, protectedResourceMetadata(cfg, r))
		})
	}
	registrationLimiter := newFixedWindowLimiter(30, time.Minute)
	passwordLimiter := newFixedWindowLimiter(10, 5*time.Minute)
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && !registrationLimiter.Allow(requestRemoteIP(r, cfg), time.Now()) {
			w.Header().Set("Retry-After", "60")
			writeJSONStatus(w, http.StatusTooManyRequests, map[string]any{"error": "temporarily_unavailable"})
			return
		}
		handleRegister(w, r, cfg, store)
	})
	mux.HandleFunc("/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && !passwordLimiter.Allow(requestRemoteIP(r, cfg), time.Now()) {
			w.Header().Set("Retry-After", "300")
			http.Error(w, "too many authorization attempts", http.StatusTooManyRequests)
			return
		}
		handleAuthorizeWithPairing(w, r, cfg, store, pairingCodes)
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		handleToken(w, r, cfg, store)
	})
	mux.HandleFunc("/oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		handleRevoke(w, r, cfg, store)
	})
}

func registerLocalOAuthAdminRoutes(mux *http.ServeMux, cfg config.Config, store *auth.OAuthStore, pairingCodes *auth.PairingCodeManager) {
	if mux == nil {
		return
	}
	register := func(path string, handler http.HandlerFunc) {
		mux.HandleFunc(path, localAdminHandler(cfg, handler))
	}
	register("/api/oauth/pairing-code", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if pairingCodes == nil {
			http.Error(w, "pairing code manager unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			Scope  string `json:"scope"`
			Format string `json:"format"`
			TTLSec int    `json:"ttl_sec"`
		}
		if r.Body != nil {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
				return
			}
		}
		req.Scope = strings.TrimSpace(req.Scope)
		if req.Scope != "" && req.Scope != "mcp:read" && req.Scope != "mcp:write" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid pairing scope"})
			return
		}
		ttl := auth.DefaultPairingCodeTTL
		if req.TTLSec >= 30 && req.TTLSec <= 600 {
			ttl = time.Duration(req.TTLSec) * time.Second
		}
		var (
			entry auth.PairingCode
			err   error
		)
		if strings.EqualFold(strings.TrimSpace(req.Format), "pin") {
			entry, err = pairingCodes.GeneratePIN(req.Scope, ttl)
		} else {
			entry, err = pairingCodes.Generate(req.Scope, ttl)
		}
		if err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, entry)
	})
	register("/api/oauth/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if store == nil {
			writeJSON(w, map[string]any{"sessions": []any{}})
			return
		}
		writeJSON(w, map[string]any{"sessions": store.ListSessions()})
	})
	register("/api/oauth/sessions/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if store == nil {
			http.Error(w, "OAuth store unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			GrantID string `json:"grant_id"`
			Token   string `json:"token"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
			return
		}
		if strings.TrimSpace(req.GrantID) != "" {
			if err := store.RevokeGrant(req.GrantID, oauthRefreshTokenTTL); err != nil {
				writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		} else if strings.TrimSpace(req.Token) != "" {
			if err := store.RevokeToken(req.Token, ""); err != nil {
				writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
		} else {
			writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "grant_id or token is required"})
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	})
}

func writeOAuthMetadata(w http.ResponseWriter, r *http.Request, metadata map[string]any) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodHead)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return
	}
	writeJSON(w, metadata)
}

func handleRegister(w http.ResponseWriter, r *http.Request, cfg config.Config, store *auth.OAuthStore) {
	if !cfg.OAuthEnabled {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_client_metadata", "error_description": "content-type must be application/json"})
		return
	}
	metadata, err := decodeClientRegistration(w, r, cfg)
	if err != nil {
		errorCode := "invalid_client_metadata"
		description := "client metadata is invalid"
		if errors.Is(err, errInvalidOAuthRedirectURI) {
			errorCode = "invalid_redirect_uri"
			description = "one or more redirect_uris are invalid"
		}
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": errorCode, "error_description": description})
		return
	}
	clientID, clientSecret, err := store.RegisterClientWithAuthMethod(metadata.ClientName, metadata.RedirectURIs, metadata.GrantTypes, metadata.TokenEndpointAuthMethod)
	if err != nil {
		writeOAuthRegistrationError(w, err)
		return
	}
	response := map[string]any{
		"client_id":                  clientID,
		"client_id_issued_at":        time.Now().Unix(),
		"redirect_uris":              metadata.RedirectURIs,
		"token_endpoint_auth_method": metadata.TokenEndpointAuthMethod,
		"grant_types":                metadata.GrantTypes,
		"response_types":             metadata.ResponseTypes,
	}
	if clientSecret != "" {
		response["client_secret"] = clientSecret
		response["client_secret_expires_at"] = 0
	}
	if metadata.ClientName != "" {
		response["client_name"] = metadata.ClientName
	}
	writeJSONStatus(w, http.StatusCreated, response)
}

func writeOAuthRegistrationError(w http.ResponseWriter, err error) {
	var capacity *auth.OAuthCapacityError
	switch {
	case errors.Is(err, auth.ErrOAuthClientMetadata):
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_client_metadata"})
	case errors.As(err, &capacity):
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(capacity.RetryAfter/time.Second))))
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"error": "temporarily_unavailable"})
	default:
		writeJSONStatus(w, http.StatusInternalServerError, map[string]any{"error": "server_error"})
	}
}
func decodeClientRegistration(w http.ResponseWriter, r *http.Request, cfg config.Config) (clientRegistrationMetadata, error) {
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	data, err := io.ReadAll(body)
	if err != nil {
		return clientRegistrationMetadata{}, fmt.Errorf("read client metadata: %w", err)
	}
	if err := rejectDuplicateTopLevelJSONKeys(data); err != nil {
		return clientRegistrationMetadata{}, err
	}
	var metadata clientRegistrationMetadata
	if err := decodeSingleJSON(strings.NewReader(string(data)), &metadata); err != nil {
		return metadata, fmt.Errorf("decode client metadata: %w", err)
	}
	metadata.ClientName = strings.TrimSpace(metadata.ClientName)
	if len(metadata.ClientName) > 200 {
		return metadata, errors.New("client_name exceeds 200 characters")
	}
	method := strings.TrimSpace(metadata.TokenEndpointAuthMethod)
	if method != "none" && method != "client_secret_post" {
		return metadata, fmt.Errorf("token_endpoint_auth_method %q is not supported", method)
	}
	if len(metadata.RedirectURIs) == 0 || len(metadata.RedirectURIs) > 10 {
		return metadata, errors.New("redirect_uris must contain between 1 and 10 entries")
	}
	seenRedirects := make(map[string]struct{}, len(metadata.RedirectURIs))
	redirectURIs := make([]string, 0, len(metadata.RedirectURIs))
	for _, raw := range metadata.RedirectURIs {
		redirectURI := strings.TrimSpace(raw)
		if !validOAuthRedirectURIForConfig(redirectURI, cfg) {
			return metadata, fmt.Errorf("%w: %q", errInvalidOAuthRedirectURI, redirectURI)
		}
		if _, exists := seenRedirects[redirectURI]; exists {
			continue
		}
		seenRedirects[redirectURI] = struct{}{}
		redirectURIs = append(redirectURIs, redirectURI)
	}
	grantTypes, err := normalizeClientMetadataValues(
		metadata.GrantTypes,
		[]string{"authorization_code"},
		map[string]struct{}{"authorization_code": {}, "refresh_token": {}},
		"grant_type",
	)
	if err != nil {
		return metadata, err
	}
	if containsString(grantTypes, "refresh_token") && !containsString(grantTypes, "authorization_code") {
		return metadata, errors.New("grant_type \"refresh_token\" requires \"authorization_code\"")
	}
	responseTypes, err := normalizeClientMetadataValues(
		metadata.ResponseTypes,
		[]string{"code"},
		map[string]struct{}{"code": {}},
		"response_type",
	)
	if err != nil {
		return metadata, err
	}
	metadata.RedirectURIs = redirectURIs
	metadata.TokenEndpointAuthMethod = method
	metadata.GrantTypes = grantTypes
	metadata.ResponseTypes = responseTypes
	return metadata, nil
}
func rejectDuplicateTopLevelJSONKeys(data []byte) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	start, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("decode client metadata: %w", err)
	}
	delim, ok := start.(json.Delim)
	if !ok || delim != '{' {
		return errors.New("client metadata must be a JSON object")
	}
	seen := map[string]struct{}{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("decode client metadata key: %w", err)
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("client metadata key must be a string")
		}
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate client metadata field %q", key)
		}
		seen[key] = struct{}{}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return fmt.Errorf("decode client metadata value: %w", err)
		}
	}
	if _, err := decoder.Token(); err != nil {
		return fmt.Errorf("decode client metadata: %w", err)
	}
	return nil
}
func normalizeClientMetadataValues(values, defaults []string, supported map[string]struct{}, label string) ([]string, error) {
	if len(values) == 0 {
		values = defaults
	}
	seen := make(map[string]struct{}, len(values))
	clean := make([]string, 0, len(values))
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if _, ok := supported[value]; !ok {
			return nil, fmt.Errorf("%s %q is not supported", label, value)
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		clean = append(clean, value)
	}
	return clean, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
func protectedResourceMetadata(cfg config.Config, r *http.Request) map[string]any {
	issuer := issuerFor(cfg, r)
	path := oauthMCPResourcePath(strings.TrimPrefix(r.URL.Path, "/.well-known/oauth-protected-resource"))
	scopes := []string{"mcp:read"}
	if path != "/mcp/ro" && path != mcp.HubDirectPath {
		scopes = append(scopes, "mcp:write")
	}
	return map[string]any{
		"resource":                 issuer + path,
		"authorization_servers":    []string{issuer},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         scopes,
	}
}

func oauthMCPResourcePath(path string) string {
	switch path {
	case "/mcp/ro", mcp.HubPath, mcp.HubDirectPath:
		return path
	default:
		return "/mcp"
	}
}

func setBearerChallenge(w http.ResponseWriter, cfg config.Config, r *http.Request, invalidToken bool) {
	if cfg.OAuthEnabled {
		metadataURL := oauthWellKnownURL(issuerFor(cfg, r), oauthResourceMetadataPath, oauthMCPResourcePath(r.URL.Path))
		challenge := `Bearer resource_metadata="` + metadataURL + `"`
		if invalidToken {
			challenge += `, error="invalid_token"`
		}
		w.Header().Set("WWW-Authenticate", challenge)
		return
	}
	challenge := "Bearer"
	if invalidToken {
		challenge += ` error="invalid_token"`
	}
	w.Header().Set("WWW-Authenticate", challenge)
}
func oauthMetadata(cfg config.Config, r *http.Request) map[string]any {
	issuer := issuerFor(cfg, r)
	return map[string]any{
		"issuer":                                           issuer,
		"authorization_endpoint":                           issuer + "/oauth/authorize",
		"token_endpoint":                                   issuer + "/oauth/token",
		"revocation_endpoint":                              issuer + "/oauth/revoke",
		"registration_endpoint":                            issuer + "/register",
		"response_types_supported":                         []string{"code"},
		"grant_types_supported":                            []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":                 []string{"S256"},
		"token_endpoint_auth_methods_supported":            []string{"none", "client_secret_post", "private_key_jwt"},
		"token_endpoint_auth_signing_alg_values_supported": []string{"RS256"},
		"revocation_endpoint_auth_methods_supported":       []string{"none", "client_secret_post"},
		"resource_indicators_supported":                    true,
		"client_id_metadata_document_supported":            true,
		"authorization_response_iss_parameter_supported":   true,
	}
}
func issuerFor(cfg config.Config, r *http.Request) string {
	issuer := strings.TrimRight(cfg.OAuthServerURL, "/")
	if issuer != "" {
		return issuer
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
func handleAuthorize(w http.ResponseWriter, r *http.Request, cfg config.Config, codes *auth.OAuthStore) {
	handleAuthorizeWithPairing(w, r, cfg, codes, nil)
}

func handleAuthorizeWithPairing(w http.ResponseWriter, r *http.Request, cfg config.Config, codes *auth.OAuthStore, pairingCodes *auth.PairingCodeManager) {
	if !cfg.OAuthEnabled {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method == http.MethodPost {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/x-www-form-urlencoded" {
			http.Error(w, "content-type must be application/x-www-form-urlencoded", http.StatusBadRequest)
			return
		}
		if len(r.URL.Query()["password"]) != 0 || len(r.URL.Query()["pairing_code"]) != 0 {
			http.Error(w, "password must be supplied in the request body", http.StatusBadRequest)
			return
		}
		for _, name := range authorizationParameterNames {
			if len(r.URL.Query()[name]) != 0 {
				http.Error(w, "OAuth parameters must be supplied in the request body", http.StatusBadRequest)
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, oauthFormBodyLimit)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
	}
	values := r.URL.Query()
	if r.Method == http.MethodPost {
		values = r.PostForm
		if len(values["password"]) > 1 || len(values["pairing_code"]) > 1 {
			http.Error(w, "password must not be repeated", http.StatusBadRequest)
			return
		}
	}
	if duplicated := repeatedOAuthParameter(values, []string{"client_id", "redirect_uri", "scope"}); duplicated != "" {
		http.Error(w, "OAuth parameter must not be repeated: "+duplicated, http.StatusBadRequest)
		return
	}
	clientID := values.Get("client_id")
	registration, registered := codes.ClientRegistration(clientID)
	if !registered && isCIMDClientID(clientID) {
		registration, registered = defaultCIMDResolver.Resolve(r.Context(), clientID, cfg, codes)
	}
	redirectURI, redirectAllowed := registeredOAuthRedirect(registration, values.Get("redirect_uri"))
	challenge := values.Get("code_challenge")
	method := values.Get("code_challenge_method")
	state := values.Get("state")
	issuer := issuerFor(cfg, r)
	if !registered || !redirectAllowed || !containsString(registration.GrantTypes, "authorization_code") {
		http.Error(w, "invalid client_id or redirect_uri", http.StatusBadRequest)
		return
	}
	if duplicated := repeatedOAuthParameter(values, []string{
		"response_type", "code_challenge", "code_challenge_method", "state",
	}); duplicated != "" {
		redirectOAuthErrorWithIssuer(w, r, redirectURI, state, "invalid_request", issuer)
		return
	}
	responseType := values.Get("response_type")
	if responseType != "code" {
		redirectOAuthErrorWithIssuer(w, r, redirectURI, state, "unsupported_response_type", issuer)
		return
	}
	if !auth.ValidPKCEChallenge(challenge) || method != "S256" {
		redirectOAuthErrorWithIssuer(w, r, redirectURI, state, "invalid_request", issuer)
		return
	}
	expectedResource := issuer + "/mcp"
	readOnlyResource := issuer + "/mcp/ro"
	hubResource := issuer + mcp.HubPath
	directResource := issuer + mcp.HubDirectPath
	resourceValues := values["resource"]
	if len(resourceValues) > 1 {
		redirectOAuthErrorWithIssuer(w, r, redirectURI, state, "invalid_target", issuer)
		return
	}
	resource := expectedResource
	if len(resourceValues) == 1 {
		resource = strings.TrimSpace(resourceValues[0])
	}
	switch {
	case auth.EquivalentResourceURI(resource, expectedResource):
		resource = expectedResource
	case auth.EquivalentResourceURI(resource, readOnlyResource):
		resource = readOnlyResource
	case auth.EquivalentResourceURI(resource, hubResource):
		resource = hubResource
	case auth.EquivalentResourceURI(resource, directResource):
		resource = directResource
	default:
		redirectOAuthErrorWithIssuer(w, r, redirectURI, state, "invalid_target", issuer)
		return
	}
	values.Set("resource", resource)
	if r.Method == http.MethodGet {
		r.URL.RawQuery = values.Encode()
	} else {
		r.PostForm.Set("resource", resource)
		r.Form.Set("resource", resource)
	}
	loginPassword := auth.ConfiguredLoginValue()
	allowStaticFallback := (cfg.OAuthAllowStaticPasswordConsent || pairingCodes == nil) && loginPassword != ""
	requiresConsent := pairingCodes != nil || loginPassword != ""
	if requiresConsent && r.Method == http.MethodGet {
		writeAuthorizeFormAt(w, values, "", registration.ClientName, allowStaticFallback, configuredPublicPrefix(cfg)+"/oauth/authorize")
		return
	}
	if requiresConsent && r.Method == http.MethodPost {
		submitted := r.PostForm.Get("pairing_code")
		if submitted == "" {
			submitted = r.PostForm.Get("password")
		}
		verified := false
		if pairingCodes != nil {
			if entry, ok := pairingCodes.VerifyAndConsume(submitted); ok {
				verified = true
				if entry.Scope == "mcp:read" {
					r.PostForm.Set("scope", "mcp:read")
					r.Form.Set("scope", "mcp:read")
				}
			}
		}
		if !verified && allowStaticFallback && auth.ConstantTimeEqual(submitted, loginPassword) {
			verified = true
		}
		if !verified {
			errCode := "invalid_pairing_code"
			if pairingCodes != nil && pairingCodes.Locked() {
				errCode = "pairing_code_locked"
			} else if pairingCodes == nil {
				errCode = "invalid password"
			}
			writeAuthorizeFormAt(w, values, errCode, registration.ClientName, allowStaticFallback, configuredPublicPrefix(cfg)+"/oauth/authorize")
			return
		}
	}
	if resource == readOnlyResource || resource == directResource {
		if r.Method == http.MethodPost {
			r.PostForm.Set("scope", "mcp:read")
			r.Form.Set("scope", "mcp:read")
		} else {
			values.Set("scope", "mcp:read")
			r.URL.RawQuery = values.Encode()
		}
	}
	protocol := newOAuthProtocolServer(cfg, codes)
	issWriter := &issRedirectResponseWriter{ResponseWriter: w, issuer: issuer}
	if err := protocol.HandleAuthorizeRequest(issWriter, r); err != nil {
		slog.Warn("OAuth authorize request failed", "error", err)
	}
}

// issRedirectResponseWriter 在 RFC 9207 授权回调 302 Location 中附加 iss 参数。
type issRedirectResponseWriter struct {
	http.ResponseWriter
	issuer string
}

func (w *issRedirectResponseWriter) WriteHeader(statusCode int) {
	if statusCode >= 300 && statusCode < 400 && w.issuer != "" {
		if loc := w.Header().Get("Location"); loc != "" {
			if parsed, err := url.Parse(loc); err == nil {
				q := parsed.Query()
				if q.Get("iss") == "" {
					q.Set("iss", w.issuer)
					parsed.RawQuery = q.Encode()
					w.Header().Set("Location", parsed.String())
				}
			}
		}
	}
	w.ResponseWriter.WriteHeader(statusCode)
}

func repeatedOAuthParameter(values url.Values, names []string) string {
	for _, name := range names {
		if len(values[name]) > 1 {
			return name
		}
	}
	return ""
}

// registeredOAuthRedirect returns the registered value, not the request value.
// An exact match is required, including scheme, host, port, path and query.
func registeredOAuthRedirect(registration auth.OAuthClientRegistration, requested string) (string, bool) {
	requested = strings.TrimSpace(requested)
	for _, registered := range registration.RedirectURIs {
		if registered == requested {
			return registered, true
		}
	}
	return "", false
}
func redirectOAuthError(w http.ResponseWriter, r *http.Request, redirectURI, state, code string) {
	redirectOAuthErrorWithIssuer(w, r, redirectURI, state, code, "")
}
func redirectOAuthErrorWithIssuer(w http.ResponseWriter, r *http.Request, redirectURI, state, code, issuer string) {
	values := url.Values{"error": []string{code}}
	if state != "" {
		values.Set("state", state)
	}
	if issuer != "" {
		values.Set("iss", issuer)
	}
	http.Redirect(w, r, auth.AppendQuery(redirectURI, values), http.StatusFound)
}
func handleToken(w http.ResponseWriter, r *http.Request, cfg config.Config, store *auth.OAuthStore) {
	if !cfg.OAuthEnabled {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, oauthFormBodyLimit)
	if err := parseOAuthTokenForm(r); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "error_description": err.Error()})
		return
	}
	grantType := strings.TrimSpace(r.FormValue("grant_type"))
	if grantType != "authorization_code" && grantType != "refresh_token" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "unsupported_grant_type"})
		return
	}
	if reason := clientAuthenticationFailureReason(r, grantType, store, cfg); reason != "" {
		// 这里只记录固定枚举原因，避免把 client secret、授权码、令牌或回调地址写入日志。
		slog.Warn("OAuth token client rejected", "reason", reason, "grant_type", grantType)
		status := http.StatusBadRequest
		if _, _, ok := r.BasicAuth(); ok {
			status = http.StatusUnauthorized
			w.Header().Set("WWW-Authenticate", `Basic realm="oauth-token"`)
		}
		writeJSONStatus(w, status, map[string]any{"error": "invalid_client"})
		return
	}
	// resource 已在授权码或 Refresh Grant 中绑定；客户端在 Token 请求中省略时沿用原绑定，
	// 显式提供时仍由 TokenStore 校验是否与原绑定一致。
	resource := strings.TrimSpace(r.PostForm.Get("resource"))
	if len(r.PostForm["resource"]) == 1 && resource == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_target"})
		return
	}
	issuer := issuerFor(cfg, r)
	r = r.WithContext(auth.WithOAuthRequest(r.Context(), issuer, resource, strings.TrimSpace(r.PostForm.Get("client_id"))))
	protocol := newOAuthProtocolServer(cfg, store)
	if err := protocol.HandleTokenRequest(w, r); err != nil {
		slog.Warn("OAuth token request failed", "error", err)
	}
}
func parseOAuthTokenForm(r *http.Request) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return errors.New("content-type must be application/x-www-form-urlencoded")
	}
	if err := r.ParseForm(); err != nil {
		return errors.New("invalid form body")
	}
	if len(r.URL.Query()["resource"]) != 0 {
		return errors.New("parameter resource must be supplied in the request body")
	}
	singleValueFields := []string{"grant_type", "code", "redirect_uri", "client_id", "code_verifier", "refresh_token", "client_secret", "client_assertion", "client_assertion_type", "resource", "scope"}
	for _, name := range singleValueFields {
		if len(r.URL.Query()[name]) != 0 {
			return fmt.Errorf("parameter %s must be supplied in the request body", name)
		}
		if len(r.PostForm[name]) > 1 {
			return fmt.Errorf("parameter %s must not be repeated", name)
		}
	}
	return nil
}
func authorizedOAuth(r *http.Request, cfg config.Config, store *auth.OAuthStore) bool {
	_, _, ok := oauthExecutionCredential(r, cfg, store)
	return ok
}

// oauthExecutionPrincipal is stable across access-token refreshes and scoped
// to the authenticated OAuth client/user rather than an untrusted chat ID.
func oauthExecutionPrincipal(r *http.Request, cfg config.Config, store *auth.OAuthStore) (string, bool) {
	principal, _, ok := oauthExecutionCredential(r, cfg, store)
	return principal, ok
}

func oauthExecutionCredential(r *http.Request, cfg config.Config, store *auth.OAuthStore) (string, bool, bool) {
	if !cfg.OAuthEnabled || store == nil {
		return "", false, false
	}
	issuer := issuerFor(cfg, r)
	resourcePath := oauthMCPResourcePath(r.URL.Path)
	ctx := auth.WithOAuthRequest(r.Context(), issuer, issuer+resourcePath, "")
	token, err := newOAuthProtocolServer(cfg, store).ValidationBearerToken(r.WithContext(ctx))
	if err != nil || token == nil {
		return "", false, false
	}
	scopes := strings.Fields(token.GetScope())
	readOnly := containsString(scopes, "mcp:read") && !containsString(scopes, "mcp:write")
	principal := []string{"oauth", token.GetClientID(), token.GetUserID()}
	if resourcePath != "/mcp" {
		principal = append(principal, resourcePath)
	}
	if readOnly {
		principal = append(principal, "read-only")
	}
	raw, _ := json.Marshal(principal)
	return string(raw), readOnly, true
}

func newOAuthProtocolServer(cfg config.Config, store *auth.OAuthStore) *oauthserver.Server {
	accessTokenTTLSeconds := cfg.OAuthAccessTokenTTLSeconds
	if cfg.OAuthAccessTokenNeverExpires {
		accessTokenTTLSeconds = 0
	} else if accessTokenTTLSeconds <= 0 {
		accessTokenTTLSeconds = defaultOAuthAccessTokenTTLSeconds
	}
	manager := auth.NewOAuthManager(
		store,
		oauthSigningKey(),
		accessTokenTTLSeconds,
		oauthRefreshTokenTTL,
	)
	protocolConfig := oauthserver.NewConfig()
	protocolConfig.AllowedResponseTypes = []gooauth2.ResponseType{gooauth2.Code}
	protocolConfig.AllowedGrantTypes = []gooauth2.GrantType{gooauth2.AuthorizationCode, gooauth2.Refreshing}
	protocolConfig.AllowedCodeChallengeMethods = []gooauth2.CodeChallengeMethod{gooauth2.CodeChallengeS256}
	protocolConfig.ForcePKCE = true

	protocol := oauthserver.NewServer(protocolConfig, manager)
	protocol.SetClientInfoHandler(oauthserver.ClientFormHandler)
	protocol.SetAccessTokenResolveHandler(func(request *http.Request) (string, bool) {
		return auth.ParseBearerToken(request.Header.Get("Authorization"))
	})
	protocol.SetResponseTokenHandler(func(w http.ResponseWriter, data map[string]interface{}, header http.Header, statusCode ...int) error {
		if _, issued := data["access_token"]; issued {
			if cfg.OAuthAccessTokenNeverExpires {
				// ChatGPT 当前不会持久保存缺少 expires_in 的 OAuth 令牌。
				// 服务端仍按永久令牌校验，这个极远的有限值只用于客户端兼容。
				data["expires_in"] = neverOAuthClientExpiresInSeconds
			} else {
				data["expires_in"] = accessTokenTTLSeconds
			}
		}
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		for key := range header {
			w.Header().Set(key, header.Get(key))
		}
		status := http.StatusOK
		if len(statusCode) > 0 && statusCode[0] > 0 {
			status = statusCode[0]
		}
		w.WriteHeader(status)
		return json.NewEncoder(w).Encode(data)
	})
	protocol.SetClientAuthorizedHandler(func(clientID string, grant gooauth2.GrantType) (bool, error) {
		return store.ClientAllowsGrant(clientID, grant.String()), nil
	})
	protocol.SetUserAuthorizationHandler(func(http.ResponseWriter, *http.Request) (string, error) {
		return "agentdock-user", nil
	})
	protocol.SetInternalErrorHandler(func(err error) *oautherrors.Response {
		var capacity *auth.OAuthCapacityError
		if !errors.As(err, &capacity) {
			return nil
		}
		response := oautherrors.NewResponse(oautherrors.ErrTemporarilyUnavailable, http.StatusServiceUnavailable)
		response.Description = "OAuth capacity is temporarily unavailable. Retry the existing authorization flow after the indicated delay."
		response.SetHeader("Retry-After", strconv.Itoa(max(1, int(capacity.RetryAfter/time.Second))))
		return response
	})
	protocol.SetResponseErrorHandler(func(response *oautherrors.Response) {
		switch response.Error {
		case oautherrors.ErrInvalidGrant, oautherrors.ErrInvalidAuthorizeCode,
			oautherrors.ErrInvalidRefreshToken, oautherrors.ErrExpiredRefreshToken:
			response.Error = oautherrors.ErrInvalidGrant
			response.StatusCode = http.StatusBadRequest
		}
	})
	return protocol
}
func oauthSigningKey() string { return os.Getenv("ACTOVO_OAUTH_TOKEN_SECRET") }

// handleRevoke 实现 RFC 7009 OAuth 2.0 令牌吊销端点。
func handleRevoke(w http.ResponseWriter, r *http.Request, cfg config.Config, store *auth.OAuthStore) {
	if !cfg.OAuthEnabled {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, oauthFormBodyLimit)
	if err := r.ParseForm(); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	token := strings.TrimSpace(r.PostForm.Get("token"))
	if token == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "error_description": "token is required"})
		return
	}
	clientID := strings.TrimSpace(r.PostForm.Get("client_id"))
	if clientID != "" {
		reg, ok := store.ClientRegistration(clientID)
		if ok && reg.TokenEndpointAuthMethod == "client_secret_post" {
			if !store.ValidateClientSecret(clientID, r.PostForm.Get("client_secret")) {
				writeJSONStatus(w, http.StatusUnauthorized, map[string]any{"error": "invalid_client"})
				return
			}
		}
	}
	_ = store.RevokeToken(token, strings.TrimSpace(r.PostForm.Get("token_type_hint")))
	w.WriteHeader(http.StatusOK)
}

func validOAuthRedirectURI(raw string) bool {
	return validOAuthRedirectURIForConfig(raw, config.Config{})
}

func validOAuthRedirectURIForConfig(raw string, cfg config.Config) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" {
		return false
	}
	hostname := strings.ToLower(parsed.Hostname())
	isLoopback := hostname == "localhost"
	if !isLoopback {
		if ip := net.ParseIP(hostname); ip != nil && ip.IsLoopback() {
			isLoopback = true
		}
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http":
		return isLoopback
	case "https":
		if isLoopback {
			return true
		}
		if isBuiltinTrustedOAuthRedirect(hostname, parsed.Path) {
			return true
		}
		for _, allowed := range cfg.OAuthAllowedRedirectHosts {
			if strings.EqualFold(strings.TrimSpace(allowed), hostname) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func isBuiltinTrustedOAuthRedirect(hostname, path string) bool {
	switch hostname {
	case "claude.ai":
		return path == "/api/mcp/auth_callback"
	case "chatgpt.com", "platform.openai.com":
		return path == "/connector_platform_oauth_redirect"
	case "oauth-redirect.googleusercontent.com", "gemini.google.com":
		return true
	case "oauth-redirect-sandbox.googleusercontent.com", "oauth-redirect-test.googleusercontent.com":
		return strings.HasPrefix(path, "/r/") || strings.HasPrefix(path, "/a/")
	default:
		return false
	}
}

func validClientAuthentication(r *http.Request, grantType string, store *auth.OAuthStore) bool {
	return clientAuthenticationFailureReason(r, grantType, store, config.Config{}) == ""
}
func clientAuthenticationFailureReason(r *http.Request, grantType string, store *auth.OAuthStore, cfg config.Config) string {
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		return "authorization_header_present"
	}
	if err := r.ParseForm(); err != nil {
		return "form_parse_failed"
	}
	clientID := strings.TrimSpace(r.PostForm.Get("client_id"))
	if len(r.PostForm["client_id"]) == 0 {
		clientID = clientAssertionSubject(r)
	}
	registration, ok := store.ClientRegistration(clientID)
	if !ok {
		return "client_id_unregistered"
	}
	if registration.TokenEndpointAuthMethod != "private_key_jwt" &&
		(len(r.PostForm["client_assertion"]) != 0 || len(r.PostForm["client_assertion_type"]) != 0) {
		return "client_assertion_unexpected"
	}
	if registration.TokenEndpointAuthMethod == "client_secret_post" {
		if len(r.PostForm["client_secret"]) != 1 || !store.ValidateClientSecret(clientID, r.PostForm.Get("client_secret")) {
			return "client_secret_invalid"
		}
	} else if len(r.PostForm["client_secret"]) != 0 {
		return "client_secret_present"
	}
	if !store.ClientAllowsGrant(clientID, grantType) {
		return "grant_not_allowed"
	}
	if grantType == "authorization_code" && !store.ValidateClientRedirect(clientID, strings.TrimSpace(r.PostForm.Get("redirect_uri"))) {
		return "redirect_uri_mismatch"
	}
	if grantType != "authorization_code" && grantType != "refresh_token" {
		return "unsupported_grant_type"
	}
	if registration.TokenEndpointAuthMethod == "private_key_jwt" &&
		(!registration.IsCIMD || !defaultCIMDResolver.verifyClientAssertion(r, cfg, clientID)) {
		return "client_assertion_invalid"
	}
	if len(r.PostForm["client_id"]) == 0 {
		r.PostForm.Set("client_id", clientID)
		r.Form.Set("client_id", clientID)
	}
	return ""
}
