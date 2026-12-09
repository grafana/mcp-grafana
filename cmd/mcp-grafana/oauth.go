package main

import (
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const (
	oauthIssuerEnvVar     = "MCP_GRAFANA_OAUTH_ISSUER"
	oauthResourceEnvVar   = "MCP_GRAFANA_OAUTH_RESOURCE"
	oauthScopesEnvVar     = "MCP_GRAFANA_OAUTH_SCOPES"
	oauthUserClaimEnvVar  = "MCP_GRAFANA_OAUTH_USER_CLAIM"
	oauthUserHeaderEnvVar = "MCP_GRAFANA_OAUTH_USER_HEADER"
)

// oauthConfig holds the flags of the OAuth resource server mode. The mode is
// on when issuer is set.
type oauthConfig struct {
	issuer     string
	resource   string
	scopes     string
	userClaim  string
	userHeader string
}

func (oc *oauthConfig) addFlags() {
	flag.StringVar(&oc.issuer, "oauth-issuer", "", "Issuer URL of the OAuth authorization server whose access tokens callers send. Turns on the OAuth resource server mode for streamable-http: the server publishes RFC 9728 metadata, checks each token at the issuer's OpenID Connect userinfo endpoint, and sends the user to Grafana in --oauth-user-header for Grafana's auth proxy. Requires --require-user-credentials and --oauth-resource. Falls back to "+oauthIssuerEnvVar+".")
	flag.StringVar(&oc.resource, "oauth-resource", "", "Public URL of the MCP endpoint as clients reach it, for example https://grafana.example.com/mcp. Falls back to "+oauthResourceEnvVar+".")
	flag.StringVar(&oc.scopes, "oauth-scopes", "openid,profile", "Comma-separated scopes published in the protected resource metadata. They must let the userinfo endpoint return --oauth-user-claim. Falls back to "+oauthScopesEnvVar+".")
	flag.StringVar(&oc.userClaim, "oauth-user-claim", "preferred_username", "Userinfo claim that names the Grafana user. Falls back to "+oauthUserClaimEnvVar+".")
	flag.StringVar(&oc.userHeader, "oauth-user-header", "X-WEBAUTH-USER", "Header Grafana's auth proxy reads the user from (auth.proxy header_name). It must be in --user-identity-headers. Falls back to "+oauthUserHeaderEnvVar+".")
}

// applyEnv fills each option from its environment variable when the flag was
// not set on the command line.
func (oc *oauthConfig) applyEnv(setFlags map[string]bool) {
	for _, o := range []struct {
		flag, env string
		dst       *string
	}{
		{"oauth-issuer", oauthIssuerEnvVar, &oc.issuer},
		{"oauth-resource", oauthResourceEnvVar, &oc.resource},
		{"oauth-scopes", oauthScopesEnvVar, &oc.scopes},
		{"oauth-user-claim", oauthUserClaimEnvVar, &oc.userClaim},
		{"oauth-user-header", oauthUserHeaderEnvVar, &oc.userHeader},
	} {
		if v, ok := os.LookupEnv(o.env); ok && !setFlags[o.flag] {
			*o.dst = v
		}
	}
}

func (oc oauthConfig) enabled() bool {
	return strings.TrimSpace(oc.issuer) != ""
}

// resourceConfig builds the library configuration. identityHeaders are the
// --user-identity-headers, which the middleware clears before setting the user.
func (oc oauthConfig) resourceConfig(identityHeaders []string) mcpgrafana.OAuthResourceConfig {
	return mcpgrafana.OAuthResourceConfig{
		Issuer:          strings.TrimSpace(oc.issuer),
		Resource:        strings.TrimSpace(oc.resource),
		Scopes:          splitAndTrim(oc.scopes),
		UserClaim:       strings.TrimSpace(oc.userClaim),
		UserHeader:      strings.TrimSpace(oc.userHeader),
		IdentityHeaders: identityHeaders,
	}
}

// validateOAuthMode refuses combinations in which the OAuth user would not be
// the identity Grafana sees. The per-user mode checks (streamable-http only,
// no shared credentials, identity headers forwarded) come from
// validateUserMode, which must run as well.
func (ca callerAuthConfig) validateOAuthMode(caller callerCredential, gc mcpgrafana.GrafanaConfig) error {
	oc := ca.oauth
	if !oc.enabled() {
		if strings.TrimSpace(oc.resource) != "" {
			return errors.New("--oauth-resource needs --oauth-issuer")
		}
		return nil
	}
	cfg := oc.resourceConfig(nil)
	if _, err := mcpgrafana.ParseOAuthResourceURL(cfg.Issuer); err != nil {
		return fmt.Errorf("invalid --oauth-issuer: %w", err)
	}
	if cfg.Resource == "" {
		return errors.New("--oauth-issuer needs --oauth-resource, the public URL of the MCP endpoint")
	}
	if _, err := mcpgrafana.ParseOAuthResourceURL(cfg.Resource); err != nil {
		return fmt.Errorf("invalid --oauth-resource: %w", err)
	}
	if cfg.UserClaim == "" {
		return errors.New("--oauth-user-claim is empty")
	}
	if !ca.requireUserCredentials {
		return errors.New("--oauth-issuer needs --require-user-credentials, so no call falls back to a shared Grafana credential")
	}
	identity := splitAndTrim(ca.userIdentityHeaders)
	if !slices.ContainsFunc(identity, func(h string) bool { return strings.EqualFold(h, cfg.UserHeader) }) {
		return fmt.Errorf("--oauth-user-header %s must be listed in --user-identity-headers (and GRAFANA_FORWARD_HEADERS)", cfg.UserHeader)
	}
	if len(caller.tokens) > 0 && strings.EqualFold(caller.header, mcpgrafana.DefaultCallerAuthHeader) {
		return errors.New("--oauth-issuer and --server-auth-token both read the Authorization header; move the server token to another header with --server-auth-header")
	}
	if gc.AllowGrafanaURLOverride {
		return errors.New("--oauth-issuer cannot be combined with --allow-grafana-url-override, which takes the Grafana credential from the caller")
	}
	return nil
}

// registerProtectedResourceMetadata serves the RFC 9728 metadata at the path
// derived from the resource URL. It is not behind caller authentication,
// because clients read it before they have a token.
func registerProtectedResourceMetadata(mux *http.ServeMux, cfg mcpgrafana.OAuthResourceConfig) error {
	resource, err := mcpgrafana.ParseOAuthResourceURL(cfg.Resource)
	if err != nil {
		return fmt.Errorf("invalid --oauth-resource: %w", err)
	}
	mux.Handle(mcpgrafana.ProtectedResourceMetadataPath(resource), mcpgrafana.ProtectedResourceMetadataHandler(cfg))
	return nil
}
