package publicpreview

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const Path = "/preview/"

type Exposure struct {
	ID        string    `json:"id"`
	LocalPort int       `json:"local_port"`
	PublicURL string    `json:"public_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type route struct {
	Exposure
	owner  string
	ctx    context.Context
	cancel context.CancelFunc
}

type Manager struct {
	mu        sync.Mutex
	routes    map[string]route
	blocked   map[int]bool
	transport *http.Transport
	closed    bool
}

func New(blockedPorts ...int) *Manager {
	blocked := make(map[int]bool, len(blockedPorts))
	for _, port := range blockedPorts {
		blocked[port] = true
	}
	return &Manager{
		routes: make(map[string]route), blocked: blocked,
		transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
			ResponseHeaderTimeout: 5 * time.Second, IdleConnTimeout: 30 * time.Second,
		},
	}
}

func (m *Manager) Expose(owner string, port int, baseURL string, ttl time.Duration) (Exposure, error) {
	if owner == "" || port < 1024 || port > 65535 || m.blocked[port] {
		return Exposure{}, errors.New("preview requires a workspace connection and a non-management development port")
	}
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil ||
		base.RawQuery != "" || base.Fragment != "" {
		return Exposure{}, errors.New("preview requires an HTTPS public connection")
	}
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	ttl = min(ttl, 4*time.Hour)
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Exposure{}, err
	}
	id := hex.EncodeToString(random[:])
	entry := Exposure{
		ID: id, LocalPort: port, PublicURL: strings.TrimSuffix(base.String(), "/") + Path + id + "/",
		ExpiresAt: time.Now().UTC().Add(ttl),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	if m.closed || len(m.routes) >= 32 {
		return Exposure{}, errors.New("public previews are unavailable or at capacity")
	}
	ctx, cancel := context.WithDeadline(context.Background(), entry.ExpiresAt)
	m.routes[id] = route{Exposure: entry, owner: owner, ctx: ctx, cancel: cancel}
	return entry, nil
}

func (m *Manager) Stop(owner, id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	entry, ok := m.routes[id]
	if !ok || entry.owner != owner {
		return false
	}
	delete(m.routes, id)
	entry.cancel()
	return true
}

func (m *Manager) List(owner string) []Exposure {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prune()
	result := []Exposure{}
	for _, entry := range m.routes {
		if entry.owner == owner {
			result = append(result, entry.Exposure)
		}
	}
	return result
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, entry := range m.routes {
		entry.cancel()
	}
	clear(m.routes)
	m.transport.CloseIdleConnections()
}

func (m *Manager) prune() {
	now := time.Now()
	for id, entry := range m.routes {
		if !now.Before(entry.ExpiresAt) || entry.ctx.Err() != nil {
			entry.cancel()
			delete(m.routes, id)
		}
	}
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, tail, valid := strings.Cut(strings.TrimPrefix(r.URL.Path, Path), "/")
	if !valid || !strings.HasPrefix(r.URL.Path, Path) {
		http.NotFound(w, r)
		return
	}
	m.mu.Lock()
	m.prune()
	entry, ok := m.routes[id]
	m.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "preview supports GET and HEAD", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(entry.ctx, cancel)
	defer stop()
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(entry.LocalPort), Path: "/" + tail}
	proxy := &httputil.ReverseProxy{
		Transport: m.transport,
		Rewrite: func(req *httputil.ProxyRequest) {
			req.Out.URL.Scheme, req.Out.URL.Host, req.Out.URL.Path = target.Scheme, target.Host, target.Path
			req.Out.URL.RawPath, req.Out.Host = "", target.Host
			req.Out.Body, req.Out.ContentLength = nil, 0
			req.Out.Header = http.Header{
				"Accept":          req.In.Header.Values("Accept"),
				"Accept-Language": req.In.Header.Values("Accept-Language"),
			}
		},
		ModifyResponse: func(res *http.Response) error {
			for _, name := range []string{"Set-Cookie", "Clear-Site-Data", "Service-Worker-Allowed", "WWW-Authenticate", "Refresh"} {
				res.Header.Del(name)
			}
			res.Header.Set("Cache-Control", "no-store")
			res.Header.Set("Referrer-Policy", "no-referrer")
			res.Header.Set("X-Content-Type-Options", "nosniff")
			res.Header.Add("Content-Security-Policy", "sandbox allow-scripts; worker-src 'none'")
			if location := res.Header.Get("Location"); location != "" {
				next, err := target.Parse(location)
				if err != nil || next.Scheme != target.Scheme || next.Host != target.Host {
					return errors.New("preview redirect left the selected development server")
				}
				res.Header.Set("Location", strings.TrimSuffix(entry.PublicURL, "/")+next.RequestURI())
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, fmt.Sprintf("development preview on port %d is unavailable", entry.LocalPort), http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r.WithContext(ctx))
}
