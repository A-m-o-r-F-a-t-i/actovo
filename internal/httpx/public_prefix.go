package httpx

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

const oauthIssuerMetadataPath = "/.well-known/oauth-authorization-server"
const oauthResourceMetadataPath = "/.well-known/oauth-protected-resource"

func configuredPublicPrefix(cfg config.Config) string {
	u, err := url.Parse(cfg.OAuthServerURL)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(u.Path, "/")
}

func oauthWellKnownURL(issuer, discoveryPath, resourcePath string) string {
	target, err := url.Parse(issuer)
	if err != nil {
		return issuer + discoveryPath + resourcePath
	}
	target.Path = discoveryPath + strings.TrimSuffix(target.Path, "/") + resourcePath
	target.RawPath = ""
	return target.String()
}

func mountPublicPrefix(cfg config.Config, public http.Handler) http.Handler {
	prefix := configuredPublicPrefix(cfg)
	if prefix == "" {
		return public
	}
	strip := http.StripPrefix(prefix, public)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == prefix {
			http.Redirect(w, r, prefix+"/", http.StatusTemporaryRedirect)
			return
		}
		if strings.HasPrefix(r.URL.Path, prefix+"/") {
			strip.ServeHTTP(w, r)
			return
		}
		for _, discovery := range []string{oauthIssuerMetadataPath, oauthResourceMetadataPath} {
			namespace := discovery + prefix
			if r.URL.Path != namespace && !strings.HasPrefix(r.URL.Path, namespace+"/") {
				continue
			}
			clone := r.Clone(r.Context())
			clone.URL.Path = discovery + strings.TrimPrefix(r.URL.Path, namespace)
			clone.URL.RawPath = ""
			public.ServeHTTP(w, clone)
			return
		}
		public.ServeHTTP(w, r)
	})
}
