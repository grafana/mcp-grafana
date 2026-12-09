package mcpgrafana

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testOAuthToken        = "user-access-token"
	testOAuthOtherToken   = "token-for-another-app"
	testOAuthClientID     = "mcp-grafana"
	testOAuthClientSecret = "introspection-secret"
	testOAuthResource     = "https://mcp.example.com/mcp"
)

// fakeIssuer is an authorization server with OpenID Connect discovery, RFC
// 7662 introspection and userinfo. testOAuthToken was issued to
// testOAuthClientID; testOAuthOtherToken to another client.
type fakeIssuer struct {
	*httptest.Server
	userinfoCalls      atomic.Int32
	introspectionCalls atomic.Int32
	discoveryCalls     atomic.Int32
	issuer             string         // overrides the issuer in discovery when set
	userinfoStatus     int            // overrides the userinfo status when set
	introspection      map[string]any // overrides the response for testOAuthToken when set
	claims             map[string]any
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	f := &fakeIssuer{claims: map[string]any{
		"sub": "42", "preferred_username": "jane", "email": "jane@example.com", "email_verified": true,
	}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			f.discoveryCalls.Add(1)
			issuer := f.URL
			if f.issuer != "" {
				issuer = f.issuer
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 issuer,
				"introspection_endpoint": f.URL + "/oauth/introspect",
				"userinfo_endpoint":      f.URL + "/oauth/userinfo",
			})
		case "/oauth/introspect":
			f.introspectionCalls.Add(1)
			if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(testOAuthClientID+":"+testOAuthClientSecret)) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			resp := map[string]any{"active": false}
			switch r.PostFormValue("token") {
			case testOAuthToken:
				resp = map[string]any{"active": true, "scope": "openid email", "client_id": testOAuthClientID, "exp": time.Now().Add(time.Hour).Unix()}
				if f.introspection != nil {
					resp = f.introspection
				}
			case testOAuthOtherToken:
				resp = map[string]any{"active": true, "scope": "openid email", "client_id": "other-app"}
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "/oauth/userinfo":
			f.userinfoCalls.Add(1)
			if f.userinfoStatus != 0 {
				w.WriteHeader(f.userinfoStatus)
				return
			}
			if tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); tok != testOAuthToken && tok != testOAuthOtherToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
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
		Resource:        testOAuthResource,
		Scopes:          []string{"openid"},
		UserClaim:       OAuthUserClaimSub,
		UserHeader:      "X-WEBAUTH-USER",
		IdentityHeaders: []string{"X-WEBAUTH-USER", "X-WEBAUTH-EMAIL"},
		ClientID:        testOAuthClientID,
		ClientSecret:    testOAuthClientSecret,
	}
}

func (f *fakeIssuer) verifier(t *testing.T, mutate ...func(*OAuthResourceConfig)) *tokenVerifier {
	t.Helper()
	cfg := f.config()
	for _, m := range mutate {
		m(&cfg)
	}
	v, err := newTokenVerifier(cfg, nil, nil)
	require.NoError(t, err)
	return v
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

func bearerRequest(token string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func TestRequireOAuthUser_SetsUserAndStripsCredentials(t *testing.T) {
	f := newFakeIssuer(t)
	req := bearerRequest(testOAuthToken)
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
	assert.Equal(t, []string{"42"}, seen.Values("X-WEBAUTH-USER"), "the user is the subject, and client-sent values are replaced")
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
		{name: "token for another client", authorization: "Bearer " + testOAuthOtherToken, wantError: true},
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
			assert.Contains(t, challenge, `scope="openid"`)
			assert.Equal(t, tc.wantError, strings.Contains(challenge, `error="invalid_token"`), challenge)
		})
	}
}

func TestRequireOAuthUser_UserinfoRejectionIsAChallenge(t *testing.T) {
	f := newFakeIssuer(t)
	f.userinfoStatus = http.StatusUnauthorized

	rec, seen := serveOAuth(t, f.config(), bearerRequest(testOAuthToken))

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Nil(t, seen)
	assert.Contains(t, rec.Header().Get("WWW-Authenticate"), `error="invalid_token"`)
}

func TestRequireOAuthUser_ExpiredTokenWithoutScopesIsInvalid(t *testing.T) {
	f := newFakeIssuer(t)
	f.introspection = map[string]any{"active": true, "scope": "profile", "client_id": testOAuthClientID, "exp": time.Now().Add(-time.Minute).Unix()}

	rec, seen := serveOAuth(t, f.config(), bearerRequest(testOAuthToken))

	assert.Equal(t, http.StatusUnauthorized, rec.Code, "an expired token needs a new token, not more scopes")
	assert.Nil(t, seen)
}

