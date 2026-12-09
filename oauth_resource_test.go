package mcpgrafana

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testOAuthToken = "user-access-token"

// fakeIssuer is an OpenID Connect provider that serves discovery and a
// userinfo endpoint accepting only testOAuthToken.
type fakeIssuer struct {
	*httptest.Server
	userinfoCalls  atomic.Int32
	discoveryCalls atomic.Int32
	issuer         string // overrides the issuer in discovery when set
	status         int    // overrides the userinfo status when set
	claims         map[string]any
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	f := &fakeIssuer{claims: map[string]any{"sub": "42", "preferred_username": "jane"}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			f.discoveryCalls.Add(1)
			issuer := f.URL
			if f.issuer != "" {
				issuer = f.issuer
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "userinfo_endpoint": f.URL + "/oauth/userinfo"})
		case "/oauth/userinfo":
			f.userinfoCalls.Add(1)
			if f.status != 0 {
				w.WriteHeader(f.status)
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+testOAuthToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(f.claims)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeIssuer) config() OAuthResourceConfig {
	return OAuthResourceConfig{
		Issuer:          f.URL,
		Resource:        "https://mcp.example.com/mcp",
		Scopes:          []string{"openid", "profile"},
		UserClaim:       "preferred_username",
		UserHeader:      "X-WEBAUTH-USER",
		IdentityHeaders: []string{"X-WEBAUTH-USER", "X-WEBAUTH-EMAIL"},
	}
}

// serveOAuth sends req through RequireOAuthUser and returns the response and
// the headers the next handler saw, or nil if it was not reached.
func serveOAuth(t *testing.T, cfg OAuthResourceConfig, req *http.Request) (*httptest.ResponseRecorder, http.Header) {
	t.Helper()
	mw, err := RequireOAuthUser(cfg, nil, nil)
	require.NoError(t, err)
	var seen http.Header
	rec := httptest.NewRecorder()
	mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
	})).ServeHTTP(rec, req)
	return rec, seen
}

func TestRequireOAuthUser_SetsUserAndStripsCredentials(t *testing.T) {
	f := newFakeIssuer(t)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+testOAuthToken)
	req.Header.Set("Cookie", "grafana_session=abc")
	req.Header.Set("X-Grafana-Service-Account-Token", "glsa_other")
	req.Header.Set("X-Grafana-API-Key", "glsa_other")
	req.Header.Add("X-WEBAUTH-USER", "admin")
	req.Header.Add("X-WEBAUTH-USER", "admin2")
	req.Header.Set("X-WEBAUTH-EMAIL", "admin@example.com")
	req.Header.Set("Traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")

	rec, seen := serveOAuth(t, f.config(), req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.NotNil(t, seen, "next handler must run")
	assert.Equal(t, []string{"jane"}, seen.Values("X-WEBAUTH-USER"), "client-sent values are replaced")
	for _, name := range []string{"Authorization", "Cookie", "X-Grafana-Service-Account-Token", "X-Grafana-API-Key", "X-WEBAUTH-EMAIL"} {
		assert.Empty(t, seen.Values(name), name)
	}
	assert.NotEmpty(t, seen.Get("Traceparent"), "unrelated headers are kept")
}

func TestRequireOAuthUser_Challenge(t *testing.T) {
	f := newFakeIssuer(t)
	cases := []struct {
		name          string
		authorization string
		wantError     bool
	}{
		{name: "no token", authorization: ""},
		{name: "not bearer", authorization: "Basic YWRtaW46YWRtaW4="},
		{name: "invalid token", authorization: "Bearer wrong", wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			rec, seen := serveOAuth(t, f.config(), req)

			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			assert.Nil(t, seen)
			challenge := rec.Header().Get("WWW-Authenticate")
			assert.Contains(t, challenge, `resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource/mcp"`)
			assert.Contains(t, challenge, `scope="openid profile"`)
			assert.Equal(t, tc.wantError, strings.Contains(challenge, `error="invalid_token"`), challenge)
		})
	}
}

