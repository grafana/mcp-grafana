package mcpgrafana

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/net/http/httpguts"
	"golang.org/x/sync/singleflight"
)

const (
	// oauthUserinfoTTL bounds how long a verified token is trusted without
	// asking the authorization server again. It is also how long a revoked
	// token keeps working.
	oauthUserinfoTTL = time.Minute
	// oauthCacheMaxEntries caps the verified-token cache. Expired entries are
	// dropped when it is full; if it is still full, new tokens are verified
	// on every request until entries expire.
	oauthCacheMaxEntries = 10000
	// oauthResponseLimit caps the discovery and userinfo responses read.
	oauthResponseLimit = 1 << 20
	oauthHTTPTimeout   = 10 * time.Second
)

// OAuthResourceConfig configures the OAuth resource server mode. The server
// accepts access tokens from Issuer, checks each one at the issuer's OpenID
// Connect userinfo endpoint, and passes the user to Grafana in UserHeader for
// Grafana's auth proxy. The access token itself never reaches Grafana.
type OAuthResourceConfig struct {
	// Issuer is the authorization server's issuer identifier.
	Issuer string
	// Resource is the public URL of the MCP endpoint, as clients reach it.
	Resource string
	// Scopes are advertised to clients in the protected resource metadata.
	Scopes []string
	// UserClaim is the userinfo claim that names the Grafana user.
	UserClaim string
	// UserHeader is the header Grafana's auth proxy reads the user from.
	UserHeader string
	// IdentityHeaders are headers that identify the user to Grafana.
	// Client-sent values are removed before UserHeader is set.
	IdentityHeaders []string
}

// ParseOAuthResourceURL checks that raw is an absolute http(s) URL with a
// host and no query or fragment, as RFC 9728 requires for a resource and
// RFC 8414 for an issuer.
func ParseOAuthResourceURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("%q: scheme must be https or http", raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%q: no host", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("%q: must not have a query, fragment or userinfo", raw)
	}
	return u, nil
}

// ProtectedResourceMetadataPath is where the RFC 9728 metadata for resource is
// served: the well-known prefix followed by the resource's path.
func ProtectedResourceMetadataPath(resource *url.URL) string {
	return "/.well-known/oauth-protected-resource" + strings.TrimSuffix(resource.EscapedPath(), "/")
}

// ProtectedResourceMetadataHandler serves the RFC 9728 metadata that points
// MCP clients at the authorization server.
func ProtectedResourceMetadataHandler(cfg OAuthResourceConfig) http.Handler {
	return auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               cfg.Resource,
		AuthorizationServers:   []string{cfg.Issuer},
		ScopesSupported:        cfg.Scopes,
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "Grafana MCP server",
	})
}

// RequireOAuthUser returns middleware that rejects a request without a valid
// access token with 401 and a WWW-Authenticate challenge pointing at the
// protected resource metadata, so MCP clients can start the OAuth flow. For a
// valid token it removes Authorization, Cookie, the Grafana token headers and
// the identity headers the client sent, and sets UserHeader to the user. A nil
// client uses a client with a 10s timeout; a nil logger uses slog.Default().
func RequireOAuthUser(cfg OAuthResourceConfig, client *http.Client, logger *slog.Logger) (func(http.Handler) http.Handler, error) {
	resource, err := ParseOAuthResourceURL(cfg.Resource)
	if err != nil {
		return nil, fmt.Errorf("oauth resource: %w", err)
	}
	if !httpguts.ValidHeaderFieldName(cfg.UserHeader) {
		return nil, fmt.Errorf("oauth user header %q is not a valid header name", cfg.UserHeader)
	}
	v, err := newUserinfoVerifier(cfg.Issuer, cfg.UserClaim, cfg.Scopes, client, logger)
	if err != nil {
		return nil, err
	}
	metadataURL := resource.Scheme + "://" + resource.Host + ProtectedResourceMetadataPath(resource)
	requireToken := auth.RequireBearerToken(v.verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: metadataURL,
		// Sent in the challenge, which clients use to pick the scopes to request.
		Scopes: cfg.Scopes,
		// Userinfo does not report when a token expires. The verifier asks
		// again after oauthUserinfoTTL instead.
		AllowMissingExpiration: true,
	})
	strip := make([]string, 0, len(grafanaAuthHeaders)+len(cfg.IdentityHeaders)+2)
	strip = append(strip, grafanaAuthHeaders...)
	strip = append(strip, grafanaServiceAccountTokenHeader, grafanaAPIKeyHeader)
	strip = append(strip, cfg.IdentityHeaders...)

	return func(next http.Handler) http.Handler {
		setUser := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, _ := auth.TokenInfoFromContext(r.Context()).Extra[oauthUserKey].(string)
			for _, name := range strip {
				r.Header.Del(name)
			}
			r.Header.Set(cfg.UserHeader, user)
			next.ServeHTTP(w, r)
		})
		checked := requireToken(setUser)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// CORS preflight carries no token and runs no MCP operation.
			if r.Method == http.MethodOptions {
				next.ServeHTTP(w, r)
				return
			}
			checked.ServeHTTP(w, r)
		})
	}, nil
}

// oauthUserKey is the TokenInfo.Extra key holding the Grafana user.
const oauthUserKey = "grafana_user"

// userinfoVerifier checks access tokens at the issuer's userinfo endpoint.
// It works for opaque tokens as well as JWTs, which is what makes it usable
// with authorization servers such as GitLab that issue opaque access tokens.
type userinfoVerifier struct {
	issuer string
	claim  string
	scopes []string
	client *http.Client
	logger *slog.Logger

	endpointMu sync.Mutex
	endpoint   string

	mu      sync.Mutex
	entries map[[sha256.Size]byte]userinfoEntry
	flight  singleflight.Group
	now     func() time.Time
}