func TestRequireOAuthUser_ForgedHeaderWithoutToken(t *testing.T) {
	f := newFakeIssuer(t)
	req := bearerRequest("")
	req.Header.Set("X-WEBAUTH-USER", "admin")

	rec, seen := serveOAuth(t, f.config(), req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Nil(t, seen)
	assert.Zero(t, f.introspectionCalls.Load())
}

func TestRequireOAuthUser_ScopesComeFromTheIssuer(t *testing.T) {
	f := newFakeIssuer(t)
	cfg := f.config()
	cfg.Scopes = []string{"openid", "grafana"}

	rec, seen := serveOAuth(t, cfg, bearerRequest(testOAuthToken))

	assert.Equal(t, http.StatusForbidden, rec.Code, "the issuer granted openid email, not grafana")
	assert.Nil(t, seen)
	assert.Contains(t, rec.Header().Get("WWW-Authenticate"), `error="insufficient_scope"`)
	assert.Zero(t, f.userinfoCalls.Load(), "userinfo is not asked for a token without the scopes")
}

func TestRequireOAuthUser_PreflightPassesThrough(t *testing.T) {
	f := newFakeIssuer(t)
	rec, seen := serveOAuth(t, f.config(), httptest.NewRequest(http.MethodOptions, "/mcp", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotNil(t, seen)
	assert.Zero(t, f.introspectionCalls.Load())
}

func TestRequireOAuthUser_IssuerFailureIsNotAChallenge(t *testing.T) {
	f := newFakeIssuer(t)
	f.userinfoStatus = http.StatusBadGateway

	rec, seen := serveOAuth(t, f.config(), bearerRequest(testOAuthToken))

	assert.Equal(t, http.StatusInternalServerError, rec.Code, "an outage must not send the client to sign in again")
	assert.Nil(t, seen)
	assert.Equal(t, "token verification unavailable\n", rec.Body.String(), "the cause is logged, not sent to the client")
}

func TestTokenVerifier_IssuedForThisServer(t *testing.T) {
	cases := []struct {
		name   string
		resp   map[string]any
		wantOK bool
	}{
		{name: "client_id", resp: map[string]any{"active": true, "scope": "openid", "client_id": testOAuthClientID}, wantOK: true},
		{name: "azp", resp: map[string]any{"active": true, "scope": "openid", "azp": testOAuthClientID}, wantOK: true},
		{name: "aud is the resource", resp: map[string]any{"active": true, "scope": "openid", "client_id": "claude", "aud": testOAuthResource}, wantOK: true},
		{name: "aud array names the client", resp: map[string]any{"active": true, "scope": "openid", "client_id": "claude", "aud": []string{"account", testOAuthClientID}}, wantOK: true},
		{name: "another client", resp: map[string]any{"active": true, "scope": "openid", "client_id": "other", "aud": "account"}},
		{name: "no client or audience", resp: map[string]any{"active": true}},
		{name: "inactive", resp: map[string]any{"active": false, "client_id": testOAuthClientID}},
		{name: "subject differs from userinfo", resp: map[string]any{"active": true, "scope": "openid", "client_id": testOAuthClientID, "sub": "7"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeIssuer(t)
			f.introspection = tc.resp
			_, err := f.verifier(t).check(t.Context(), testOAuthToken)
			if tc.wantOK {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, "invalid token")
			}
		})
	}
}

func TestTokenVerifier_IntrospectionFormats(t *testing.T) {
	t.Run("fractional exp", func(t *testing.T) {
		f := newFakeIssuer(t)
		f.introspection = map[string]any{"active": true, "scope": "openid", "client_id": testOAuthClientID, "exp": float64(time.Now().Add(time.Hour).Unix()) + 0.5}
		info, err := f.verifier(t).check(t.Context(), testOAuthToken)
		require.NoError(t, err)
		assert.False(t, info.Expiration.IsZero())
	})
	t.Run("malformed aud is a server error", func(t *testing.T) {
		f := newFakeIssuer(t)
		f.introspection = map[string]any{"active": true, "scope": "openid", "aud": 42}
		_, err := f.verifier(t).check(t.Context(), testOAuthToken)
		require.Error(t, err)
		assert.NotErrorIs(t, err, auth.ErrInvalidToken)
	})
	t.Run("already expired is not cached", func(t *testing.T) {
		f := newFakeIssuer(t)
		f.introspection = map[string]any{"active": true, "scope": "openid", "client_id": testOAuthClientID, "exp": time.Now().Add(-time.Minute).Unix()}
		v := f.verifier(t)
		_, err := v.check(t.Context(), testOAuthToken)
		require.NoError(t, err)
		assert.Empty(t, v.entries)
	})
}

func TestTokenVerifier_WrongClientSecretIsAServerError(t *testing.T) {
	f := newFakeIssuer(t)
	v := f.verifier(t, func(c *OAuthResourceConfig) { c.ClientSecret = "wrong" })

	_, err := v.check(t.Context(), testOAuthToken)

	require.Error(t, err)
	assert.NotContains(t, err.Error(), "invalid token", "the client must not be told to sign in again")
	assert.NotContains(t, err.Error(), "wrong", "the secret is never in an error")
}

func TestTokenVerifier_UserClaim(t *testing.T) {
	cases := []struct {
		name    string
		claim   string
		claims  map[string]any
		want    string
		wantErr string
	}{
		{name: "sub", claim: OAuthUserClaimSub, claims: map[string]any{"sub": "42", "preferred_username": "admin"}, want: "42"},
		{name: "verified email", claim: OAuthUserClaimEmail, claims: map[string]any{"sub": "42", "email": "jane@example.com", "email_verified": true}, want: "jane@example.com"},
		{name: "verified email as a string", claim: OAuthUserClaimEmail, claims: map[string]any{"sub": "42", "email": "jane@example.com", "email_verified": "true"}, want: "jane@example.com"},
		{name: "unverified email", claim: OAuthUserClaimEmail, claims: map[string]any{"sub": "42", "email": "admin@example.com", "email_verified": false}, wantErr: "not verified"},
		{name: "email without verification", claim: OAuthUserClaimEmail, claims: map[string]any{"sub": "42", "email": "admin@example.com"}, wantErr: "not verified"},
		{name: "no email", claim: OAuthUserClaimEmail, claims: map[string]any{"sub": "42"}, wantErr: "no email"},
		{name: "no sub", claim: OAuthUserClaimSub, claims: map[string]any{"email": "jane@example.com"}, wantErr: "no sub"},
		{name: "sub not a string", claim: OAuthUserClaimSub, claims: map[string]any{"sub": 42}, wantErr: "no sub"},
		{name: "sub with a newline", claim: OAuthUserClaimSub, claims: map[string]any{"sub": "42\r\nX-Evil: 1"}, wantErr: "cannot be sent in a header"},
		{name: "email with padding", claim: OAuthUserClaimEmail, claims: map[string]any{"sub": "42", "email": " admin@example.com", "email_verified": true}, wantErr: "cannot be sent in a header"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeIssuer(t)
			f.claims = tc.claims
			info, err := f.verifier(t, func(c *OAuthResourceConfig) {
				c.UserClaim = tc.claim
				c.Scopes = []string{"openid", "email"}
			}).check(t.Context(), testOAuthToken)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				assert.ErrorIs(t, err, auth.ErrInvalidToken, "a token that names no usable user gets a challenge, not 500")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, info.Extra[oauthUserKey])
		})
	}
}

