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
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/net/http/httpguts"
	"golang.org/x/sync/singleflight"
)

const (
	// oauthTokenTTL bounds how long a verified token is trusted without asking
	// the authorization server again. It is also how long a revoked token
	// keeps working.
	oauthTokenTTL = time.Minute
	// oauthCacheMaxEntries caps the verified-token cache. Expired entries are
	// dropped when it is full; if it is still full, new tokens are verified
	// on every request until entries expire.
	oauthCacheMaxEntries = 10000
	// oauthResponseLimit caps the metadata, introspection and userinfo
	// responses read.
	oauthResponseLimit = 1 << 20
	oauthHTTPTimeout   = 10 * time.Second
	// oauthMaxConcurrentChecks caps the checks in flight at the issuer, so a
	// flood of junk tokens cannot exhaust the issuer's rate limit for this
	// server's client.
	oauthMaxConcurrentChecks = 16
)

// errVerifierUnavailable is what a client sees when a token cannot be checked.
// The cause is logged; it is not sent to the unauthenticated client.
var errVerifierUnavailable = errors.New("token verification unavailable")

// The claims that may name the Grafana user. Both are bound to one account
// at the authorization server: sub never changes, and an email counts only
// when the server reports it as verified. Mutable claims such as
// preferred_username are refused, because a user who renames themselves
// would take over the Grafana user with that login.
const (
	OAuthUserClaimSub   = "sub"
	OAuthUserClaimEmail = "email"
)

// OAuthResourceConfig configures the OAuth resource server mode. The server
// accepts access tokens from Issuer that were issued for this server, and
// passes the user to Grafana in UserHeader for Grafana's auth proxy. The
// access token itself never reaches Grafana.
type OAuthResourceConfig struct {
	// Issuer is the authorization server's issuer identifier.
	Issuer string
	// Resource is the public URL of the MCP endpoint, as clients reach it.
	Resource string
	// Scopes the token must have been granted. They are also advertised to
	// clients in the challenge and the protected resource metadata.
	Scopes []string
	// UserClaim names the Grafana user: OAuthUserClaimSub or OAuthUserClaimEmail.
	UserClaim string
	// UserHeader is the header Grafana's auth proxy reads the user from.
	UserHeader string
	// IdentityHeaders are headers that identify the user to Grafana.
	// Client-sent values are removed before UserHeader is set.
	IdentityHeaders []string
	// ClientID and ClientSecret authenticate this server at the token
	// introspection endpoint (RFC 7662). A token is accepted only if
	// introspection shows it was issued for this server: its aud names
	// Resource or ClientID, or its client_id or azp is ClientID.
	ClientID     string
	ClientSecret string
}

// ParseOAuthResourceURL checks that raw is an absolute URL with a host and no
// query, fragment or userinfo, as RFC 9728 requires for a resource and RFC
// 8414 for an issuer. It must use https; http is accepted only for a
// loopback host, where nothing can sit on the path.
func ParseOAuthResourceURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%q: no host", raw)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && isLoopbackHost(u.Hostname()):
	default:
		return nil, fmt.Errorf("%q: must use https (http only for a loopback host)", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("%q: must not have a query, fragment or userinfo", raw)
	}
	return u, nil
}