func TestRequireOAuthUser_PreflightPassesThrough(t *testing.T) {
	f := newFakeIssuer(t)
	rec, seen := serveOAuth(t, f.config(), httptest.NewRequest(http.MethodOptions, "/mcp", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotNil(t, seen)
	assert.Zero(t, f.userinfoCalls.Load())
}

func TestRequireOAuthUser_IssuerFailureIsNotAChallenge(t *testing.T) {
	f := newFakeIssuer(t)
	f.status = http.StatusBadGateway
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+testOAuthToken)

	rec, seen := serveOAuth(t, f.config(), req)

	assert.Equal(t, http.StatusInternalServerError, rec.Code, "an outage must not send the client to sign in again")
	assert.Nil(t, seen)
	assert.NotContains(t, rec.Body.String(), testOAuthToken)
}

func TestUserinfoVerifier_ClaimErrors(t *testing.T) {
	cases := []struct {
		name   string
		claims map[string]any
	}{
		{name: "missing user claim", claims: map[string]any{"sub": "42"}},
		{name: "missing sub", claims: map[string]any{"preferred_username": "jane"}},
		{name: "user claim not a string", claims: map[string]any{"sub": "42", "preferred_username": 7}},
		{name: "user claim with a newline", claims: map[string]any{"sub": "42", "preferred_username": "jane\r\nX-Evil: 1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeIssuer(t)
			f.claims = tc.claims
			v, err := newUserinfoVerifier(f.URL, "preferred_username", []string{"openid", "profile"}, nil, nil)
			require.NoError(t, err)
			_, err = v.check(t.Context(), testOAuthToken)
			assert.Error(t, err)
		})
	}
}

func TestUserinfoVerifier_DiscoveryIssuerMismatch(t *testing.T) {
	f := newFakeIssuer(t)
	f.issuer = "https://evil.example.com"
	v, err := newUserinfoVerifier(f.URL, "preferred_username", []string{"openid", "profile"}, nil, nil)
	require.NoError(t, err)

	_, err = v.check(t.Context(), testOAuthToken)
	assert.ErrorContains(t, err, "does not match")
	assert.Zero(t, f.userinfoCalls.Load())
}

func TestUserinfoVerifier_CachesSuccessOnly(t *testing.T) {
	f := newFakeIssuer(t)
	v, err := newUserinfoVerifier(f.URL, "preferred_username", []string{"openid", "profile"}, nil, nil)
	require.NoError(t, err)
	now := time.Now()
	v.now = func() time.Time { return now }

	for range 3 {
		info, err := v.check(t.Context(), testOAuthToken)
		require.NoError(t, err)
		assert.Equal(t, "42", info.UserID)
		assert.Equal(t, "jane", info.Extra[oauthUserKey])
	}
	assert.Equal(t, int32(1), f.userinfoCalls.Load())
	assert.Equal(t, int32(1), f.discoveryCalls.Load(), "discovery runs once")

	for range 2 {
		_, err := v.check(t.Context(), "wrong")
		assert.Error(t, err)
	}
	assert.Equal(t, int32(3), f.userinfoCalls.Load(), "failures are not cached")

	now = now.Add(oauthUserinfoTTL)
	_, err = v.check(t.Context(), testOAuthToken)
	require.NoError(t, err)
	assert.Equal(t, int32(4), f.userinfoCalls.Load(), "an expired entry is checked again")
}

func TestUserinfoVerifier_FullCacheStillVerifies(t *testing.T) {
	f := newFakeIssuer(t)
	v, err := newUserinfoVerifier(f.URL, "preferred_username", []string{"openid", "profile"}, nil, nil)
	require.NoError(t, err)
	now := time.Now()
	v.now = func() time.Time { return now }
	for i := range oauthCacheMaxEntries {
		v.entries[[32]byte{byte(i), byte(i >> 8)}] = userinfoEntry{expires: now.Add(time.Hour)}
	}

	_, err = v.check(t.Context(), testOAuthToken)
	require.NoError(t, err)
	assert.Len(t, v.entries, oauthCacheMaxEntries, "a full cache is not grown")

	now = now.Add(2 * time.Hour)
	_, err = v.check(t.Context(), testOAuthToken)
	require.NoError(t, err)
	assert.Len(t, v.entries, 1, "expired entries are dropped when the cache is full")
}

func TestProtectedResourceMetadata(t *testing.T) {
	cases := map[string]string{
		"https://mcp.example.com/mcp":         "/.well-known/oauth-protected-resource/mcp",
		"https://mcp.example.com/grafana/mcp": "/.well-known/oauth-protected-resource/grafana/mcp",
		"https://mcp.example.com/mcp/":        "/.well-known/oauth-protected-resource/mcp",
		"https://mcp.example.com":             "/.well-known/oauth-protected-resource",
	}
	for resource, want := range cases {
		u, err := ParseOAuthResourceURL(resource)
		require.NoError(t, err)
		assert.Equal(t, want, ProtectedResourceMetadataPath(u), resource)
	}

	cfg := OAuthResourceConfig{Issuer: "https://gitlab.example.com", Resource: "https://mcp.example.com/mcp", Scopes: []string{"openid", "profile"}}
	rec := httptest.NewRecorder()
	ProtectedResourceMetadataHandler(cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, "https://mcp.example.com/mcp", got["resource"])
	assert.Equal(t, []any{"https://gitlab.example.com"}, got["authorization_servers"])
	assert.Equal(t, []any{"openid", "profile"}, got["scopes_supported"])
}

func TestParseOAuthResourceURL(t *testing.T) {
	for _, bad := range []string{"", "mcp.example.com/mcp", "ftp://mcp.example.com", "https:///mcp", "https://mcp.example.com/mcp?x=1", "https://mcp.example.com/mcp#x", "https://u:p@mcp.example.com/mcp"} {
		_, err := ParseOAuthResourceURL(bad)
		assert.Error(t, err, bad)
	}
	u, err := ParseOAuthResourceURL("https://mcp.example.com/mcp")
	require.NoError(t, err)
	assert.Equal(t, &url.URL{Scheme: "https", Host: "mcp.example.com", Path: "/mcp"}, u)
}

func TestRequireOAuthUser_InvalidConfig(t *testing.T) {
	f := newFakeIssuer(t)
	for name, mutate := range map[string]func(*OAuthResourceConfig){
		"bad resource": func(c *OAuthResourceConfig) { c.Resource = "/mcp" },
		"bad issuer":   func(c *OAuthResourceConfig) { c.Issuer = "gitlab" },
		"bad header":   func(c *OAuthResourceConfig) { c.UserHeader = "X User" },
		"empty claim":  func(c *OAuthResourceConfig) { c.UserClaim = "" },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := f.config()
			mutate(&cfg)
			_, err := RequireOAuthUser(cfg, nil, nil)
			assert.Error(t, err)
		})
	}
}