func TestNewTokenVerifier_RefusesMutableClaims(t *testing.T) {
	f := newFakeIssuer(t)
	for _, claim := range []string{"preferred_username", "nickname", "name", ""} {
		cfg := f.config()
		cfg.UserClaim = claim
		_, err := newTokenVerifier(cfg, nil, nil)
		assert.Error(t, err, claim)
	}
}

func TestTokenVerifier_DiscoveryChecks(t *testing.T) {
	t.Run("issuer mismatch", func(t *testing.T) {
		f := newFakeIssuer(t)
		f.issuer = "https://evil.example.com"
		_, err := f.verifier(t).check(t.Context(), testOAuthToken)
		assert.ErrorContains(t, err, "does not match")
		assert.Zero(t, f.introspectionCalls.Load())
		assert.Zero(t, f.userinfoCalls.Load())
	})

	t.Run("cleartext endpoint", func(t *testing.T) {
		issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 "http://" + r.Host,
				"introspection_endpoint": "http://evil.example.com/introspect",
				"userinfo_endpoint":      "http://" + r.Host + "/userinfo",
			})
		}))
		t.Cleanup(issuer.Close)
		cfg := newFakeIssuer(t).config()
		cfg.Issuer = issuer.URL
		v, err := newTokenVerifier(cfg, nil, nil)
		require.NoError(t, err)
		_, err = v.check(t.Context(), testOAuthToken)
		assert.ErrorContains(t, err, "must use https")
	})

	t.Run("redirect is not followed", func(t *testing.T) {
		f := newFakeIssuer(t)
		redirecting := httptest.NewServer(http.RedirectHandler(f.URL+"/.well-known/openid-configuration", http.StatusFound))
		t.Cleanup(redirecting.Close)
		f.issuer = redirecting.URL
		v := f.verifier(t, func(c *OAuthResourceConfig) { c.Issuer = redirecting.URL })
		_, err := v.check(t.Context(), testOAuthToken)
		assert.ErrorContains(t, err, "HTTP 302")
		assert.Zero(t, f.discoveryCalls.Load(), "the redirect target must not be asked")
	})

	t.Run("failure is retried", func(t *testing.T) {
		f := newFakeIssuer(t)
		f.issuer = "https://evil.example.com"
		v := f.verifier(t)
		_, err := v.check(t.Context(), testOAuthToken)
		require.Error(t, err)
		f.issuer = ""
		_, err = v.check(t.Context(), testOAuthToken)
		assert.NoError(t, err)
		assert.Equal(t, int32(2), f.discoveryCalls.Load())
	})
}

