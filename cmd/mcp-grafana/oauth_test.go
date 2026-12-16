package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func oauthOn() callerAuthConfig {
	return callerAuthConfig{
		requireUserCredentials: true,
		userIdentityHeaders:    "X-Webauth-User",
		oauth: oauthConfig{
			issuer:       "https://gitlab.example.com",
			resource:     "https://grafana.example.com/mcp",
			userClaim:    "sub",
			userHeader:   "X-WEBAUTH-USER",
			clientID:     "mcp-grafana",
			clientSecret: "introspection-secret",
		},
	}
}

func TestValidateOAuthMode(t *testing.T) {
	none := callerCredential{header: "Authorization"}
	assert.NoError(t, callerAuthConfig{}.validateOAuthMode(none, mcpgrafana.GrafanaConfig{}), "off is a no-op")
	assert.NoError(t, oauthOn().validateOAuthMode(none, mcpgrafana.GrafanaConfig{}))

	cases := []struct {
		name   string
		mutate func(*callerAuthConfig)
		caller callerCredential
		gc     mcpgrafana.GrafanaConfig
		want   string
	}{
		{name: "resource without issuer", mutate: func(ca *callerAuthConfig) { ca.oauth.issuer = "" }, want: "needs --oauth-issuer"},
		{name: "missing resource", mutate: func(ca *callerAuthConfig) { ca.oauth.resource = "" }, want: "needs --oauth-resource"},
		{name: "relative resource", mutate: func(ca *callerAuthConfig) { ca.oauth.resource = "/mcp" }, want: "invalid --oauth-resource"},
		{name: "issuer without scheme", mutate: func(ca *callerAuthConfig) { ca.oauth.issuer = "gitlab.example.com" }, want: "invalid --oauth-issuer"},
		{name: "empty claim", mutate: func(ca *callerAuthConfig) { ca.oauth.userClaim = " " }, want: "--oauth-user-claim"},
		{name: "mutable claim", mutate: func(ca *callerAuthConfig) { ca.oauth.userClaim = "preferred_username" }, want: "preferred_username"},
		{name: "email claim without email scope", mutate: func(ca *callerAuthConfig) {
			ca.oauth.userClaim = "email"
			ca.oauth.scopes = "openid"
		}, want: "must include email"},
		{name: "cleartext issuer", mutate: func(ca *callerAuthConfig) { ca.oauth.issuer = "http://gitlab.example.com" }, want: "invalid --oauth-issuer"},
		{name: "cleartext resource", mutate: func(ca *callerAuthConfig) { ca.oauth.resource = "http://grafana.example.com/mcp" }, want: "invalid --oauth-resource"},
		{name: "no client id", mutate: func(ca *callerAuthConfig) { ca.oauth.clientID = "" }, want: "--oauth-client-id"},
		{name: "no client secret", mutate: func(ca *callerAuthConfig) { ca.oauth.clientSecret = "" }, want: oauthClientSecretEnvVar},
		{name: "per-user mode off", mutate: func(ca *callerAuthConfig) { ca.requireUserCredentials = false }, want: "--require-user-credentials"},
		{name: "user header not an identity header", mutate: func(ca *callerAuthConfig) { ca.userIdentityHeaders = "X-Other" }, want: "--user-identity-headers"},
		{name: "server token in Authorization", caller: callerCredential{tokens: []string{"t"}, header: "authorization"}, want: "--server-auth-header"},
		{name: "url override", gc: mcpgrafana.GrafanaConfig{AllowGrafanaURLOverride: true}, want: "--allow-grafana-url-override"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ca := oauthOn()
			if tc.mutate != nil {
				tc.mutate(&ca)
			}
			caller := tc.caller
			if caller.header == "" {
				caller = none
			}
			assert.ErrorContains(t, ca.validateOAuthMode(caller, tc.gc), tc.want)
		})
	}

	t.Run("server token in another header", func(t *testing.T) {
		caller := callerCredential{tokens: []string{"t"}, header: "X-Mcp-Token"}
		assert.NoError(t, oauthOn().validateOAuthMode(caller, mcpgrafana.GrafanaConfig{}))
	})
}

func TestOAuthConfigApplyEnv(t *testing.T) {
	t.Setenv(oauthIssuerEnvVar, "https://gitlab.example.com")
	t.Setenv(oauthResourceEnvVar, "https://grafana.example.com/mcp")
	t.Setenv(oauthScopesEnvVar, "openid")
	t.Setenv(oauthUserClaimEnvVar, "sub")
	t.Setenv(oauthUserHeaderEnvVar, "X-User")
	t.Setenv(oauthClientIDEnvVar, "mcp-grafana")
	t.Setenv(oauthClientSecretEnvVar, "s3cret")
	t.Setenv(oauthClientSecretFileEnvVar, "")

	oc := oauthConfig{userClaim: "email"}
	require.NoError(t, oc.applyEnv(map[string]bool{"oauth-user-claim": true}))

	assert.Equal(t, oauthConfig{
		issuer:       "https://gitlab.example.com",
		resource:     "https://grafana.example.com/mcp",
		scopes:       "openid",
		userClaim:    "email",
		userHeader:   "X-User",
		clientID:     "mcp-grafana",
		clientSecret: "s3cret",
	}, oc)
}

func TestOAuthClientSecretFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(path, []byte("from-file\n"), 0o600))
	t.Setenv(oauthIssuerEnvVar, "https://gitlab.example.com")
	t.Setenv(oauthClientSecretEnvVar, "")
	t.Setenv(oauthClientSecretFileEnvVar, path)

	var oc oauthConfig
	require.NoError(t, oc.applyEnv(map[string]bool{}))
	assert.Equal(t, "from-file", oc.clientSecret)

	t.Setenv(oauthClientSecretEnvVar, "inline")
	err := oc.applyEnv(map[string]bool{})
	require.Error(t, err, "both set is ambiguous")
	assert.NotContains(t, err.Error(), "inline")
	assert.NotContains(t, err.Error(), "from-file")

	t.Setenv(oauthClientSecretEnvVar, "")
	t.Setenv(oauthClientSecretFileEnvVar, filepath.Join(t.TempDir(), "missing"))
	assert.Error(t, oc.applyEnv(map[string]bool{}))
}

func TestOAuthSecretIgnoredWhenOff(t *testing.T) {
	t.Setenv(oauthIssuerEnvVar, "")
	t.Setenv(oauthClientSecretEnvVar, "inline")
	t.Setenv(oauthClientSecretFileEnvVar, "/does/not/exist")

	var oc oauthConfig
	require.NoError(t, oc.applyEnv(map[string]bool{}), "an unused secret must not stop the server")
	assert.Empty(t, oc.clientSecret)
}

func TestOAuthDefaultScopes(t *testing.T) {
	assert.Equal(t, []string{"openid"}, oauthConfig{userClaim: "sub"}.resourceConfig(nil).Scopes)
	assert.Equal(t, []string{"openid", "email"}, oauthConfig{userClaim: "email"}.resourceConfig(nil).Scopes)
	assert.Equal(t, []string{"openid", "grafana"}, oauthConfig{userClaim: "email", scopes: "openid, grafana"}.resourceConfig(nil).Scopes)
}

func TestRegisterProtectedResourceMetadata(t *testing.T) {
	ca := oauthOn()
	mux := http.NewServeMux()
	require.NoError(t, registerProtectedResourceMetadata(mux, ca.oauth.resourceConfig(nil)))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"authorization_servers":["https://gitlab.example.com"]`)
}