// The whole path: an MCP client with an access token calls a tool, and the
// request that reaches Grafana carries the verified user and no token.
func TestOAuthUserReachesGrafanaOverStreamableHTTP(t *testing.T) {
	f := newFakeIssuer(t)
	var grafanaSaw http.Header
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		grafanaSaw = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"login":"jane"}`))
	}))
	t.Cleanup(grafana.Close)
	clearSharedCredentialEnv(t)
	t.Setenv("GRAFANA_URL", grafana.URL)
	t.Setenv(grafanaForwardHeadersEnvVar, "X-WEBAUTH-USER")

	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "whoami"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		cfg := GrafanaConfigFromContext(ctx)
		var user struct {
			Login string `json:"login"`
		}
		if err := grafanaGetJSON(ctx, &cfg, "/api/user", &user); err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: user.Login}}}, nil, nil
	})
	s.AddReceivingMiddleware(GrafanaContextMiddleware(ComposedHTTPContextFunc(GrafanaConfig{})))
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	cfg := f.config()
	requireUser, err := RequireOAuthUser(cfg, nil, nil)
	require.NoError(t, err)
	ts := httptest.NewServer(requireUser(RequireUserCredentials(cfg.IdentityHeaders, nil)(handler)))
	t.Cleanup(ts.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: ts.URL,
		HTTPClient: &http.Client{Transport: withHeaders{
			"Authorization":  {"Bearer " + testOAuthToken},
			"X-Webauth-User": {"admin"},
		}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "whoami"})
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.NotNil(t, grafanaSaw)
	assert.Equal(t, []string{"jane"}, grafanaSaw.Values("X-Webauth-User"))
	assert.Empty(t, grafanaSaw.Get("Authorization"), "the access token must not reach Grafana")
}

// withHeaders adds its headers to every request, as an MCP client with a
// token, and a forged identity header, would send them.
type withHeaders http.Header

func (h withHeaders) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, vs := range h {
		req.Header[http.CanonicalHeaderKey(k)] = vs
	}
	return http.DefaultTransport.RoundTrip(req)
}
