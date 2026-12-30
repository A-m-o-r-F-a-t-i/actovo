package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/auth"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

const (
	cimdFetchTimeout = 5 * time.Second
	cimdMaxBodyBytes = 64 << 10
	cimdCacheTTL     = 10 * time.Minute
)

type cimdDocument struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	TokenEndpointAuthAlg    string   `json:"token_endpoint_auth_signing_alg"`
	JWKSURI                 string   `json:"jwks_uri"`
}

type cachedCIMDEntry struct {
	doc       cimdDocument
	expiresAt time.Time
}

type cimdResolver struct {
	mu         sync.Mutex
	cache      map[string]cachedCIMDEntry
	assertions map[clientAssertionID]time.Time
	httpClient *http.Client
}

var defaultCIMDResolver = newCIMDResolver()

func newCIMDResolver() *cimdResolver {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if isRestrictedSSRFIP(ip.IP) {
					return nil, fmt.Errorf("CIMD target IP %s is not permitted", ip.IP.String())
				}
			}
			if len(ips) == 0 {
				return nil, errors.New("CIMD target resolved no IP addresses")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &cimdResolver{
		cache:      map[string]cachedCIMDEntry{},
		assertions: map[clientAssertionID]time.Time{},
		httpClient: &http.Client{
			Timeout:   cimdFetchTimeout,
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("CIMD metadata fetch does not follow redirects")
			},
		},
	}
}

func isRestrictedSSRFIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// isCIMDClientID 判断 client_id 是否为合规的 HTTPS Client ID Metadata Document URL。
func isCIMDClientID(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
		return false
	}
	if parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" {
		return false
	}
	if parsed.Path == "" || parsed.Path == "/" {
		return false
	}
	return true
}

func (r *cimdResolver) Resolve(ctx context.Context, clientID string, cfg config.Config, store *auth.OAuthStore) (auth.OAuthClientRegistration, bool) {
	if !isCIMDClientID(clientID) {
		return auth.OAuthClientRegistration{}, false
	}
	doc, err := r.fetch(ctx, clientID, cfg)
	if err != nil {
		return auth.OAuthClientRegistration{}, false
	}
	if store != nil {
		if err := store.UpsertCIMDClient(doc.ClientID, doc.ClientName, doc.RedirectURIs, doc.GrantTypes, doc.TokenEndpointAuthMethod); err != nil {
			return auth.OAuthClientRegistration{}, false
		}
		return store.ClientRegistration(doc.ClientID)
	}
	return auth.OAuthClientRegistration{
		ClientName:              doc.ClientName,
		RedirectURIs:            doc.RedirectURIs,
		GrantTypes:              doc.GrantTypes,
		TokenEndpointAuthMethod: doc.TokenEndpointAuthMethod,
		IsCIMD:                  true,
	}, true
}

func (r *cimdResolver) fetch(ctx context.Context, clientID string, cfg config.Config) (cimdDocument, error) {
	now := time.Now()
	r.mu.Lock()
	if cached, ok := r.cache[clientID]; ok && cached.expiresAt.After(now) {
		r.mu.Unlock()
		return cached.doc, nil
	}
	r.mu.Unlock()

	var doc cimdDocument
	if err := r.readJSON(ctx, clientID, &doc); err != nil {
		return cimdDocument{}, err
	}
	if strings.TrimSpace(doc.ClientID) != clientID {
		return cimdDocument{}, errors.New("CIMD client_id does not match document URL")
	}
	if len(doc.RedirectURIs) == 0 || len(doc.RedirectURIs) > 10 {
		return cimdDocument{}, errors.New("CIMD redirect_uris count out of bounds")
	}
	for _, uri := range doc.RedirectURIs {
		if !validOAuthRedirectURIForConfig(strings.TrimSpace(uri), cfg) {
			return cimdDocument{}, fmt.Errorf("CIMD redirect_uri %q is not allowed", uri)
		}
	}
	method := strings.TrimSpace(doc.TokenEndpointAuthMethod)
	if method == "" {
		method = "none"
	}
	switch method {
	case "none":
	case "private_key_jwt":
		if !isCIMDClientID(doc.JWKSURI) || (doc.TokenEndpointAuthAlg != "" && doc.TokenEndpointAuthAlg != "RS256") {
			return cimdDocument{}, errors.New("invalid CIMD verification keys or client assertion algorithm")
		}
	default:
		return cimdDocument{}, fmt.Errorf("CIMD token_endpoint_auth_method %q not supported", method)
	}
	doc.TokenEndpointAuthMethod = method
	grantTypes, err := normalizeClientMetadataValues(
		doc.GrantTypes,
		[]string{"authorization_code", "refresh_token"},
		map[string]struct{}{"authorization_code": {}, "refresh_token": {}, jwtBearerGrant: {}},
		"grant_type",
	)
	if err != nil {
		return cimdDocument{}, err
	}
	doc.GrantTypes = nil
	for _, grant := range grantTypes {
		if grant != jwtBearerGrant {
			doc.GrantTypes = append(doc.GrantTypes, grant)
		}
	}
	if !containsString(doc.GrantTypes, "authorization_code") {
		return cimdDocument{}, errors.New("CIMD client must support the authorization code grant")
	}
	doc.ClientName = strings.TrimSpace(doc.ClientName)
	if len(doc.ClientName) > 200 {
		doc.ClientName = doc.ClientName[:200]
	}

	r.mu.Lock()
	r.cache[clientID] = cachedCIMDEntry{doc: doc, expiresAt: now.Add(cimdCacheTTL)}
	r.mu.Unlock()
	return doc, nil
}

func (r *cimdResolver) readJSON(ctx context.Context, endpoint string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json, application/jwk-set+json")
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("OAuth metadata fetch returned status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, cimdMaxBodyBytes+1))
	if err != nil {
		return err
	}
	if len(data) > cimdMaxBodyBytes {
		return errors.New("OAuth metadata exceeds 64 KiB")
	}
	return json.Unmarshal(data, result)
}