// isLoopbackHost reports whether host is localhost or a loopback IP literal.
// Subdomains of localhost are not accepted, because a resolver may send them
// to the network.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
// protected resource metadata, so MCP clients can start the OAuth flow, and a
// token without the required scopes with 403. For a valid token it removes
// Authorization, Cookie, the Grafana token headers and the identity headers
// the client sent, and sets UserHeader to the user. A nil client uses one
// with a 10s timeout; either way redirects are not followed. A nil logger
// uses slog.Default().
func RequireOAuthUser(cfg OAuthResourceConfig, client *http.Client, logger *slog.Logger) (func(http.Handler) http.Handler, error) {
	resource, err := ParseOAuthResourceURL(cfg.Resource)
	if err != nil {
		return nil, fmt.Errorf("oauth resource: %w", err)
	}
	if !httpguts.ValidHeaderFieldName(cfg.UserHeader) {
		return nil, fmt.Errorf("oauth user header %q is not a valid header name", cfg.UserHeader)
	}
	v, err := newTokenVerifier(cfg, client, logger)
	if err != nil {
		return nil, err
	}
	metadataURL := resource.Scheme + "://" + resource.Host + ProtectedResourceMetadataPath(resource)
	requireToken := auth.RequireBearerToken(v.verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: metadataURL,
		// Checked against the scopes introspection reports, and sent in the
		// challenge, which clients use to pick the scopes to request.
		Scopes: cfg.Scopes,
		// RFC 7662 makes exp optional. The verifier asks again after
		// oauthTokenTTL either way.
		AllowMissingExpiration: true,
	})
	strip := make([]string, 0, len(grafanaAuthHeaders)+len(cfg.IdentityHeaders)+2)
	strip = append(strip, grafanaAuthHeaders...)
	strip = append(strip, grafanaServiceAccountTokenHeader, grafanaAPIKeyHeader)
	strip = append(strip, cfg.IdentityHeaders...)

	return func(next http.Handler) http.Handler {
		setUser := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, _ := auth.TokenInfoFromContext(r.Context()).Extra[oauthUserKey].(string)
			if user == "" {
				// Not reachable: a token with the scopes always has a user.
				http.Error(w, errVerifierUnavailable.Error(), http.StatusInternalServerError)
				return
			}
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

// tokenVerifier checks access tokens with the issuer. Token introspection
// (RFC 7662) proves the token is active, was issued for this server and
// carries its scopes; the OpenID Connect userinfo endpoint then names the
// user. Both work for opaque tokens, such as GitLab's, as well as JWTs.
type tokenVerifier struct {
	cfg    OAuthResourceConfig
	client *http.Client
	logger *slog.Logger

	metaMu     sync.Mutex
	meta       *issuerMetadata
	metaFlight singleflight.Group

	slots chan struct{}

	mu      sync.Mutex
	entries map[[sha256.Size]byte]tokenEntry
	flight  singleflight.Group
	now     func() time.Time
}

type issuerMetadata struct {
	introspection string
	userinfo      string
}

type tokenEntry struct {
	info    *auth.TokenInfo
	expires time.Time
}

func newTokenVerifier(cfg OAuthResourceConfig, client *http.Client, logger *slog.Logger) (*tokenVerifier, error) {
	if _, err := ParseOAuthResourceURL(cfg.Issuer); err != nil {
		return nil, fmt.Errorf("oauth issuer: %w", err)
	}
	if cfg.UserClaim != OAuthUserClaimSub && cfg.UserClaim != OAuthUserClaimEmail {
		return nil, fmt.Errorf("oauth user claim %q is not supported; use %s or %s", cfg.UserClaim, OAuthUserClaimSub, OAuthUserClaimEmail)
	}
	if !slices.Contains(cfg.Scopes, "openid") {
		return nil, errors.New("oauth scopes must include openid, which the userinfo endpoint requires")
	}
	if cfg.UserClaim == OAuthUserClaimEmail && !slices.Contains(cfg.Scopes, "email") {
		return nil, errors.New("oauth scopes must include email when the user claim is email")
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, errors.New("oauth client ID and secret are required for token introspection")
	}
	if client == nil {
		client = &http.Client{Timeout: oauthHTTPTimeout}
	}
	// The issuer's answers decide who the user is, so never let a redirect
	// substitute another server's answer. A copy keeps the caller's client as
	// it was.
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if logger == nil {
		logger = slog.Default()
	}
	return &tokenVerifier{
		cfg:     cfg,
		client:  &noRedirect,
		logger:  logger,
		entries: make(map[[sha256.Size]byte]tokenEntry),
		slots:   make(chan struct{}, oauthMaxConcurrentChecks),
		now:     time.Now,
	}, nil
}

// verify is an auth.TokenVerifier. Failures are logged with request metadata
// only, never the token.
func (v *tokenVerifier) verify(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
	info, err := v.check(ctx, token)
	switch {
	case errors.Is(err, auth.ErrInvalidToken):
		v.logger.Warn("Rejected request with an invalid OAuth access token",
			"remote_addr", r.RemoteAddr, "method", r.Method, "path", r.URL.Path, "reason", err)
	case err != nil:
		v.logger.Error("Could not verify OAuth access token", "issuer", v.cfg.Issuer, "error", err)
		return nil, errVerifierUnavailable
	}
	return info, err
}

// check returns the token's info from the cache or the issuer. Only
// successful checks are cached, keyed by the token's SHA-256 so the cache
// never holds a token.
func (v *tokenVerifier) check(ctx context.Context, token string) (*auth.TokenInfo, error) {
	key := sha256.Sum256([]byte(token))
	if info, ok := v.cached(key); ok {
		return info, nil
	}
	res, err, _ := v.flight.Do(string(key[:]), func() (any, error) {
		if info, ok := v.cached(key); ok {
			return info, nil
		}
		// A canceled client request must not fail the others in the flight,
		// but the flight still ends, whatever client the caller passed.
		ctx = context.WithoutCancel(ctx)
		wait := time.NewTimer(oauthHTTPTimeout)
		defer wait.Stop()
		select {
		case v.slots <- struct{}{}:
			defer func() { <-v.slots }()
		case <-wait.C:
			return nil, errors.New("too many token checks in flight")
		}
		ctx, cancel := context.WithTimeout(ctx, oauthHTTPTimeout)
		defer cancel()
		info, err := v.fetch(ctx, token)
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

func (v *tokenVerifier) cached(key [sha256.Size]byte) (*auth.TokenInfo, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	e, ok := v.entries[key]
	if !ok || !v.now().Before(e.expires) {
		return nil, false
	}
	return e.info, true
}

func (v *tokenVerifier) store(key [sha256.Size]byte, info *auth.TokenInfo) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	expires := now.Add(oauthTokenTTL)
	if !info.Expiration.IsZero() && info.Expiration.Before(expires) {
		expires = info.Expiration
	}
	if !now.Before(expires) {
		return
	}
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
	v.entries[key] = tokenEntry{info: info, expires: expires}
}

func (v *tokenVerifier) fetch(ctx context.Context, token string) (*auth.TokenInfo, error) {
	meta, err := v.metadata(ctx)
	if err != nil {
		return nil, err
	}
	in, err := v.introspect(ctx, meta.introspection, token)
	if err != nil {
		return nil, err
	}
	info := &auth.TokenInfo{Scopes: strings.Fields(in.Scope)}
	if in.Exp > 0 {
		info.Expiration = time.Unix(int64(in.Exp), 0)
	}
	if !hasAll(info.Scopes, v.cfg.Scopes) {
		// Without the scopes, userinfo may lack the user claim. Return
		// the granted scopes only, so RequireBearerToken answers 403
		// insufficient_scope and the client can ask for them.
		return info, nil
	}
	sub, user, err := v.userinfo(ctx, meta.userinfo, token)
	if err != nil {
		return nil, err
	}
	if in.Sub != "" && in.Sub != sub {
		return nil, fmt.Errorf("%w: introspection and userinfo name different subjects", auth.ErrInvalidToken)
	}
	info.UserID = sub
	info.Extra = map[string]any{oauthUserKey: user}
	return info, nil
}

func hasAll(granted, required []string) bool {
	for _, s := range required {
		if !slices.Contains(granted, s) {
			return false
		}
	}
	return true
}

// introspection is the part of an RFC 7662 response the verifier reads.
type introspection struct {
	Active   bool     `json:"active"`
	Scope    string   `json:"scope"`
	ClientID string   `json:"client_id"`
	Azp      string   `json:"azp"`
	Sub      string   `json:"sub"`
	Exp      float64  `json:"exp"` // a NumericDate, which may have a fraction
	Aud      audience `json:"aud"`
}

// audience is a JWT-style aud: a string or an array of strings.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*a = audience{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return fmt.Errorf("aud is neither a string nor an array of strings")
	}
	*a = many
	return nil
}

// introspect asks the issuer whether token is active and was issued for this
// server.
func (v *tokenVerifier) introspect(ctx context.Context, endpoint, token string) (*introspection, error) {
	form := url.Values{"token": {token}, "token_type_hint": {"access_token"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// RFC 6749 §2.3.1: both parts are form-encoded before basic auth.
	req.SetBasicAuth(url.QueryEscape(v.cfg.ClientID), url.QueryEscape(v.cfg.ClientSecret))
	var in introspection
	if err := v.getJSON(req, "introspection", &in); err != nil {
		// A 401 here rejects this server's client credentials, not the token.
		return nil, err
	}
	if !in.Active {
		return nil, fmt.Errorf("%w: not active", auth.ErrInvalidToken)
	}
	if !v.issuedForThisServer(&in) {
		return nil, fmt.Errorf("%w: issued for another client or resource", auth.ErrInvalidToken)
	}
	return &in, nil
}

// issuedForThisServer reports whether the audience or the client the token
// was issued to names this server.
func (v *tokenVerifier) issuedForThisServer(in *introspection) bool {
	return slices.Contains(in.Aud, v.cfg.Resource) ||
		slices.Contains(in.Aud, v.cfg.ClientID) ||
		in.ClientID == v.cfg.ClientID ||
		in.Azp == v.cfg.ClientID
}

// userinfo returns the subject and the Grafana user for token.
func (v *tokenVerifier) userinfo(ctx context.Context, endpoint, token string) (sub, user string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	var claims map[string]any
	if err := v.getJSON(req, "userinfo", &claims); err != nil {
		if errors.Is(err, errUnauthorized) {
			return "", "", fmt.Errorf("%w: userinfo rejected it", auth.ErrInvalidToken)
		}
		return "", "", err
	}
	sub, _ = claims["sub"].(string)
	if sub == "" {
		return "", "", fmt.Errorf("%w: userinfo has no sub claim", auth.ErrInvalidToken)
	}
	user = sub
	if v.cfg.UserClaim == OAuthUserClaimEmail {
		user, _ = claims["email"].(string)
		if user == "" {
			return "", "", fmt.Errorf("%w: userinfo has no email claim", auth.ErrInvalidToken)
		}
		if !emailVerified(claims["email_verified"]) {
			return "", "", fmt.Errorf("%w: email is not verified", auth.ErrInvalidToken)
		}
	}
	if !httpguts.ValidHeaderFieldValue(user) || user != strings.TrimSpace(user) {
		return "", "", fmt.Errorf("%w: userinfo %s claim cannot be sent in a header", auth.ErrInvalidToken, v.cfg.UserClaim)
	}
	return sub, user, nil
}

// emailVerified accepts a JSON true, and the string "true" that some
// providers send.
func emailVerified(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return b == "true"
	}
	return false
}

// metadata discovers the introspection and userinfo endpoints once (OpenID
// Connect Discovery 1.0). Nothing is kept after a failure, so it is retried
// on the next request and the server starts even while the authorization
// server is down.
func (v *tokenVerifier) metadata(ctx context.Context) (*issuerMetadata, error) {
	v.metaMu.Lock()
	meta := v.meta
	v.metaMu.Unlock()
	if meta != nil {
		return meta, nil
	}
	res, err, _ := v.metaFlight.Do("", func() (any, error) {
		meta, err := v.discover(ctx)
		if err != nil {
			return nil, err
		}
		v.metaMu.Lock()
		v.meta = meta
		v.metaMu.Unlock()
		return meta, nil
	})
	if err != nil {
		return nil, err
	}
	return res.(*issuerMetadata), nil
}

func (v *tokenVerifier) discover(ctx context.Context) (*issuerMetadata, error) {
	discovery := strings.TrimSuffix(v.cfg.Issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discovery, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	var doc struct {
		Issuer                string `json:"issuer"`
		IntrospectionEndpoint string `json:"introspection_endpoint"`
		UserinfoEndpoint      string `json:"userinfo_endpoint"`
	}
	if err := v.getJSON(req, "openid discovery", &doc); err != nil {
		return nil, err
	}
	// OpenID Connect Discovery 1.0 §4.3: the issuer must match exactly.
	if doc.Issuer != v.cfg.Issuer {
		return nil, fmt.Errorf("openid discovery issuer %q does not match %q", doc.Issuer, v.cfg.Issuer)
	}
	if _, err := ParseOAuthResourceURL(doc.IntrospectionEndpoint); err != nil {
		return nil, fmt.Errorf("openid discovery introspection_endpoint: %w", err)
	}
	if _, err := ParseOAuthResourceURL(doc.UserinfoEndpoint); err != nil {
		return nil, fmt.Errorf("openid discovery userinfo_endpoint: %w", err)
	}
	v.logger.Debug("Discovered OAuth endpoints", "issuer", v.cfg.Issuer,
		"introspection_endpoint", doc.IntrospectionEndpoint, "userinfo_endpoint", doc.UserinfoEndpoint)
	return &issuerMetadata{introspection: doc.IntrospectionEndpoint, userinfo: doc.UserinfoEndpoint}, nil
}

// errUnauthorized marks a 401 or 403 from the issuer.
var errUnauthorized = errors.New("unauthorized")

// getJSON sends req and decodes a 200 application/json response into out.
// Errors name the step and the status, never request credentials.
func (v *tokenVerifier) getJSON(req *http.Request, step string, out any) error {
	resp, err := v.client.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			// url.Error repeats the URL, which is fine, and the cause.
			return fmt.Errorf("%s request failed: %w", step, uerr.Err)
		}
		return fmt.Errorf("%s request failed: %w", step, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%s returned HTTP %d: %w", step, resp.StatusCode, errUnauthorized)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%s returned HTTP %d", step, resp.StatusCode)
	}
	// A signed (application/jwt) response is not supported.
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mt != "application/json" {
		return fmt.Errorf("%s returned %q, want application/json", step, mt)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, oauthResponseLimit)).Decode(out); err != nil {
		return fmt.Errorf("decoding %s: %w", step, err)
	}
	return nil
}
