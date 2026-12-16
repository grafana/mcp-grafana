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
	oauthClientIDEnvVar   = "MCP_GRAFANA_OAUTH_CLIENT_ID"
	// The client secret has no flag, so it never shows in the process list.
	oauthClientSecretEnvVar     = "MCP_GRAFANA_OAUTH_CLIENT_SECRET"
	oauthClientSecretFileEnvVar = "MCP_GRAFANA_OAUTH_CLIENT_SECRET_FILE"
)

// oauthConfig holds the flags of the OAuth resource server mode. The mode is
// on when issuer is set.
type oauthConfig struct {
	issuer     string
	resource   string
	scopes     string
	userClaim  string
	userHeader string
	clientID   string
	// clientSecret is read from the environment or a file by applyEnv.
	clientSecret string
}

func (oc *oauthConfig) addFlags() {
	flag.StringVar(&oc.issuer, "oauth-issuer", "", "Issuer URL of the OAuth authorization server whose access tokens callers send (https, or http on a loopback host). Turns on the OAuth resource server mode for streamable-http: the server publishes RFC 9728 metadata, accepts a token only if the issuer's introspection endpoint shows it was issued for --oauth-resource or --oauth-client-id, takes the user from the issuer's OpenID Connect userinfo endpoint, and sends it to Grafana in --oauth-user-header for Grafana's auth proxy. Requires --require-user-credentials, --oauth-resource, --oauth-client-id and "+oauthClientSecretEnvVar+" or "+oauthClientSecretFileEnvVar+". Falls back to "+oauthIssuerEnvVar+".")
	flag.StringVar(&oc.resource, "oauth-resource", "", "Public URL of the MCP endpoint as clients reach it, for example https://grafana.example.com/mcp. Falls back to "+oauthResourceEnvVar+".")
	flag.StringVar(&oc.clientID, "oauth-client-id", "", "Client ID this server uses at the issuer's introspection endpoint. Tokens issued to this client, or whose audience names it or --oauth-resource, are accepted. The secret is read from "+oauthClientSecretEnvVar+" or the file in "+oauthClientSecretFileEnvVar+". Falls back to "+oauthClientIDEnvVar+".")
	flag.StringVar(&oc.scopes, "oauth-scopes", "", "Comma-separated scopes a token must have been granted, published in the challenge and the protected resource metadata. Defaults to openid, plus email with --oauth-user-claim email. Falls back to "+oauthScopesEnvVar+".")
	flag.StringVar(&oc.userClaim, "oauth-user-claim", mcpgrafana.OAuthUserClaimSub, "Userinfo claim that names the Grafana user: sub, which never changes, or email, accepted only when email_verified is true. Set Grafana's auth.proxy header_property to username for sub and to email for email. Falls back to "+oauthUserClaimEnvVar+".")
	flag.StringVar(&oc.userHeader, "oauth-user-header", "X-WEBAUTH-USER", "Header Grafana's auth proxy reads the user from (auth.proxy header_name). It must be in --user-identity-headers. Falls back to "+oauthUserHeaderEnvVar+".")
}

// applyEnv fills each option from its environment variable when the flag was
// not set on the command line, and reads the client secret.
func (oc *oauthConfig) applyEnv(setFlags map[string]bool) error {
	for _, o := range []struct {
		flag, env string
		dst       *string
	}{
		{"oauth-issuer", oauthIssuerEnvVar, &oc.issuer},
		{"oauth-resource", oauthResourceEnvVar, &oc.resource},
		{"oauth-scopes", oauthScopesEnvVar, &oc.scopes},
		{"oauth-user-claim", oauthUserClaimEnvVar, &oc.userClaim},
		{"oauth-user-header", oauthUserHeaderEnvVar, &oc.userHeader},
		{"oauth-client-id", oauthClientIDEnvVar, &oc.clientID},
	} {
		if v, ok := os.LookupEnv(o.env); ok && !setFlags[o.flag] {
			*o.dst = v
		}
	}
	if !oc.enabled() {
		return nil
	}
	secret, err := readSecret(oauthClientSecretEnvVar, oauthClientSecretFileEnvVar)
	if err != nil {
		return err
	}
	oc.clientSecret = secret
	return nil
}

// readSecret returns the value of envVar, or else the trimmed contents of the
// file named by fileEnvVar. Setting both is an error, so it is clear which
// one is used. Errors never contain the secret.
func readSecret(envVar, fileEnvVar string) (string, error) {
	value, path := os.Getenv(envVar), os.Getenv(fileEnvVar)
	switch {
	case value != "" && path != "":
		return "", fmt.Errorf("set only one of %s and %s", envVar, fileEnvVar)
	case path != "":
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", fileEnvVar, err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return value, nil
}

func (oc oauthConfig) enabled() bool {
	return strings.TrimSpace(oc.issuer) != ""
}

// resourceConfig builds the library configuration. identityHeaders are the
// --user-identity-headers, which the middleware clears before setting the user.
func (oc oauthConfig) resourceConfig(identityHeaders []string) mcpgrafana.OAuthResourceConfig {
	claim := strings.TrimSpace(oc.userClaim)
	scopes := splitAndTrim(oc.scopes)
	if len(scopes) == 0 {
		scopes = []string{"openid"}
		if claim == mcpgrafana.OAuthUserClaimEmail {
			scopes = append(scopes, "email")
		}
	}
	return mcpgrafana.OAuthResourceConfig{
		Issuer:          strings.TrimSpace(oc.issuer),
		Resource:        strings.TrimSpace(oc.resource),
		Scopes:          scopes,
		UserClaim:       claim,
		UserHeader:      strings.TrimSpace(oc.userHeader),
		IdentityHeaders: identityHeaders,
		ClientID:        strings.TrimSpace(oc.clientID),
		ClientSecret:    oc.clientSecret,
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
		if strings.TrimSpace(oc.clientID) != "" {
			return errors.New("--oauth-client-id needs --oauth-issuer")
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
	if cfg.UserClaim != mcpgrafana.OAuthUserClaimSub && cfg.UserClaim != mcpgrafana.OAuthUserClaimEmail {
		return fmt.Errorf("--oauth-user-claim %q is not supported; use sub or email. Other claims, such as preferred_username, can be changed by the user and would let them sign in as another Grafana user", cfg.UserClaim)
	}
	if !slices.Contains(cfg.Scopes, "openid") {
		return errors.New("--oauth-scopes must include openid, which the userinfo endpoint requires")
	}
	if cfg.UserClaim == mcpgrafana.OAuthUserClaimEmail && !slices.Contains(cfg.Scopes, "email") {
		return errors.New("--oauth-scopes must include email with --oauth-user-claim email")
	}
	if cfg.ClientID == "" {
		return errors.New("--oauth-issuer needs --oauth-client-id, the client this server uses for token introspection")
	}
	if cfg.ClientSecret == "" {
		return fmt.Errorf("--oauth-issuer needs the introspection client secret in %s or %s", oauthClientSecretEnvVar, oauthClientSecretFileEnvVar)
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
