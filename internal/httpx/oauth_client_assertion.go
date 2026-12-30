package httpx

import (
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"math/big"
	"net/http"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/golang-jwt/jwt/v5"
)

const (
	clientAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
	jwtBearerGrant      = "urn:ietf:params:oauth:grant-type:jwt-bearer"
	assertionClockSkew  = 30 * time.Second
)

type clientAssertionID struct {
	clientID string
	id       string
}

type assertionKeySet struct {
	Keys []struct {
		Type      string `json:"kty"`
		ID        string `json:"kid"`
		Use       string `json:"use"`
		Algorithm string `json:"alg"`
		Modulus   string `json:"n"`
		Exponent  string `json:"e"`
	} `json:"keys"`
}

func clientAssertionSubject(req *http.Request) string {
	if req.PostForm.Get("client_assertion_type") != clientAssertionType {
		return ""
	}
	claims := new(jwt.RegisteredClaims)
	if _, _, err := jwt.NewParser().ParseUnverified(req.PostForm.Get("client_assertion"), claims); err != nil {
		return ""
	}
	// 仅用于查找注册记录，授权前仍须核对签名、签发者和主体。
	return claims.Subject
}

func (set assertionKeySet) signingKey(token *jwt.Token) (*rsa.PublicKey, error) {
	id, _ := token.Header["kid"].(string)
	var selected *rsa.PublicKey
	for _, key := range set.Keys {
		if key.Type != "RSA" || (id != "" && key.ID != id) ||
			(key.Use != "" && key.Use != "sig") || (key.Algorithm != "" && key.Algorithm != "RS256") {
			continue
		}
		n, nErr := base64.RawURLEncoding.DecodeString(key.Modulus)
		e, eErr := base64.RawURLEncoding.DecodeString(key.Exponent)
		modulus := new(big.Int).SetBytes(n)
		exponent := new(big.Int).SetBytes(e)
		if nErr != nil || eErr != nil || modulus.BitLen() < 2048 || modulus.BitLen() > 8192 ||
			!exponent.IsInt64() || exponent.Int64() < 3 || exponent.Int64() > 1<<31-1 || exponent.Bit(0) == 0 {
			return nil, errors.New("invalid RSA verification key")
		}
		if selected != nil {
			return nil, errors.New("ambiguous client verification key")
		}
		selected = &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}
	}
	if selected == nil {
		return nil, errors.New("client verification key not found")
	}
	return selected, nil
}

func (r *cimdResolver) verifyClientAssertion(req *http.Request, cfg config.Config, clientID string) bool {
	raw := req.PostForm.Get("client_assertion")
	if req.PostForm.Get("client_assertion_type") != clientAssertionType || raw == "" {
		return false
	}
	doc, err := r.fetch(req.Context(), clientID, cfg)
	if err != nil || doc.TokenEndpointAuthMethod != "private_key_jwt" {
		return false
	}
	issuer := issuerFor(cfg, req)
	now := time.Now()
	claims := new(jwt.RegisteredClaims)
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(clientID), jwt.WithSubject(clientID),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(assertionClockSkew), jwt.WithTimeFunc(func() time.Time { return now }))
	token, err := parser.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		var keys assertionKeySet
		if err := r.readJSON(req.Context(), doc.JWKSURI, &keys); err != nil {
			return nil, err
		}
		return keys.signingKey(token)
	})
	if err != nil || !token.Valid || claims.ExpiresAt.After(now.Add(10*time.Minute)) ||
		(!containsString(claims.Audience, issuer) && !containsString(claims.Audience, issuer+"/oauth/token")) {
		return false
	}
	// 某些客户端不提供 jti；此时使用已验证断言的摘要阻止相同断言重放。
	id := claims.ID
	if id == "" {
		sum := sha256.Sum256([]byte(raw))
		id = base64.RawURLEncoding.EncodeToString(sum[:])
	}
	replayKey := clientAssertionID{clientID: clientID, id: id}
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, expiry := range r.assertions {
		if !expiry.After(now) {
			delete(r.assertions, key)
		}
	}
	if _, seen := r.assertions[replayKey]; seen || len(r.assertions) >= 16384 {
		return false
	}
	r.assertions[replayKey] = claims.ExpiresAt.Add(assertionClockSkew)
	return true
}