func TestTokenVerifier_ConcurrentChecksAreCapped(t *testing.T) {
	release := make(chan struct{})
	var inFlight, peak atomic.Int32
	f := newFakeIssuer(t)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"active":false}`))
	}))
	t.Cleanup(slow.Close)
	v := f.verifier(t)
	v.meta = &issuerMetadata{introspection: slow.URL, userinfo: slow.URL}

	done := make(chan struct{})
	for i := range 3 * oauthMaxConcurrentChecks {
		go func() {
			_, _ = v.check(context.Background(), fmt.Sprintf("junk-%d", i))
			done <- struct{}{}
		}()
	}
	require.Eventually(t, func() bool { return inFlight.Load() == oauthMaxConcurrentChecks }, 5*time.Second, 10*time.Millisecond)
	close(release)
	for range 3 * oauthMaxConcurrentChecks {
		<-done
	}
	assert.Equal(t, int32(oauthMaxConcurrentChecks), peak.Load())
}

func TestTokenVerifier_Cache(t *testing.T) {
	f := newFakeIssuer(t)
	v := f.verifier(t)
	now := time.Now()
	v.now = func() time.Time { return now }

	for range 3 {
		info, err := v.check(t.Context(), testOAuthToken)
		require.NoError(t, err)
		assert.Equal(t, "42", info.UserID)
		assert.Equal(t, []string{"openid", "email"}, info.Scopes)
	}
	assert.Equal(t, int32(1), f.introspectionCalls.Load())
	assert.Equal(t, int32(1), f.userinfoCalls.Load())
	assert.Equal(t, int32(1), f.discoveryCalls.Load(), "discovery runs once")

	for range 2 {
		_, err := v.check(t.Context(), "wrong")
		assert.Error(t, err)
	}
	assert.Equal(t, int32(3), f.introspectionCalls.Load(), "failures are not cached")

	now = now.Add(oauthTokenTTL)
	_, err := v.check(t.Context(), testOAuthToken)
	require.NoError(t, err)
	assert.Equal(t, int32(4), f.introspectionCalls.Load(), "an expired entry is checked again")
}

func TestTokenVerifier_CacheEndsAtTokenExpiry(t *testing.T) {
	f := newFakeIssuer(t)
	now := time.Now().Truncate(time.Second)
	f.introspection = map[string]any{"active": true, "scope": "openid", "client_id": testOAuthClientID, "exp": now.Add(10 * time.Second).Unix()}
	v := f.verifier(t)
	v.now = func() time.Time { return now }

	_, err := v.check(t.Context(), testOAuthToken)
	require.NoError(t, err)
	now = now.Add(10 * time.Second)
	_, _ = v.check(t.Context(), testOAuthToken)
	assert.Equal(t, int32(2), f.introspectionCalls.Load(), "the entry ends when the token does, before oauthTokenTTL")
}

func TestTokenVerifier_ScopeRejectionEndsAtTokenExpiry(t *testing.T) {
	f := newFakeIssuer(t)
	now := time.Now().Truncate(time.Second)
	f.introspection = map[string]any{"active": true, "scope": "profile", "client_id": testOAuthClientID, "exp": now.Add(10 * time.Second).Unix()}
	v := f.verifier(t)

	info, err := v.check(t.Context(), testOAuthToken)
	require.NoError(t, err)
	assert.Empty(t, info.UserID)
	assert.Equal(t, now.Add(10*time.Second), info.Expiration, "so an expired token gets 401, not 403")
	assert.Zero(t, f.userinfoCalls.Load())
}

func TestTokenVerifier_FullCacheStillVerifies(t *testing.T) {
	f := newFakeIssuer(t)
	f.introspection = map[string]any{"active": true, "scope": "openid", "client_id": testOAuthClientID, "exp": time.Now().Add(24 * time.Hour).Unix()}
	v := f.verifier(t)
	now := time.Now()
	v.now = func() time.Time { return now }
	for i := range oauthCacheMaxEntries {
		v.entries[[32]byte{byte(i), byte(i >> 8)}] = tokenEntry{expires: now.Add(time.Hour)}
	}

	_, err := v.check(t.Context(), testOAuthToken)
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

	cfg := OAuthResourceConfig{Issuer: "https://gitlab.example.com", Resource: testOAuthResource, Scopes: []string{"openid", "email"}}
	rec := httptest.NewRecorder()
	ProtectedResourceMetadataHandler(cfg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, testOAuthResource, got["resource"])
	assert.Equal(t, []any{"https://gitlab.example.com"}, got["authorization_servers"])
	assert.Equal(t, []any{"openid", "email"}, got["scopes_supported"])
}

func TestParseOAuthResourceURL(t *testing.T) {
	for _, bad := range []string{
		"", "mcp.example.com/mcp", "ftp://mcp.example.com", "https:///mcp",
		"http://mcp.example.com/mcp", "http://10.0.0.1/mcp", "http://foo.localhost/mcp", "http://localhost.example.com/mcp", "http://0.0.0.0/mcp",
		"https://mcp.example.com/mcp?x=1", "https://mcp.example.com/mcp#x", "https://u:p@mcp.example.com/mcp",
	} {
		_, err := ParseOAuthResourceURL(bad)
		assert.Error(t, err, bad)
	}
	for _, good := range []string{"https://mcp.example.com/mcp", "http://localhost:8000/mcp", "http://127.0.0.1:8000/mcp", "http://[::1]:8000/mcp"} {
		_, err := ParseOAuthResourceURL(good)
		assert.NoError(t, err, good)
	}
	u, err := ParseOAuthResourceURL("https://mcp.example.com/mcp")
	require.NoError(t, err)
	assert.Equal(t, &url.URL{Scheme: "https", Host: "mcp.example.com", Path: "/mcp"}, u)
}

func TestRequireOAuthUser_InvalidConfig(t *testing.T) {
	f := newFakeIssuer(t)
	for name, mutate := range map[string]func(*OAuthResourceConfig){
		"bad resource":     func(c *OAuthResourceConfig) { c.Resource = "/mcp" },
		"cleartext issuer": func(c *OAuthResourceConfig) { c.Issuer = "http://gitlab.example.com" },
		"bad header":       func(c *OAuthResourceConfig) { c.UserHeader = "X User" },
		"mutable claim":    func(c *OAuthResourceConfig) { c.UserClaim = "preferred_username" },
		"no client id":     func(c *OAuthResourceConfig) { c.ClientID = "" },
		"no client secret": func(c *OAuthResourceConfig) { c.ClientSecret = "" },
		"no openid scope":  func(c *OAuthResourceConfig) { c.Scopes = []string{"email"} },
		"email claim without email scope": func(c *OAuthResourceConfig) {
			c.UserClaim = OAuthUserClaimEmail
			c.Scopes = []string{"openid"}
		},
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
	cfg.UserClaim = OAuthUserClaimEmail
	cfg.Scopes = []string{"openid", "email"}
	requireUser, err := RequireOAuthUser(cfg, nil, nil)
	require.NoError(t, err)
	ts := httptest.NewServer(requireUser(RequireUserCredentials(cfg.IdentityHeaders, nil)(handler)))
	t.Cleanup(ts.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: ts.URL,
		HTTPClient: &http.Client{Transport: withHeaders{
			"Authorization":  {"Bearer " + testOAuthToken},
			"X-Webauth-User": {"admin@example.com"},
		}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "whoami"})
	require.NoError(t, err)
	require.False(t, res.IsError)
	require.NotNil(t, grafanaSaw)
	assert.Equal(t, []string{"jane@example.com"}, grafanaSaw.Values("X-Webauth-User"))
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