type userinfoEntry struct {
	info    *auth.TokenInfo
	expires time.Time
}

func newUserinfoVerifier(issuer, claim string, scopes []string, client *http.Client, logger *slog.Logger) (*userinfoVerifier, error) {
	if _, err := ParseOAuthResourceURL(issuer); err != nil {
		return nil, fmt.Errorf("oauth issuer: %w", err)
	}
	if claim == "" {
		return nil, errors.New("oauth user claim is empty")
	}
	if client == nil {
		client = &http.Client{Timeout: oauthHTTPTimeout}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &userinfoVerifier{
		issuer:  issuer,
		claim:   claim,
		scopes:  scopes,
		client:  client,
		logger:  logger,
		entries: make(map[[sha256.Size]byte]userinfoEntry),
		now:     time.Now,
	}, nil
}

// verify is an auth.TokenVerifier. Only successful checks are cached, keyed
// by the token's SHA-256 so the cache never holds a token. Failures are
// logged with request metadata only.
func (v *userinfoVerifier) verify(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
	info, err := v.check(ctx, token)
	switch {
	case errors.Is(err, auth.ErrInvalidToken):
		v.logger.Warn("Rejected request with an invalid OAuth access token",
			"remote_addr", r.RemoteAddr, "method", r.Method, "path", r.URL.Path)
	case err != nil:
		v.logger.Error("Could not verify OAuth access token", "issuer", v.issuer, "error", err)
	}
	return info, err
}

func (v *userinfoVerifier) check(ctx context.Context, token string) (*auth.TokenInfo, error) {
	key := sha256.Sum256([]byte(token))
	if info, ok := v.cached(key); ok {
		return info, nil
	}
	res, err, _ := v.flight.Do(string(key[:]), func() (any, error) {
		if info, ok := v.cached(key); ok {
			return info, nil
		}
		// A canceled client request must not fail the others in the flight.
		info, err := v.fetch(context.WithoutCancel(ctx), token)
		if err != nil {
			return nil, err
		}
		v.store(key, info)
		return info, nil
	})
	if err != nil {
		return nil, err
	}
	return res.(*auth.TokenInfo), nil
}

func (v *userinfoVerifier) cached(key [sha256.Size]byte) (*auth.TokenInfo, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	e, ok := v.entries[key]
	if !ok || !v.now().Before(e.expires) {
		return nil, false
	}
	return e.info, true
}

func (v *userinfoVerifier) store(key [sha256.Size]byte, info *auth.TokenInfo) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	if len(v.entries) >= oauthCacheMaxEntries {
		for k, e := range v.entries {
			if !now.Before(e.expires) {
				delete(v.entries, k)
			}
		}
		if len(v.entries) >= oauthCacheMaxEntries {
			return
		}
	}
	v.entries[key] = userinfoEntry{info: info, expires: now.Add(oauthUserinfoTTL)}
}

func (v *userinfoVerifier) fetch(ctx context.Context, token string) (*auth.TokenInfo, error) {
	endpoint, err := v.userinfoEndpoint(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("userinfo request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w: rejected by the authorization server", auth.ErrInvalidToken)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("userinfo returned HTTP %d", resp.StatusCode)
	}
	// A signed userinfo response (application/jwt) is not supported.
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt != "application/json" {
		return nil, fmt.Errorf("userinfo returned %q, want application/json", mt)
	}
	var claims map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, oauthResponseLimit)).Decode(&claims); err != nil {
		return nil, fmt.Errorf("decoding userinfo: %w", err)
	}
	sub, _ := claims["sub"].(string)
	user, _ := claims[v.claim].(string)
	if sub == "" || user == "" {
		return nil, fmt.Errorf("userinfo has no sub or %s claim; check the scopes the client requests", v.claim)
	}
	if !httpguts.ValidHeaderFieldValue(user) {
		return nil, fmt.Errorf("userinfo %s claim cannot be sent in a header", v.claim)
	}
	// Userinfo does not list the token's scopes. A token that returned the
	// user claim has the scopes the mode needs, so report the configured ones.
	return &auth.TokenInfo{UserID: sub, Scopes: v.scopes, Extra: map[string]any{oauthUserKey: user}}, nil
}

// userinfoEndpoint discovers the userinfo endpoint once (OpenID Connect
// Discovery 1.0). A failed discovery is retried on the next request, so the
// server starts even while the authorization server is down.
func (v *userinfoVerifier) userinfoEndpoint(ctx context.Context) (string, error) {
	v.endpointMu.Lock()
	defer v.endpointMu.Unlock()
	if v.endpoint != "" {
		return v.endpoint, nil
	}
	discovery := strings.TrimSuffix(v.issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discovery, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("openid discovery failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("openid discovery returned HTTP %d", resp.StatusCode)
	}
	var meta struct {
		Issuer           string `json:"issuer"`
		UserinfoEndpoint string `json:"userinfo_endpoint"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, oauthResponseLimit)).Decode(&meta); err != nil {
		return "", fmt.Errorf("decoding openid discovery: %w", err)
	}
	// OpenID Connect Discovery 1.0 §4.3: the issuer must match exactly.
	if meta.Issuer != v.issuer {
		return "", fmt.Errorf("openid discovery issuer %q does not match %q", meta.Issuer, v.issuer)
	}
	if _, err := ParseOAuthResourceURL(meta.UserinfoEndpoint); err != nil {
		return "", fmt.Errorf("openid discovery userinfo_endpoint: %w", err)
	}
	v.endpoint = meta.UserinfoEndpoint
	v.logger.Debug("Discovered OAuth userinfo endpoint", "issuer", v.issuer, "userinfo_endpoint", v.endpoint)
	return v.endpoint, nil
}
