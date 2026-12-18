package mcpgrafana

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/textproto"
	"net/url"
	"os"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-openapi/runtime"
	openapiclient "github.com/go-openapi/runtime/client"
	"github.com/go-openapi/strfmt"
	"github.com/grafana/grafana-openapi-client-go/client"
	"github.com/grafana/incident-go"
	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/prometheus/model/labels"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/singleflight"
)

const (
	defaultGrafanaHost = "localhost:3000"
	defaultGrafanaURL  = "http://" + defaultGrafanaHost

	grafanaURLEnvVar                     = "GRAFANA_URL"
	grafanaServiceAccountTokenEnvVar     = "GRAFANA_SERVICE_ACCOUNT_TOKEN"
	grafanaServiceAccountTokenFileEnvVar = "GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE"
	grafanaAPIEnvVar                     = "GRAFANA_API_KEY" // Deprecated: use GRAFANA_SERVICE_ACCOUNT_TOKEN instead
	grafanaOrgIDEnvVar                   = "GRAFANA_ORG_ID"

	grafanaUsernameEnvVar = "GRAFANA_USERNAME"
	grafanaPasswordEnvVar = "GRAFANA_PASSWORD"

	grafanaExtraHeadersEnvVar   = "GRAFANA_EXTRA_HEADERS"
	grafanaForwardHeadersEnvVar = "GRAFANA_FORWARD_HEADERS"

	grafanaURLHeader                 = "X-Grafana-URL"
	grafanaServiceAccountTokenHeader = "X-Grafana-Service-Account-Token"
	grafanaAPIKeyHeader              = "X-Grafana-API-Key" // Deprecated: use X-Grafana-Service-Account-Token instead
)

// lookupEnv is os.LookupEnv, except that an MCPB host's unsubstituted
// "${user_config.*}" placeholder (left for blank optional fields) counts as unset.
func lookupEnv(key string) (string, bool) {
	v, ok := os.LookupEnv(key)
	if strings.HasPrefix(v, "${user_config.") && strings.HasSuffix(v, "}") {
		return "", false
	}
	return v, ok
}

func getEnv(key string) string {
	v, _ := lookupEnv(key)
	return v
}

func urlAndAPIKeyFromEnv(logger *slog.Logger) (url, apiKey, tokenFile string) {
	u := normalizeGrafanaURL(getEnv(grafanaURLEnvVar))

	// Check for the new service account token environment variable first.
	apiKey = getEnv(grafanaServiceAccountTokenEnvVar)
	if apiKey != "" {
		return u, apiKey, ""
	}

	// Next, check for a file-based service account token. The value is resolved
	// once here so the HTTP transports and the startup clients authenticate as
	// before; the path is also carried on GrafanaConfig so that stdio re-reads
	// it per request (see TokenFileRefreshMiddleware) and a rotated token (e.g. a
	// Kubernetes Secret mounted as a volume) is picked up without a restart.
	// See issue #800.
	if file := getEnv(grafanaServiceAccountTokenFileEnvVar); file != "" {
		token, err := os.ReadFile(file)
		if err != nil {
			logger.Warn("Failed to read GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE, ignoring", "path", file, "error", err)
		} else if apiKey = strings.TrimSpace(string(token)); apiKey != "" {
			return u, apiKey, file
		}
	}

	// Fall back to the deprecated API key environment variable
	apiKey = getEnv(grafanaAPIEnvVar)
	if apiKey != "" {
		logger.Warn("GRAFANA_API_KEY is deprecated, please use GRAFANA_SERVICE_ACCOUNT_TOKEN instead. See https://grafana.com/docs/grafana/latest/administration/service-accounts/#add-a-token-to-a-service-account-in-grafana for details on creating service account tokens.")
	}

	return u, apiKey, ""
}

func userAndPassFromEnv() *url.Userinfo {
	username := getEnv(grafanaUsernameEnvVar)
	password, exists := lookupEnv(grafanaPasswordEnvVar)
	if username == "" && password == "" {
		return nil
	}
	if !exists {
		return url.User(username)
	}
	return url.UserPassword(username, password)
}

func orgIdFromEnv(logger *slog.Logger) int64 {
	orgIDStr := getEnv(grafanaOrgIDEnvVar)
	if orgIDStr == "" {
		return 0
	}
	orgID, err := strconv.ParseInt(orgIDStr, 10, 64)
	if err != nil {
		logger.Warn("Invalid GRAFANA_ORG_ID value, ignoring", "value", orgIDStr, "error", err)
		return 0
	}
	return orgID
}

func extraHeadersFromEnv(logger *slog.Logger) map[string]string {
	headersJSON := os.Getenv(grafanaExtraHeadersEnvVar)
	if headersJSON == "" {
		return nil
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(headersJSON), &headers); err != nil {
		logger.Warn("invalid GRAFANA_EXTRA_HEADERS value, ignoring", "value", headersJSON, "error", err)
		return nil
	}
	return headers
}

func forwardHeaderNamesFromEnv() []string {
	raw := os.Getenv(grafanaForwardHeadersEnvVar)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	names := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			names = append(names, p)
		}
	}
	return names
}

// forwardedHeadersFromRequest reads GRAFANA_FORWARD_HEADERS and copies matching
// headers from the incoming HTTP request. Returns nil when no headers match.
// Host is never forwarded: it can only be set from the static
// GRAFANA_EXTRA_HEADERS, not from an incoming request.
func forwardedHeadersFromRequest(req *http.Request) map[string]string {
	names := forwardHeaderNamesFromEnv()
	if len(names) == 0 {
		return nil
	}
	var forwarded map[string]string
	for _, name := range names {
		if strings.EqualFold(name, "Host") {
			continue
		}
		if v := req.Header.Get(name); v != "" {
			if forwarded == nil {
				forwarded = make(map[string]string, len(names))
			}
			forwarded[name] = v
		}
	}
	return forwarded
}

// mergeHeaders returns a new map containing all entries from base, with entries
// from override taking precedence. When both maps are non-empty, header names
// are canonicalized (via textproto.CanonicalMIMEHeaderKey) so that
// case-insensitive matches are merged correctly and the documented
// guarantee—incoming request wins—is upheld. When only one side is present the
// original key casing is preserved.
func mergeHeaders(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	if len(override) == 0 {
		return base
	}
	if len(base) == 0 {
		return override
	}
	merged := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		merged[textproto.CanonicalMIMEHeaderKey(k)] = v
	}
	for k, v := range override {
		merged[textproto.CanonicalMIMEHeaderKey(k)] = v
	}
	return merged
}

func orgIdFromHeaders(req *http.Request, logger *slog.Logger) int64 {
	orgIDStr := req.Header.Get(client.OrgIDHeader)
	if orgIDStr == "" {
		return 0
	}
	orgID, err := strconv.ParseInt(orgIDStr, 10, 64)
	if err != nil {
		logger.Warn("Invalid X-Grafana-Org-Id header value, ignoring", "value", orgIDStr, "error", err)
		return 0
	}
	return orgID
}

func apiKeyFromHeaders(req *http.Request) string {
	// Check for the new service account token header first
	apiKey := req.Header.Get(grafanaServiceAccountTokenHeader)
	if apiKey != "" {
		return apiKey
	}

	// Fall back to the deprecated API key header
	return req.Header.Get(grafanaAPIKeyHeader)
}

// grafanaConfigKey is the context key for Grafana configuration.
type grafanaConfigKey struct{}

// TLSConfig holds TLS configuration for Grafana clients.
// It supports mutual TLS authentication with client certificates, custom CA certificates for server verification, and development options like skipping certificate verification.
type TLSConfig struct {
	CertFile   string
	KeyFile    string
	CAFile     string
	SkipVerify bool
}

// Loki guardrail modes for GrafanaConfig.LokiGuardrailMode.
const (
	// LokiGuardrailOff disables the Loki query cost guardrail (default).
	LokiGuardrailOff = "off"
	// LokiGuardrailShadow evaluates the guardrail and logs queries that
	// would be blocked, but always lets them run. It pays the same
	// index/stats round trip as enforce mode.
	LokiGuardrailShadow = "shadow"
	// LokiGuardrailEnforce rejects blocked queries with a tool error
	// containing rewrite guidance.
	LokiGuardrailEnforce = "enforce"
)

// Loki guardrail behaviours for GrafanaConfig.LokiGuardrailOnEstimateFailure.
const (
	// LokiGuardrailFailureAllow runs queries the guardrail could not assess
	// (default).
	LokiGuardrailFailureAllow = "allow"
	// LokiGuardrailFailureBlock rejects queries the guardrail could not assess.
	LokiGuardrailFailureBlock = "block"
)

// Prometheus guardrail modes for GrafanaConfig.PrometheusGuardrailMode.
const (
	// PrometheusGuardrailOff disables the Prometheus query guardrail (default).
	PrometheusGuardrailOff = "off"
	// PrometheusGuardrailShadow evaluates the guardrail and logs queries
	// that would be blocked, but always lets them run.
	PrometheusGuardrailShadow = "shadow"
	// PrometheusGuardrailEnforce rejects blocked queries with a tool error
	// containing rewrite guidance.
	PrometheusGuardrailEnforce = "enforce"
)

// DashboardSchemaV2 is the GrafanaConfig.DashboardSchema value that requires
// new dashboards to use dashboard schema v2.
const DashboardSchemaV2 = "v2"

// GrafanaConfig represents the full configuration for Grafana clients.
// It includes connection details, authentication credentials, debug settings, and TLS options used throughout the MCP server's lifecycle.
type GrafanaConfig struct {
	// DatasourceLimiter bounds in-flight query entries across callers. Nil disables it.
	DatasourceLimiter *DatasourceLimiter
	// Debug enables debug mode for the Grafana client.
	Debug bool

	// IncludeArgumentsInSpans enables logging of tool arguments in OpenTelemetry spans.
	// This should only be enabled in non-production environments or when you're certain
	// the arguments don't contain PII. Defaults to false for safety.
	// Note: OpenTelemetry spans are always created for context propagation, but arguments
	// are only included when this flag is enabled.
	IncludeArgumentsInSpans bool

	// URL is the URL of the Grafana instance.
	URL string

	// OverrideURL pins outbound requests to a request-selected Grafana base URL.
	// It is set only after the HTTP override middleware authorizes the target.
	OverrideURL string
	// AllowGrafanaURLOverride enables request-selected URLs on HTTP transports.
	// Without an allowlist, callers may select any valid HTTP(S) URL.
	AllowGrafanaURLOverride bool
	// AllowedGrafanaURLs optionally restricts selection to exact targets.
	AllowedGrafanaURLs []string
	// AllowCrossOriginRedirects permits HTTP redirects to a different origin.
	// It disables the default redirect guard for clients built with BuildTransport.
	AllowCrossOriginRedirects bool

	// APIKey is the API key or service account token for the Grafana instance.
	// It may be empty if we are using on-behalf-of auth.
	APIKey string

	// TokenFile, when set, is re-read on every request so a rotated token is
	// picked up without a restart.
	TokenFile string

	// Credentials if user is using basic auth
	BasicAuth *url.Userinfo

	// OrgID is the organization ID to use for multi-org support.
	// When set, it will be sent as X-Grafana-Org-Id header regardless of authentication method.
	// Works with service account tokens, API keys, and basic authentication.
	OrgID int64

	// AccessToken is the Grafana Cloud access policy token used for on-behalf-of auth in Grafana Cloud.
	AccessToken string
	// IDToken is an ID token identifying the user for the current request.
	// It comes from the `X-Grafana-Id` header sent from Grafana to plugin backends.
	// It is used for on-behalf-of auth in Grafana Cloud.
	IDToken string

	// TLSConfig holds TLS configuration for all Grafana clients.
	TLSConfig *TLSConfig

	// Timeout specifies a time limit for requests made by the Grafana client.
	// A Timeout of zero means no timeout.
	// Default is 10 seconds.
	Timeout time.Duration

	// ExtraHeaders contains additional HTTP headers to send with all Grafana API requests.
	// Parsed from GRAFANA_EXTRA_HEADERS environment variable as JSON object.
	ExtraHeaders map[string]string

	// SOCKS5ProxyURL is an optional SOCKS5 proxy URL (socks5:// or socks5h://,
	// treated identically: hostname resolution is delegated to the proxy)
	// applied to all Grafana traffic built via BuildTransport. It is scoped to
	// this configuration and independent of the HTTP_PROXY/HTTPS_PROXY
	// environment variables. The CLI populates it from GRAFANA_SOCKS5_PROXY.
	// When set, BuildTransport returns an error if BaseTransport is present
	// but is not an *http.Transport, since the proxy cannot be applied to an
	// opaque RoundTripper.
	SOCKS5ProxyURL string

	// MaxLokiLogLimit is the maximum number of log lines that can be returned
	// from Loki queries.
	MaxLokiLogLimit int

	// MaxLokiResponseBytes caps the size of the log entries in one query_loki_logs result.
	MaxLokiResponseBytes int

	// LokiGuardrailMode controls the query cost guardrail for query_loki_logs
	// and query_loki_patterns.
	// One of LokiGuardrailOff (default), LokiGuardrailShadow, or
	// LokiGuardrailEnforce. Loki does not enforce max_query_bytes_read on log
	// queries without a line filter, so the guardrail requires selective
	// stream selectors, bounds the effective time range, and pre-checks the
	// byte estimate from Loki's index/stats API before admitting a query.
	LokiGuardrailMode string

	// LokiGuardrailMaxBytes is the maximum number of bytes a single
	// query_loki_logs call may scan, estimated via Loki's index/stats API
	// before the query runs. Zero disables the byte-budget check.
	// query_loki_patterns skips the byte budget: patterns are served by the
	// pattern ingesters, not from the chunks index/stats measures.
	LokiGuardrailMaxBytes int64

	// LokiGuardrailMaxRange is the maximum effective time range allowed for
	// a single query_loki_logs or query_loki_patterns call, including
	// range-vector durations like
	// [30d]. Zero disables the range check.
	LokiGuardrailMaxRange time.Duration

	// LokiGuardrailOnEstimateFailure says what the guardrail does when it
	// cannot reach a verdict: the query has no stream selector it understands,
	// or Loki's index/stats estimate failed. LokiGuardrailFailureAllow (the
	// default, also for "") runs the query; LokiGuardrailFailureBlock rejects
	// it with a tool error in enforce mode, for autonomous callers. Block only
	// applies to native Loki: on VictoriaLogs, brace-less LogsQL is the normal
	// shape and is always run.
	LokiGuardrailOnEstimateFailure string

	// PrometheusGuardrailMode controls the query guardrail for PromQL queries
	// (query_prometheus, query_prometheus_histogram, and the Prometheus
	// queries of run_panel_query). One of PrometheusGuardrailOff (default),
	// PrometheusGuardrailShadow, or PrometheusGuardrailEnforce. The
	// guardrail bounds the time range a query reads and the resolution it
	// asks for, before the query reaches the datasource.
	PrometheusGuardrailMode string

	// PrometheusGuardrailRequireSelectiveLabels requires each vector selector
	// to have a non-empty positive label constraint beyond the metric name.
	// Blanket regexes and negative matchers do not provide scope; selectors
	// proven empty by a negative universal regex are exempt. Default false.
	// Independent of MaxRange and MaxPoints; only active when mode is not off.
	PrometheusGuardrailRequireSelectiveLabels bool

	// PrometheusGuardrailMaxRange is the maximum effective time range for a
	// single PromQL query: the query's own range plus the longest range
	// vector or subquery window in the expression. Zero disables the range
	// check.
	PrometheusGuardrailMaxRange time.Duration

	// PrometheusGuardrailMaxPoints is the maximum number of points per
	// series a range query may request, computed from its time range and
	// step. Zero disables the points check.
	PrometheusGuardrailMaxPoints int64

	// PrometheusEnforcedMatchers, when non-empty, is a set of label matchers that are
	// AND-ed into every vector selector of every native-Prometheus query the server
	// issues (query, histogram percentiles, and run_panel_query Prometheus targets).
	// It lets an operator restrict which metric series the MCP can ever read (e.g.
	// `namespace!~"vault|payments"` to exclude series that may contain sensitive labels).
	// Parsed once at startup; an empty slice disables enforcement.
	// NOTE: this is only effective if raw datasource-proxy access is disabled
	// (see --disable-api); otherwise a query can bypass the Prometheus tools entirely.
	PrometheusEnforcedMatchers []*labels.Matcher

	// PrometheusGuardrailMaxMetricCardinality enables a best-effort TSDB
	// cardinality policy when positive and the guardrail mode is not off.
	// An exact metric name reported above this threshold must have a non-empty
	// exact matcher on a CardinalityScopeLabels label. This is a scope heuristic,
	// not a bound on matched series or query cost. Zero disables the check.
	PrometheusGuardrailMaxMetricCardinality int64

	// PrometheusGuardrailCardinalityCacheTTL controls the lifetime of cached
	// TSDB snapshots. Zero uses 10 minutes. Metadata failures fail open.
	PrometheusGuardrailCardinalityCacheTTL time.Duration

	// PrometheusGuardrailCardinalityScopeLabels names labels whose non-empty
	// exact matchers satisfy the cardinality policy. Nil or empty uses job,
	// instance, namespace, pod, service and cluster. Regex and negative matchers
	// do not satisfy this policy; __name__ is never a scope label.
	PrometheusGuardrailCardinalityScopeLabels []string

	// LokiEnforcedMatchers, when non-empty, is a set of label matchers that are
	// AND-ed into every stream selector of every native-Loki query the server
	// issues (query, stats, patterns, and label enumeration). It lets an
	// operator restrict which log streams the MCP can ever read (e.g.
	// `namespace!~"vault|payments"` to exclude streams that may contain
	// sensitive information).
	// Parsed once at startup; an empty slice disables enforcement.
	// NOTE: this is only effective if raw datasource-proxy access is disabled
	// (see --disable-api); otherwise a query can bypass the Loki tools entirely.
	LokiEnforcedMatchers []*labels.Matcher

	// LokiLabelEnumerationFallback controls what the label-enumeration tools
	// (list_loki_label_names / list_loki_label_values) do when the enforced
	// matchers cannot be applied to them — which happens only when the enforced
	// set is purely negative, because Loki rejects a standalone selector with no
	// positive matcher. Positive/allowlist matchers always scope cleanly and
	// never hit this fallback. Valid values: "reject" (default, fail closed) and
	// "unfiltered" (allow unscoped enumeration; never exposes log lines, only
	// low-cardinality label metadata). Empty means "reject".
	LokiLabelEnumerationFallback string

	// DashboardSchema, when DashboardSchemaV2, makes update_dashboard reject a
	// classic v1 (panels[]) body that would create a new dashboard on a Grafana
	// that serves a v2 dashboard API, and save_chart create its new dashboards
	// as v2. Existing dashboards, v2 bodies and Grafanas without v2 are
	// unaffected. Empty (default) changes nothing.
	DashboardSchema string

	// BaseTransport is an optional base HTTP transport used as the innermost
	// layer of the middleware chain in NewGrafanaClient. When set, it replaces
	// the default http.Transport that NewGrafanaClient would otherwise create.
	// The caller can use this to provide a pre-configured transport with custom
	// connection pooling, timeouts, or tracing instrumentation.
	// Note: NewGrafanaClient still wraps this transport with ExtraHeaders,
	// OrgID, UserAgent, and otelhttp layers.
	BaseTransport http.RoundTripper

	// Logger is an optional structured logger. When set, functions that have
	// access to the GrafanaConfig will use this logger instead of the global
	// slog.Default(). This allows callers (e.g. the hosted Cloud MCP server)
	// to inject their own slog.Logger for consistent structured logging with
	// per-request context such as tenant_id.
	Logger *slog.Logger

	// UserAgent overrides the default "mcp-grafana/<version>" User-Agent
	// header sent with every Grafana API request. Embedders (e.g. the
	// hosted Cloud MCP server) can set this to distinguish their traffic
	// from the open-source CLI. When empty the default is used.
	UserAgent string

	// MeterProvider is an optional OTel metric.MeterProvider used by
	// instrumentation that lives inside tool handlers (which have no
	// constructor to take a WithXxxMeterProvider option), such as the Loki
	// cost guardrail. When unset, otel.GetMeterProvider() is used.
	//
	// Setting this matters for embedders whose process installs a noop
	// global provider: without it every recording is silently dropped. It
	// mirrors Logger above — the same injection point, for the other signal.
	MeterProvider metric.MeterProvider
}

// HTTPTransport returns the base HTTP transport for this config.
// If BaseTransport is set it is returned; otherwise http.DefaultTransport.
func (c GrafanaConfig) HTTPTransport() http.RoundTripper {
	if c.BaseTransport != nil {
		return c.BaseTransport
	}
	return http.DefaultTransport
}

// LoggerOrDefault returns the configured logger, or slog.Default() if none is set.
func (c GrafanaConfig) LoggerOrDefault() *slog.Logger {
	if c.Logger != nil {
		return c.Logger
	}
	return slog.Default()
}

// MeterProviderOrDefault returns the configured meter provider, or the global
// otel.GetMeterProvider() if none is set.
func (c GrafanaConfig) MeterProviderOrDefault() metric.MeterProvider {
	if c.MeterProvider != nil {
		return c.MeterProvider
	}
	return otel.GetMeterProvider()
}

// LoggerFromContext extracts the logger from the GrafanaConfig in the context.
// Returns slog.Default() if no config or logger is set.
func LoggerFromContext(ctx context.Context) *slog.Logger {
	return GrafanaConfigFromContext(ctx).LoggerOrDefault()
}

const (
	// DefaultGrafanaClientTimeout is the default timeout for Grafana HTTP client requests.
	DefaultGrafanaClientTimeout = 30 * time.Second
)

// WithGrafanaConfig adds Grafana configuration to the context.
// This configuration includes API credentials, debug settings, and TLS options that will be used by all Grafana clients created from this context.
func WithGrafanaConfig(ctx context.Context, config GrafanaConfig) context.Context {
	config.URL = normalizeGrafanaURL(config.URL)
	return context.WithValue(ctx, grafanaConfigKey{}, config)
}

// normalizeGrafanaURL cleans up a configured Grafana URL so that requests built
// from it are well-formed and don't trip avoidable redirects. It trims
// surrounding whitespace and trailing slashes, and supplies a scheme when none
// is provided — a schemeless value like "grafana.example.com" would otherwise
// be parsed as a relative path and produce broken request URLs. Schemeless
// local addresses default to http (local Grafana rarely serves TLS); everything
// else defaults to https. An empty input is returned unchanged.
func normalizeGrafanaURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return ""
	}
	if !hasScheme(u) {
		if isLocalHostPort(u) {
			u = "http://" + u
		} else {
			u = "https://" + u
		}
	}
	return u
}

// hasScheme reports whether u begins with a URL scheme (e.g. "https://"). It
// looks for "://" in scheme position rather than anywhere in the string, so a
// schemeless URL whose path or query happens to contain "://" (e.g. a query
// parameter holding another URL) is still recognised as needing a scheme.
func hasScheme(u string) bool {
	i := strings.Index(u, "://")
	if i <= 0 {
		return false
	}
	// Anything path-, query-, or fragment-like before the "://" means it isn't
	// a real scheme separator.
	return !strings.ContainsAny(u[:i], "/?#")
}

// isLocalHostPort reports whether a schemeless URL points at a local address,
// e.g. "localhost:3000", "127.0.0.1", or "[::1]:3000".
func isLocalHostPort(hostPort string) bool {
	// Drop any path/query so only the host[:port] is inspected.
	if i := strings.IndexAny(hostPort, "/?"); i >= 0 {
		hostPort = hostPort[:i]
	}
	host := hostPort
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	return host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		host == "127.0.0.1" || host == "::1"
}

// TimeoutOr returns the --grafana-timeout value, or def when it is unset.
func (c GrafanaConfig) TimeoutOr(def time.Duration) time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return def
}

// GrafanaConfigFromContext extracts Grafana configuration from the context.
// If no config is found, returns a zero-value GrafanaConfig. This function is typically used by internal components to access configuration set earlier in the request lifecycle.
func GrafanaConfigFromContext(ctx context.Context) GrafanaConfig {
	if config, ok := ctx.Value(grafanaConfigKey{}).(GrafanaConfig); ok {
		return config
	}
	return GrafanaConfig{}
}

// CreateTLSConfig creates a *tls.Config from TLSConfig.
// It supports client certificates, custom CA certificates, and the option to skip TLS verification for development environments.
func (tc *TLSConfig) CreateTLSConfig() (*tls.Config, error) {
	if tc == nil {
		return nil, nil
	}

	tlsConfig := &tls.Config{
		InsecureSkipVerify: tc.SkipVerify,
	}

	// Load client certificate if both cert and key files are provided
	if tc.CertFile != "" && tc.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(tc.CertFile, tc.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	// Load CA certificate if provided
	if tc.CAFile != "" {
		caCert, err := os.ReadFile(tc.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA certificate: %w", err)
		}
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to parse CA certificate")
		}
		tlsConfig.RootCAs = caCertPool
	}

	return tlsConfig, nil
}

// HTTPTransport creates an HTTP transport with custom TLS configuration.
// It clones the provided transport and applies the TLS settings, preserving other transport configurations like timeouts and connection pools.
func (tc *TLSConfig) HTTPTransport(defaultTransport *http.Transport) (http.RoundTripper, error) {
	transport := defaultTransport.Clone()

	if tc != nil {
		tlsCfg, err := tc.CreateTLSConfig()
		if err != nil {
			return nil, err
		}
		transport.TLSClientConfig = tlsCfg
	}

	return transport, nil
}

// UserAgentTransport wraps an http.RoundTripper to add a custom User-Agent header.
// This ensures all HTTP requests from the MCP server are properly identified with version information for debugging and analytics.
type UserAgentTransport struct {
	rt        http.RoundTripper
	UserAgent string
}

func (t *UserAgentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Clone the request to avoid modifying the original
	clonedReq := req.Clone(req.Context())

	// Add or update the User-Agent header
	if clonedReq.Header.Get("User-Agent") == "" {
		clonedReq.Header.Set("User-Agent", t.UserAgent)
	}

	return t.rt.RoundTrip(clonedReq)
}

// version is set at build time via ldflags:
//
//	-X github.com/grafana/mcp-grafana/v2.version=v1.2.3
var version string

// Version returns the version of the mcp-grafana binary.
// It prefers an ldflags-injected value, then falls back to runtime/debug build info,
// and finally returns "(devel)" for local development builds.
var Version = sync.OnceValue(func() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
})

// UserAgent returns the user agent string for HTTP requests.
// It includes the mcp-grafana identifier and version number for proper request attribution and debugging.
func UserAgent() string {
	return fmt.Sprintf("mcp-grafana/%s", Version())
}

// NewUserAgentTransport creates a new UserAgentTransport with the specified user agent.
// If no user agent is provided, it uses the default UserAgent() with version information.
// The transport wraps the provided RoundTripper, defaulting to http.DefaultTransport if nil.
func NewUserAgentTransport(rt http.RoundTripper, userAgent ...string) *UserAgentTransport {
	if rt == nil {
		rt = http.DefaultTransport
	}

	ua := UserAgent() // default
	if len(userAgent) > 0 {
		ua = userAgent[0]
	}

	return &UserAgentTransport{
		rt:        rt,
		UserAgent: ua,
	}
}

// OrgIDRoundTripper wraps an http.RoundTripper to add the X-Grafana-Org-Id header.
type OrgIDRoundTripper struct {
	underlying http.RoundTripper
	orgID      int64
}

func (t *OrgIDRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clonedReq := req.Clone(req.Context())

	orgID := t.orgID
	if cfg := GrafanaConfigFromContext(req.Context()); cfg.OrgID > 0 {
		orgID = cfg.OrgID
	}
	if orgID > 0 {
		clonedReq.Header.Set(client.OrgIDHeader, strconv.FormatInt(orgID, 10))
	}

	return t.underlying.RoundTrip(clonedReq)
}

func NewOrgIDRoundTripper(rt http.RoundTripper, orgID int64) *OrgIDRoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}

	return &OrgIDRoundTripper{
		underlying: rt,
		orgID:      orgID,
	}
}

type ExtraHeadersRoundTripper struct {
	underlying http.RoundTripper
	headers    map[string]string
}

func (t *ExtraHeadersRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clonedReq := req.Clone(req.Context())
	headers := t.headers
	if cfg := GrafanaConfigFromContext(req.Context()); len(cfg.ExtraHeaders) > 0 {
		headers = mergeHeaders(t.headers, cfg.ExtraHeaders)
	}
	if len(headers) > 0 {
		propagated := propagatedHeaderFields()
		for k, v := range headers {
			// net/http ignores a "Host" entry in Request.Header and sends
			// Request.Host instead, so set the field. This lets a deployment
			// that reaches Grafana through an internal address present the
			// public host name Grafana's enforce_domain check expects.
			if textproto.CanonicalMIMEHeaderKey(k) == "Host" {
				clonedReq.Host = v
				continue
			}
			// Never overwrite a trace-context header the OTel propagator has
			// already injected for this request. A traceparent forwarded from
			// the incoming request (GRAFANA_FORWARD_HEADERS) names the caller's
			// span, so writing it here would re-parent Grafana's spans onto the
			// caller and cut mcp-grafana out of the middle of the trace. When
			// nothing was injected — tracing not wired up, or no active span —
			// the forwarded value is still applied, preserving the behaviour
			// operators relied on before the propagator existed.
			if _, ok := propagated[textproto.CanonicalMIMEHeaderKey(k)]; ok && clonedReq.Header.Get(k) != "" {
				continue
			}
			clonedReq.Header.Set(k, v)
		}
	}
	return t.underlying.RoundTrip(clonedReq)
}

// propagatedHeaderFields returns the canonicalised names of the headers the
// globally configured OTel TextMapPropagator writes when injecting trace
// context (e.g. traceparent, tracestate, baggage). Returns nil when no
// propagator is configured, i.e. when nothing is ever injected.
func propagatedHeaderFields() map[string]struct{} {
	fields := otel.GetTextMapPropagator().Fields()
	if len(fields) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(fields))
	for _, f := range fields {
		set[textproto.CanonicalMIMEHeaderKey(f)] = struct{}{}
	}
	return set
}

func NewExtraHeadersRoundTripper(rt http.RoundTripper, headers map[string]string) *ExtraHeadersRoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}
	return &ExtraHeadersRoundTripper{
		underlying: rt,
		headers:    headers,
	}
}

// AuthRoundTripper wraps an http.RoundTripper to add authentication headers.
// It supports on-behalf-of (OBO) auth via access/ID tokens, API key bearer
// auth, and HTTP basic auth, in that priority order.
type AuthRoundTripper struct {
	accessToken string
	idToken     string
	apiKey      string
	basicAuth   *url.Userinfo
	underlying  http.RoundTripper
}

func (rt *AuthRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clonedReq := req.Clone(req.Context())

	accessToken, idToken, apiKey, basicAuth := rt.accessToken, rt.idToken, rt.apiKey, rt.basicAuth
	cfg := GrafanaConfigFromContext(req.Context())
	if cfg.AccessToken != "" {
		accessToken = cfg.AccessToken
	}
	if cfg.IDToken != "" {
		idToken = cfg.IDToken
	}
	if cfg.APIKey != "" {
		apiKey = cfg.APIKey
	}
	if cfg.BasicAuth != nil {
		basicAuth = cfg.BasicAuth
	}

	if accessToken != "" && idToken != "" {
		clonedReq.Header.Set("X-Access-Token", accessToken)
		clonedReq.Header.Set("X-Grafana-Id", idToken)
	} else if apiKey != "" {
		clonedReq.Header.Set("Authorization", "Bearer "+apiKey)
	} else if basicAuth != nil {
		password, _ := basicAuth.Password()
		clonedReq.SetBasicAuth(basicAuth.Username(), password)
	}

	return rt.underlying.RoundTrip(clonedReq)
}

func NewAuthRoundTripper(rt http.RoundTripper, accessToken, idToken, apiKey string, basicAuth *url.Userinfo) *AuthRoundTripper {
	if rt == nil {
		rt = http.DefaultTransport
	}
	return &AuthRoundTripper{
		accessToken: accessToken,
		idToken:     idToken,
		apiKey:      apiKey,
		basicAuth:   basicAuth,
		underlying:  rt,
	}
}

// sensitiveHeaders lists HTTP header names whose values must be redacted in
// debug logs to prevent credential leakage (see #919).
var sensitiveHeaders = map[string]bool{
	"Authorization":                   true,
	"X-Access-Token":                  true,
	"X-Grafana-Id":                    true,
	"X-Grafana-Service-Account-Token": true,
	"X-Grafana-Api-Key":               true,
	"Cookie":                          true,
}

// redactHeaderValue masks the middle portion of a credential value,
// preserving the first 4 and last 4 characters for identification.
// Values shorter than 12 characters are fully replaced.
func redactHeaderValue(v string) string {
	if len(v) < 12 {
		return "[REDACTED]"
	}
	return v[:4] + "***" + v[len(v)-4:]
}

// debugLoggingRoundTripper logs HTTP requests and responses with sensitive
// headers redacted. It replaces the go-openapi Debug flag, which uses
// httputil.DumpRequestOut and exposes credentials in plaintext.
type debugLoggingRoundTripper struct {
	underlying http.RoundTripper
	logger     *slog.Logger
}

func (rt *debugLoggingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	redacted := req.Clone(req.Context())
	redacted.Body = nil
	for name := range sensitiveHeaders {
		if v := redacted.Header.Get(name); v != "" {
			redacted.Header.Set(name, redactHeaderValue(v))
		}
	}
	if dump, err := httputil.DumpRequestOut(redacted, false); err == nil {
		rt.logger.Debug(string(dump))
	}

	resp, err := rt.underlying.RoundTrip(req)
	if err != nil {
		return resp, err
	}

	if dump, dumpErr := httputil.DumpResponse(resp, false); dumpErr == nil {
		rt.logger.Debug(string(dump))
	}
	return resp, nil
}

// transportOptions controls which middleware layers BuildTransport includes.
type transportOptions struct {
	withoutAuth      bool
	withoutOrgID     bool
	withoutOtel      bool
	withoutUserAgent bool
}

// TransportOption configures optional behaviour of BuildTransport.
type TransportOption func(*transportOptions)

// WithoutAuth skips the authentication middleware layer.
// Use this when the HTTP client library handles auth itself (e.g. OnCall, incident).
func WithoutAuth() TransportOption {
	return func(o *transportOptions) { o.withoutAuth = true }
}

// WithoutOrgID skips the X-Grafana-Org-Id header layer.
func WithoutOrgID() TransportOption {
	return func(o *transportOptions) { o.withoutOrgID = true }
}

// WithoutOtel skips the otelhttp tracing wrapper.
func WithoutOtel() TransportOption {
	return func(o *transportOptions) { o.withoutOtel = true }
}

// WithoutUserAgent skips the User-Agent header layer.
func WithoutUserAgent() TransportOption {
	return func(o *transportOptions) { o.withoutUserAgent = true }
}

// transportCacheKey identifies the settings a cached transport was built from.
type transportCacheKey struct {
	socks5ProxyURL string
	hasTLSConfig   bool
	tlsConfig      TLSConfig
}

// fileStamp tells whether a file changed since it was read.
type fileStamp struct {
	size    int64
	modTime int64
}

// cachedTransport is a transport with the state of the TLS files it was built from.
type cachedTransport struct {
	transport http.RoundTripper
	files     [3]fileStamp
}

var (
	transportCacheMu sync.Mutex
	transportCache   = map[transportCacheKey]cachedTransport{}
)

// fileStamps returns the state of the certificate, key and CA files.
func (tc *TLSConfig) fileStamps() [3]fileStamp {
	var stamps [3]fileStamp
	if tc == nil {
		return stamps
	}
	for i, path := range []string{tc.CertFile, tc.KeyFile, tc.CAFile} {
		if path == "" {
			continue
		}
		if info, err := os.Stat(path); err == nil {
			stamps[i] = fileStamp{size: info.Size(), modTime: info.ModTime().UnixNano()}
		}
	}
	return stamps
}

// baseTransport returns base with the SOCKS5 proxy and TLS settings from cfg
// applied. An *http.Transport owns its connection pool and tools build a
// transport on every call, so the one derived from http.DefaultTransport is
// shared until the TLS files change on disk. A transport passed in by the
// caller is not cached, because its lifetime belongs to the caller.
func baseTransport(cfg *GrafanaConfig, base http.RoundTripper) (http.RoundTripper, error) {
	if (cfg.SOCKS5ProxyURL == "" && cfg.TLSConfig == nil) || base != http.DefaultTransport {
		return newBaseTransport(cfg, base)
	}

	key := transportCacheKey{socks5ProxyURL: cfg.SOCKS5ProxyURL}
	if cfg.TLSConfig != nil {
		key.hasTLSConfig = true
		key.tlsConfig = *cfg.TLSConfig
	}
	files := cfg.TLSConfig.fileStamps()

	transportCacheMu.Lock()
	defer transportCacheMu.Unlock()

	cached, ok := transportCache[key]
	if ok && cached.files == files {
		return cached.transport, nil
	}
	transport, err := newBaseTransport(cfg, base)
	if err != nil {
		return nil, err
	}
	if ok {
		if t, isTransport := cached.transport.(*http.Transport); isTransport {
			t.CloseIdleConnections()
		}
	}
	transportCache[key] = cachedTransport{transport: transport, files: files}
	return transport, nil
}

func newBaseTransport(cfg *GrafanaConfig, base http.RoundTripper) (http.RoundTripper, error) {
	// SOCKS5 proxy (applied to the innermost *http.Transport so the TLS layer
	// below clones it with the proxy already in place).
	if cfg.SOCKS5ProxyURL != "" {
		proxyURL, err := parseSOCKS5ProxyURL(cfg.SOCKS5ProxyURL)
		if err != nil {
			return nil, err
		}
		t, ok := base.(*http.Transport)
		if !ok {
			return nil, fmt.Errorf("SOCKS5 proxy requires the base transport to be an *http.Transport, got %T", base)
		}
		t = t.Clone()
		t.Proxy = http.ProxyURL(proxyURL)
		base = t
	}
	transport := base

	// TLS
	if cfg.TLSConfig != nil {
		t, ok := base.(*http.Transport)
		if !ok {
			t = http.DefaultTransport.(*http.Transport).Clone()
		}
		var err error
		transport, err = cfg.TLSConfig.HTTPTransport(t)
		if err != nil {
			return nil, fmt.Errorf("failed to create TLS transport: %w", err)
		}
	}
	return transport, nil
}

// BuildTransport constructs an http.RoundTripper with the standard middleware
// chain derived from cfg. The default chain (innermost to outermost) is:
//
//	base → TLS → redirectGuard → debugLogging → rateLimitRetry → Auth → ExtraHeaders → OrgID → UserAgent → otelhttp
//
// rateLimitRetry retries 429s (and 503s with Retry-After) below the header
// layers, so every attempt carries the same headers and is debug-logged.
//
// Auth is innermost among the header-setting layers so that credentials take
// precedence over any forwarded/extra headers with the same keys.
//
// When cfg.Debug is true a debug-logging layer is added just above the base
// transport. It sees the fully-decorated request (all headers set by outer
// layers) and redacts sensitive values (Authorization, X-Access-Token, etc.)
// before writing request/response details to the logger.
//
// Individual layers can be disabled with WithoutAuth, WithoutOrgID, etc.
func BuildTransport(cfg *GrafanaConfig, base http.RoundTripper, opts ...TransportOption) (http.RoundTripper, error) {
	var options transportOptions
	for _, o := range opts {
		o(&options)
	}

	if base == nil {
		base = cfg.HTTPTransport()
	}

	transport, err := baseTransport(cfg, base)
	if err != nil {
		return nil, err
	}
	if !cfg.AllowCrossOriginRedirects {
		transport = &redirectGuardTransport{next: transport}
	}

	// Debug logging with redacted credentials (innermost among the
	// non-TLS layers so it sees the final request with all headers).
	if cfg.Debug {
		transport = &debugLoggingRoundTripper{
			underlying: transport,
			logger:     cfg.LoggerOrDefault(),
		}
	}

	transport = &rateLimitRetryTransport{next: transport}

	// Auth (innermost header layer — wins on conflicts with ExtraHeaders)
	if !options.withoutAuth {
		transport = NewAuthRoundTripper(transport, cfg.AccessToken, cfg.IDToken, cfg.APIKey, cfg.BasicAuth)
	}

	// Extra headers (always included so per-request context overrides work)
	transport = NewExtraHeadersRoundTripper(transport, cfg.ExtraHeaders)

	// Org ID (always included so per-request context overrides work)
	if !options.withoutOrgID {
		transport = NewOrgIDRoundTripper(transport, cfg.OrgID)
	}

	// User-Agent
	if !options.withoutUserAgent {
		if cfg.UserAgent != "" {
			transport = NewUserAgentTransport(transport, cfg.UserAgent)
		} else {
			transport = NewUserAgentTransport(transport)
		}
	}

	// OpenTelemetry HTTP tracing (outermost)
	if !options.withoutOtel {
		transport = otelhttp.NewTransport(transport)
	}
	if cfg.OverrideURL != "" {
		transport = &grafanaTargetTransport{baseURL: cfg.OverrideURL, next: transport}
	}

	return transport, nil
}

// Gets info from environment
func extractKeyGrafanaInfoFromEnv(logger *slog.Logger) (url, apiKey, tokenFile string, auth *url.Userinfo, orgId int64) {
	url, apiKey, tokenFile = urlAndAPIKeyFromEnv(logger)
	if url == "" {
		url = defaultGrafanaURL
	}
	auth = userAndPassFromEnv()
	orgId = orgIdFromEnv(logger)
	return
}

// Gets the Grafana URL from the environment unless the HTTP override middleware
// selected a target. Selected targets use only request-scoped credentials.
func extractKeyGrafanaInfoFromReq(req *http.Request, logger *slog.Logger) (grafanaUrl, apiKey string, auth *url.Userinfo, orgId int64) {
	if overrideURL, ok := req.Context().Value(grafanaOverrideKey{}).(string); ok && overrideURL != "" {
		// This path is reachable only through GrafanaURLOverrideMiddleware.
		// Never consult credentials from the environment for a selected target.
		return overrideURL, apiKeyFromHeaders(req), nil, orgIdFromHeaders(req, logger)
	}
	eUrl, eApiKey, _, eAuth, eOrgId := extractKeyGrafanaInfoFromEnv(logger)
	username, password, _ := req.BasicAuth()

	grafanaUrl = eUrl
	apiKey = apiKeyFromHeaders(req)

	// Fall back to the environment token when none was supplied in the request.
	if apiKey == "" {
		apiKey = eApiKey
	}

	// Use request basic auth if supplied; otherwise fall back to the environment.
	if username == "" && password == "" {
		auth = eAuth
	} else {
		auth = url.UserPassword(username, password)
	}

	// extract org ID from header, fall back to environment.
	// The org ID is not a secret, so it is not gated on the target URL.
	orgId = orgIdFromHeaders(req, logger)
	if orgId == 0 {
		orgId = eOrgId
	}

	return
}

// StdioContextFunc extracts or modifies the context for the stdio transport.
// Unlike httpContextFunc, it runs once at server startup rather than per call,
// since a stdio process serves exactly one session for its whole lifetime.
type StdioContextFunc func(ctx context.Context) context.Context

// ExtractGrafanaInfoFromEnv is a StdioContextFunc that extracts Grafana configuration from environment variables.
// It reads GRAFANA_URL and GRAFANA_SERVICE_ACCOUNT_TOKEN (or deprecated GRAFANA_API_KEY) environment variables and adds the configuration to the context for use by Grafana clients.
var ExtractGrafanaInfoFromEnv StdioContextFunc = func(ctx context.Context) context.Context {
	// Get existing config or create a new one.
	// This will respect the existing debug flag, if set.
	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()

	u, apiKey, tokenFile, basicAuth, orgID := extractKeyGrafanaInfoFromEnv(logger)
	parsedURL, err := url.Parse(u)
	if err != nil {
		panic(fmt.Errorf("invalid Grafana URL %s: %w", u, err))
	}

	extraHeaders := extraHeadersFromEnv(logger)

	logger.Info("Using Grafana configuration", "url", parsedURL.Redacted(), "api_key_set", apiKey != "", "token_file_set", tokenFile != "", "basic_auth_set", basicAuth != nil, "org_id", orgID, "extra_headers_count", len(extraHeaders))
	config.URL = u
	config.APIKey = apiKey
	config.TokenFile = tokenFile
	config.BasicAuth = basicAuth
	config.OrgID = orgID
	config.ExtraHeaders = extraHeaders
	return WithGrafanaConfig(ctx, config)
}

// TokenFileRefreshMiddleware re-reads config.TokenFile on every call. The HTTP
// transports already resolve the token per request, so register it for stdio
// only. An unreadable or empty file keeps the token last applied and never
// fails the call: a Kubernetes Secret mounted as a volume is briefly empty or
// half-written while it is updated.
func TokenFileRefreshMiddleware() mcp.Middleware {
	var (
		mu             sync.Mutex
		applied        string
		seeded         bool
		cachedIncident *incident.Client // rebuilt client for applied; nil when stale
	)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			cfg := GrafanaConfigFromContext(ctx)
			if cfg.TokenFile == "" {
				return next(ctx, method, req)
			}

			// Seed from the token resolved at startup, so a file that is
			// unreadable on the very first call still authenticates.
			mu.Lock()
			if !seeded {
				applied = cfg.APIKey
				seeded = true
			}
			previous := applied
			mu.Unlock()

			token, err := os.ReadFile(cfg.TokenFile)
			apiKey := strings.TrimSpace(string(token))
			if err != nil || apiKey == "" {
				if err != nil {
					cfg.LoggerOrDefault().Warn("Failed to re-read GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE, keeping the previous token", "path", cfg.TokenFile, "error", err)
				} else {
					cfg.LoggerOrDefault().Warn("GRAFANA_SERVICE_ACCOUNT_TOKEN_FILE is empty, keeping the previous token", "path", cfg.TokenFile)
				}
				apiKey = previous
				if apiKey == "" {
					return next(ctx, method, req)
				}
			}

			// Always carry the token on the request context: the tool call needs
			// it even when it is unchanged since the last call.
			startupKey := cfg.APIKey
			cfg.APIKey = apiKey
			ctx = WithGrafanaConfig(ctx, cfg)

			_, hasIncident := ctx.Value(incidentClientKey{}).(*incident.Client)
			// True for every call whose token differs from the startup client's,
			// not only the call that observed the rotation: each call starts from
			// the startup context, so the rebuilt client must be injected again.
			needsInjection := hasIncident && apiKey != startupKey

			mu.Lock()
			if apiKey != applied {
				applied = apiKey
				cachedIncident = nil
			}
			cached := cachedIncident
			mu.Unlock()

			// The Incident client bakes its bearer token in when it is built, so
			// the startup client keeps the token it saw then. Reuse the cached
			// rebuild while the token is unchanged.
			if needsInjection {
				if cached == nil {
					cached = newIncidentClientFromConfig(ctx, cfg.URL, apiKey)
					// Cache only if the token applied is still this one: a
					// concurrent call may have applied a newer token while this
					// client was built, and caching it would then go stale.
					mu.Lock()
					if apiKey == applied {
						cachedIncident = cached
					}
					mu.Unlock()
				}
				ctx = context.WithValue(ctx, incidentClientKey{}, cached)
			}
			return next(ctx, method, req)
		}
	}
}

// httpContextFunc extracts or modifies the context for HTTP-based transports
// (SSE and streamable HTTP). In the go-sdk, it is invoked per JSON-RPC call
// (via GrafanaContextMiddleware reading Request.GetExtra().Header), not once
// per connection, so request-scoped auth/org headers are honored even when
// multiple calls share one underlying session.
type httpContextFunc func(ctx context.Context, req *http.Request) context.Context

// ExtractGrafanaInfoFromHeaders is a HTTPContextFunc that extracts request-scoped Grafana configuration from HTTP headers.
// The Grafana URL comes from GRAFANA_URL unless an authorized request override
// was authorized. Only the configured URL permits environment credential fallbacks.
// Headers listed in GRAFANA_FORWARD_HEADERS are copied from the incoming request and merged with GRAFANA_EXTRA_HEADERS.
var ExtractGrafanaInfoFromHeaders httpContextFunc = func(ctx context.Context, req *http.Request) context.Context {
	// Get existing config or create a new one.
	// This will respect the existing debug flag, if set.
	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()

	u, apiKey, basicAuth, orgID := extractKeyGrafanaInfoFromReq(req, logger)
	if overrideURL, ok := req.Context().Value(grafanaOverrideKey{}).(string); ok && overrideURL != "" {
		// Environment-provided headers and client certificates can contain
		// credentials just as the service account token can.
		config.OverrideURL = overrideURL
		config.AccessToken = ""
		config.IDToken = ""
		if config.TLSConfig != nil {
			tlsConfig := *config.TLSConfig
			tlsConfig.CertFile = ""
			tlsConfig.KeyFile = ""
			tlsConfig.SkipVerify = false
			config.TLSConfig = &tlsConfig
		}
		config.BaseTransport = nil
		config.ExtraHeaders = forwardedHeadersFromRequest(req)
	} else {
		config.ExtraHeaders = mergeHeaders(extraHeadersFromEnv(logger), forwardedHeadersFromRequest(req))
	}

	config.URL = u
	config.APIKey = apiKey
	config.BasicAuth = basicAuth
	config.OrgID = orgID

	return WithGrafanaConfig(ctx, config)
}

// WithOnBehalfOfAuth adds the Grafana access token and user token to the Grafana config.
// These tokens enable on-behalf-of authentication in Grafana Cloud, allowing the MCP server to act on behalf of a specific user with their permissions.
func WithOnBehalfOfAuth(ctx context.Context, accessToken, userToken string) (context.Context, error) {
	if accessToken == "" || userToken == "" {
		return nil, fmt.Errorf("neither accessToken nor userToken can be empty")
	}
	cfg := GrafanaConfigFromContext(ctx)
	cfg.AccessToken = accessToken
	cfg.IDToken = userToken
	return WithGrafanaConfig(ctx, cfg), nil
}

// MustWithOnBehalfOfAuth adds the access and user tokens to the context, panicking if either are empty.
// This is a convenience wrapper around WithOnBehalfOfAuth for cases where token validation has already occurred.
func MustWithOnBehalfOfAuth(ctx context.Context, accessToken, userToken string) context.Context {
	ctx, err := WithOnBehalfOfAuth(ctx, accessToken, userToken)
	if err != nil {
		panic(err)
	}
	return ctx
}

type grafanaClientKey struct{}

// GrafanaClient wraps the Grafana HTTP API client with additional metadata
// fetched from the Grafana instance, such as the public URL.
// This allows the MCP server to generate user-facing links using the public URL
// even when it accesses Grafana via an internal URL.
type GrafanaClient struct {
	*client.GrafanaHTTPAPI

	// PublicURL is the public-facing URL of the Grafana instance, from the
	// appUrl field of /api/frontend/settings. It may differ from the configured
	// URL when the MCP server accesses Grafana via an internal URL behind a load
	// balancer or reverse proxy.
	//
	// Building a client makes no network calls, so this is only set when an
	// earlier fetch already cached the value. Read it through GrafanaPublicURL,
	// which fetches the settings on first use.
	PublicURL string

	// Version is the Grafana version reported by buildInfo.version in
	// /api/frontend/settings (e.g. "12.1.0"). Like PublicURL, it is only set
	// when the value was already cached when the client was built. Read it
	// through GrafanaVersion, which fetches on first use. The empty string
	// means "unknown", never "old".
	Version string

	// settingsConfig is the configuration used to fetch /api/frontend/settings
	// lazily, on the first read of the public URL or version.
	settingsConfig *GrafanaConfig

	// identity caches /api/user for the tool call log; nil means no cache.
	identity *identityCache

	// permissions caches the caller's actions for the tool permission filter;
	// nil means no cache.
	permissions *permissionsCache
}

// loadSharedSettings returns the org-independent frontend settings for this
// client's Grafana instance, fetching them on first use. Successful fetches
// are cached per Grafana URL, so later calls cost nothing.
func (gc *GrafanaClient) loadSharedSettings(ctx context.Context) (sharedSettings, bool) {
	if gc.settingsConfig == nil {
		return sharedSettings{}, false
	}
	config := *gc.settingsConfig
	requestConfig := GrafanaConfigFromContext(ctx)
	// Shared clients keep connection settings. The lazy fetch still needs
	// the credentials of the request that triggered it.
	if requestConfig.AccessToken != "" || requestConfig.IDToken != "" {
		config.AccessToken = requestConfig.AccessToken
		config.IDToken = requestConfig.IDToken
	}
	return cachedSharedSettings(&config)
}

// GrafanaPublicURL returns the public-facing URL of the Grafana instance for
// the client in ctx, from the appUrl field of /api/frontend/settings. The
// settings are fetched on first use and cached per Grafana URL. It returns ""
// when there is no client in ctx, the instance reports no appUrl, or the
// settings endpoint is unavailable; callers should fall back to the configured
// URL.
func GrafanaPublicURL(ctx context.Context) string {
	gc := GrafanaClientFromContext(ctx)
	if gc == nil {
		return ""
	}
	if gc.PublicURL != "" {
		return gc.PublicURL
	}
	settings, ok := gc.loadSharedSettings(ctx)
	if !ok {
		return ""
	}
	return settings.AppURL
}

func makeBasePath(path string) string {
	return strings.Join([]string{strings.TrimRight(path, "/"), "api"}, "/")
}

// sharedSettingsCache caches the org-independent half of a successful
// /api/frontend/settings fetch — the public URL and the Grafana version —
// keyed by Grafana URL. Neither field varies by org, so partitioning this
// cache by org would just multiply identical requests.
//
// Only successful fetches are cached, so a transient error at startup is
// retried rather than pinned for the process lifetime. A fetch that succeeds
// but omits a field IS cached: "this instance does not report a version" is a
// real answer, and re-asking on every call would not produce a better one.
var sharedSettingsCache sync.Map // map[string]sharedSettings (grafanaURL -> settings)

// ResetFrontendSettingsCacheForTesting forgets every cached
// /api/frontend/settings answer: the public URL, the version and the namespace.
// Exported for testing only.
//
// The caches are keyed by Grafana URL and live for the process. Tests start
// many fake Grafana servers on 127.0.0.1 with random ports, and a port can be
// reused by a later server. Without a reset, that server's test reads the
// answer of the earlier one.
func ResetFrontendSettingsCacheForTesting() {
	sharedSettingsCache.Clear()
	namespaceCache.Purge()
}

// frontendSettingsFlight deduplicates concurrent /api/frontend/settings fetches,
// preventing thundering-herd HTTP requests and races where a failing goroutine
// could overwrite a successful result. It is keyed by (URL, OrgID) — the widest
// key any consumer needs — because the namespace field is org-scoped even
// though the cached public URL and version are not.
var frontendSettingsFlight singleflight.Group

// sharedSettings holds the parts of /api/frontend/settings that do not depend
// on the requesting org, and so can be cached per Grafana URL.
type sharedSettings struct {
	AppURL  string
	Version string
}

// settingsResult pairs the fetched settings with the fetch error, if any.
// singleflight hands back a single value, and success cannot be inferred from
// the value itself: an instance may legitimately report none of these fields,
// which is a successful fetch that happens to be empty. The error is carried
// rather than a bool so callers can tell "could not reach Grafana" from
// "reached it, and it reports nothing" -- namespace resolution must not guess
// in the first case.
type settingsResult struct {
	settings frontendSettings
	err      error
}

// inertForwardedHeaders are trace-propagation headers that an operator may still
// list in GRAFANA_FORWARD_HEADERS (older docs recommended it) but that never
// identify a caller.
var inertForwardedHeaders = []string{"traceparent", "tracestate", "baggage"}

// frontendSettingsKey builds the cache key shared by the namespace cache and
// the fetch singleflight: (URL, OrgID), plus a credential fingerprint when no
// org is pinned.
//
// With an OrgID the request carries X-Grafana-Org-Id, so the namespace is a
// property of (URL, OrgID) alone. Without one, Grafana answers for the org the
// credential itself belongs to (a service-account token is bound to one org, a
// user to their current org), so callers with different credentials must not
// share a slot.
//
// On-behalf-of tokens are deliberately not part of the fingerprint, matching
// the client cache key (see withoutOnBehalfOfTokens): they rotate, and keying
// on them would turn every rotation into another settings fetch. Neither are
// W3C trace headers: they change on every request and say nothing about the
// caller (see inertForwardedHeaders). Any other forwarded header is part of
// the caller's identity as far as this key can tell, so one that changes on
// every request costs a settings fetch per call, as it already costs a client.
func frontendSettingsKey(cfg *GrafanaConfig) string {
	if cfg.OrgID != 0 {
		return fmt.Sprintf("%s|%d", cfg.URL, cfg.OrgID)
	}
	h := sha256.New()
	h.Write([]byte(cfg.APIKey + "\x00"))
	if cfg.BasicAuth != nil {
		password, _ := cfg.BasicAuth.Password()
		h.Write([]byte(cfg.BasicAuth.Username() + "\x00" + password))
	}
	h.Write([]byte{0})
	for _, name := range slices.Sorted(maps.Keys(cfg.ExtraHeaders)) {
		if slices.ContainsFunc(inertForwardedHeaders, func(inert string) bool { return strings.EqualFold(inert, name) }) {
			continue
		}
		h.Write([]byte(name + "\x00" + cfg.ExtraHeaders[name] + "\x00"))
	}
	return fmt.Sprintf("%s|0|%x", cfg.URL, h.Sum(nil)[:8])
}

// loadFrontendSettings fetches /api/frontend/settings and populates every cache
// that a consumer of that endpoint reads: the URL-keyed sharedSettingsCache and
// the org-keyed namespaceCache. It is the single point at which this endpoint is
// requested, so one round trip serves the public URL, the version, and the
// namespace instead of one round trip each.
//
// Concurrent callers with the same frontendSettingsKey are coalesced via
// singleflight.
// Failures are not cached.
func loadFrontendSettings(cfg *GrafanaConfig) (frontendSettings, error) {
	key := frontendSettingsKey(cfg)

	result, _, _ := frontendSettingsFlight.Do(key, func() (any, error) {
		// Double-check the caches inside the singleflight: another goroutine may
		// have populated them between this caller's own lookup and this closure
		// starting. The namespace and the shared fields are cached separately, so
		// the fetch is only skippable when both are present.
		if cachedShared, sharedOK := sharedSettingsCache.Load(cfg.URL); sharedOK {
			if cachedNS, nsOK := namespaceCache.Get(key); nsOK {
				s := cachedShared.(sharedSettings)
				return settingsResult{frontendSettings{
					AppURL:    s.AppURL,
					Namespace: cachedNS,
					Version:   s.Version,
				}, nil}, nil
			}
		}

		// Detached context with timeout so a cancelled caller doesn't fail the
		// fetch for all waiters; re-inject the GrafanaConfig so the request
		// carries the right auth and Org-ID header.
		fetchCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		fetchCtx = WithGrafanaConfig(fetchCtx, *cfg)

		settings, err := doFetchFrontendSettings(fetchCtx, cfg)
		if err != nil {
			// Don't cache failures, so a transient error is retried.
			return settingsResult{err: err}, nil
		}

		sharedSettingsCache.Store(cfg.URL, sharedSettings{
			AppURL:  settings.AppURL,
			Version: settings.Version,
		})
		// An absent namespace is not cached: unlike the version, there is a
		// cheap org-derived fallback, and caching the miss would pin it.
		if settings.Namespace != "" {
			namespaceCache.Add(key, settings.Namespace)
		}

		return settingsResult{settings, nil}, nil
	})

	r := result.(settingsResult)
	return r.settings, r.err
}

// cachedSharedSettings returns the org-independent settings for cfg's Grafana
// URL, fetching them only if they are not already cached.
func cachedSharedSettings(cfg *GrafanaConfig) (sharedSettings, bool) {
	if cached, ok := sharedSettingsCache.Load(cfg.URL); ok {
		return cached.(sharedSettings), true
	}

	settings, err := loadFrontendSettings(cfg)
	if err == nil {
		return sharedSettings{AppURL: settings.AppURL, Version: settings.Version}, true
	}

	// This org's fetch failed, but these fields do not depend on the org, and
	// the fetch singleflight is keyed by (URL, OrgID) — so a fetch for another
	// org may have populated them while this one was in flight. Prefer that over
	// reporting unknown, which is what a URL-keyed flight would have given us.
	if cached, ok := sharedSettingsCache.Load(cfg.URL); ok {
		return cached.(sharedSettings), true
	}
	return sharedSettings{}, false
}

// frontendSettings holds the subset of /api/frontend/settings that the MCP
// server cares about.
type frontendSettings struct {
	// AppURL is the public-facing URL (appUrl) of the Grafana instance.
	AppURL string
	// Namespace is the Kubernetes-style namespace for the requesting org,
	// computed server-side by Grafana's namespacer (e.g. "default", "org-2",
	// or "stacks-123" on Grafana Cloud). Empty if not reported.
	Namespace string
	// Version is the Grafana version reported by buildInfo.version
	// (e.g. "12.1.0"). Empty if not reported.
	Version string
}

// doFetchFrontendSettings performs the actual HTTP request to fetch the
// Grafana frontend settings, returning the fields the MCP server uses.
//
// A non-nil error means the settings could not be retrieved (transport, network,
// non-200, read, or parse failure) -- the caller cannot know anything about the
// instance. A nil error means the settings were retrieved and parsed; the
// returned fields may still be empty if this Grafana version does not report
// them (e.g. the namespace field predates v10.2.3). Distinguishing the two lets
// namespace resolution avoid guessing when it simply could not reach Grafana.
func doFetchFrontendSettings(ctx context.Context, cfg *GrafanaConfig) (frontendSettings, error) {
	logger := cfg.LoggerOrDefault()
	settingsURL := cfg.URL + "/api/frontend/settings"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, settingsURL, nil)
	if err != nil {
		logger.Warn("Failed to create request for frontend settings", "error", err)
		return frontendSettings{}, fmt.Errorf("create frontend settings request: %w", err)
	}

	transport, err := BuildTransport(cfg, nil)
	if err != nil {
		logger.Warn("Failed to build transport for frontend settings request", "error", err)
		return frontendSettings{}, fmt.Errorf("build frontend settings transport: %w", err)
	}

	httpClient := &http.Client{
		Timeout:   5 * time.Second,
		Transport: transport,
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		logger.Warn("Failed to fetch frontend settings", "error", err)
		return frontendSettings{}, fmt.Errorf("fetch frontend settings: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		logger.Warn("Frontend settings request returned non-OK status", "status", resp.StatusCode)
		return frontendSettings{}, fmt.Errorf("frontend settings returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		logger.Warn("Failed to read frontend settings response", "error", err)
		return frontendSettings{}, fmt.Errorf("read frontend settings response: %w", err)
	}

	var settings struct {
		AppURL    string `json:"appUrl"`
		Namespace string `json:"namespace"`
		BuildInfo struct {
			Version string `json:"version"`
		} `json:"buildInfo"`
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		logger.Warn("Failed to parse frontend settings response", "error", err)
		return frontendSettings{}, fmt.Errorf("parse frontend settings response: %w", err)
	}

	publicURL := strings.TrimRight(settings.AppURL, "/")
	if publicURL != "" {
		logger.Info("Fetched public URL from Grafana frontend settings", "public_url", publicURL)
	}
	return frontendSettings{
		AppURL:    publicURL,
		Namespace: settings.Namespace,
		Version:   settings.BuildInfo.Version,
	}, nil
}

// namespaceCache caches the Kubernetes-style namespace per frontendSettingsKey:
// (Grafana URL, OrgID), and also the caller's credentials when no OrgID is set.
// Unlike the public URL and version, the namespace depends on the org, so this
// cache stays separate from sharedSettingsCache. Only non-empty results from frontend settings are cached;
// the OrgID-derived fallback is cheap and recomputed on each miss.
//
// Entries are written by loadFrontendSettings, so a fetch made for any consumer
// of /api/frontend/settings warms this cache too.
//
// It is bounded like the client caches: with no OrgID the key varies with the
// caller's forwarded headers, so a header that changes on every request (a
// request ID, say) would otherwise add an entry per call.
var namespaceCache = func() *lru.Cache[string, string] {
	c, _ := lru.New[string, string](clientCacheMaxSize) // fails only for a non-positive size
	return c
}()

// orgNamespace derives a Kubernetes-style namespace from an org ID, matching
// Grafana authlib's OrgNamespaceFormatter (org 1 / unset maps to "default").
func orgNamespace(orgID int64) string {
	if orgID <= 1 {
		return "default"
	}
	return fmt.Sprintf("org-%d", orgID)
}

// GrafanaNamespace returns the Kubernetes-style namespace to use for
// app-platform (/apis/*.grafana.app) API calls, given the Grafana config in ctx.
//
// The namespace is a property of the (instance, org) pair, not of any
// particular API group, so every app-platform tool — dashboards, provisioning,
// etc. — should resolve it through this function. The org is taken from
// GrafanaConfig.OrgID, which a per-call orgId override (see
// OrgIDOverrideMiddleware) or the X-Grafana-Org-Id header can set, so this is
// what makes multi-org selection work consistently across tools.
//
// It resolves the namespace reported by /api/frontend/settings, which is correct
// for both single-tenant ("default" / "org-N") and Grafana Cloud ("stacks-{id}"),
// caching successful results per frontendSettingsKey (URL and OrgID, plus the
// caller's credentials when no OrgID is set).
//
// If the settings endpoint cannot be reached (transport/network/non-200), it
// returns an error rather than guessing: the namespace field predates every
// /apis/* API this resolves for (it shipped in Grafana v10.2.3), so any instance
// new enough to serve those APIs reports it, and guessing the OrgID-derived
// namespace would silently misroute on Grafana Cloud (where it is "stacks-{id}",
// not "org-N"). Because successful lookups are cached for the process lifetime,
// the cost of requiring success is at most one settings call per cache key.
//
// The one exception is a reachable instance that returns settings WITHOUT a
// namespace: that means a pre-v10.2.3 Grafana. Such an instance serves no
// /apis/* API and predates Grafana Cloud's "stacks-{id}" namespacing entirely,
// so it is necessarily org-based and orgNamespace ("default" / "org-N") is the
// correct answer. That value is not cached, so a later upgrade is picked up.
func GrafanaNamespace(ctx context.Context) (string, error) {
	cfg := GrafanaConfigFromContext(ctx)

	key := frontendSettingsKey(&cfg)
	if cached, ok := namespaceCache.Get(key); ok {
		return cached, nil
	}

	settings, err := loadFrontendSettings(&cfg)
	if err != nil {
		// Couldn't reach settings -- do not guess (would misroute on Cloud).
		return "", fmt.Errorf("resolve grafana namespace from /api/frontend/settings: %w", err)
	}
	if settings.Namespace == "" {
		// Reached settings but no namespace reported: pre-v10.2.3 Grafana, which
		// serves no /apis/* API and predates Cloud stacks namespacing. Derive it
		// from the OrgID; loadFrontendSettings deliberately does not cache that.
		return orgNamespace(cfg.OrgID), nil
	}
	return settings.Namespace, nil
}

// GrafanaVersion returns the version of the Grafana instance described by the
// context, as reported by buildInfo.version in /api/frontend/settings
// (e.g. "12.1.0").
//
// The settings are fetched on first use, with the GrafanaClient in ctx when
// there is one and the GrafanaConfig in ctx otherwise, and cached per Grafana
// URL, so later calls cost nothing.
//
// It fails soft: if the settings endpoint is unavailable, unauthorised, or
// omits buildInfo, it returns an empty string rather than an error. Callers
// MUST treat the empty string as "version unknown" and behave as they would
// without the information.
//
// Because unknown is indistinguishable from old here, do not use this to gate
// anything that must fail closed — a caller lacking permission to read the
// settings endpoint gets the same empty string as an ancient Grafana. Prefer
// capability detection (e.g. KubernetesClient.GroupVersions) for that, and
// keep this for advisory uses: error hints, tool descriptions, telemetry.
func GrafanaVersion(ctx context.Context) string {
	gc := GrafanaClientFromContext(ctx)
	if gc != nil && gc.Version != "" {
		return gc.Version
	}

	var settings sharedSettings
	var ok bool
	if gc != nil && gc.settingsConfig != nil {
		settings, ok = gc.loadSharedSettings(ctx)
	} else {
		cfg := GrafanaConfigFromContext(ctx)
		settings, ok = cachedSharedSettings(&cfg)
	}
	if !ok {
		return ""
	}
	return settings.Version
}

// GrafanaVersionIfKnown returns the Grafana version only when it is already
// known, and never issues a request to find out: it reads the GrafanaClient in
// ctx, then the settings cache a previous fetch populated, and returns ""
// otherwise.
//
// Use this instead of GrafanaVersion wherever a miss must not cost anything.
// GrafanaVersion falls through to cachedSharedSettings, which fetches
// /api/frontend/settings on a miss and does not cache failures — so on an
// instance where that endpoint is unreachable or forbidden, every call pays the
// client timeout and issues a request of its own. That is the right trade for
// a tool that needs the answer, and the wrong one for a caller that is merely
// describing what it happens to know (usage statistics), where it would add
// both latency and traffic the operator did not ask for.
//
// As with GrafanaVersion, "" means "unknown", never "old".
func GrafanaVersionIfKnown(ctx context.Context) string {
	if gc := GrafanaClientFromContext(ctx); gc != nil && gc.Version != "" {
		return gc.Version
	}
	cfg := GrafanaConfigFromContext(ctx)
	if cached, ok := sharedSettingsCache.Load(cfg.URL); ok {
		return cached.(sharedSettings).Version
	}
	return ""
}

// NewGrafanaClient creates a Grafana client with the provided URL and API key.
// The client is automatically configured with the correct HTTP scheme, debug settings from context, custom TLS configuration if present, and OpenTelemetry instrumentation for distributed tracing.
// Building a client makes no network calls. The Grafana instance's public URL and version come from /api/frontend/settings, which GrafanaPublicURL and GrafanaVersion fetch on first use.
// The org ID is read from the GrafanaConfig in the context, which should be set by ExtractGrafanaInfoFromEnv or ExtractGrafanaInfoFromHeaders before calling this function.
func NewGrafanaClient(ctx context.Context, grafanaURL, apiKey string, auth *url.Userinfo) *GrafanaClient {
	cfg := client.DefaultTransportConfig()

	var parsedURL *url.URL
	var err error

	if grafanaURL == "" {
		grafanaURL = defaultGrafanaURL
	}
	// Trim any trailing slash so every path built from grafanaURL below
	// (the OpenAPI client's base path, and the frontend-settings fetch) is
	// well-formed instead of double-slashed.
	grafanaURL = strings.TrimRight(grafanaURL, "/")

	parsedURL, err = url.Parse(grafanaURL)
	if err != nil {
		panic(fmt.Errorf("invalid Grafana URL: %w", err))
	}
	cfg.Host = parsedURL.Host
	cfg.BasePath = makeBasePath(parsedURL.Path)

	// The Grafana client will always prefer HTTPS even if the URL is HTTP,
	// so we need to limit the schemes to HTTP if the URL is HTTP.
	if parsedURL.Scheme == "http" {
		cfg.Schemes = []string{"http"}
	}

	if apiKey != "" {
		cfg.APIKey = apiKey
	}

	if auth != nil {
		cfg.BasicAuth = auth
	}

	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()
	// NOTE: we intentionally do NOT set cfg.Debug here. The go-openapi
	// runtime's Debug mode uses httputil.DumpRequestOut which prints
	// credentials in plaintext. Instead, BuildTransport adds a redacting
	// debug-logging layer when config.Debug is true (see #919).

	if config.OrgID > 0 {
		cfg.OrgID = config.OrgID
	}

	// Configure TLS if custom TLS configuration is provided
	if tlsConfig := config.TLSConfig; tlsConfig != nil {
		tlsCfg, err := tlsConfig.CreateTLSConfig()
		if err != nil {
			panic(fmt.Errorf("failed to create TLS config: %w", err))
		}
		cfg.TLSConfig = tlsCfg
		logger.Debug("Using custom TLS configuration",
			"cert_file", tlsConfig.CertFile,
			"ca_file", tlsConfig.CAFile,
			"skip_verify", tlsConfig.SkipVerify)
	}

	// Determine timeout - use config value if set, otherwise use default
	timeout := config.Timeout
	if timeout == 0 {
		timeout = DefaultGrafanaClientTimeout
	}

	logger.Debug("Creating Grafana client", "url", parsedURL.Redacted(), "api_key_set", apiKey != "", "basic_auth_set", config.BasicAuth != nil, "org_id", cfg.OrgID, "timeout", timeout, "extra_headers_count", len(config.ExtraHeaders))
	grafanaClient := client.NewHTTPClientWithConfig(strfmt.Default, cfg)

	// Some Grafana versions (v12+) and reverse proxies return JSON responses
	// with text/plain or text/html content-type headers. The default
	// TextConsumer cannot deserialize these into typed Go structs. Override
	// with JSONConsumer so the client can parse the response body correctly.
	// See: https://github.com/grafana/mcp-grafana/issues/635
	if rt, ok := grafanaClient.Transport.(*openapiclient.Runtime); ok {
		jsonConsumer := runtime.JSONConsumer()
		rt.Consumers[runtime.TextMime] = jsonConsumer
		rt.Consumers[runtime.HTMLMime] = jsonConsumer
	}

	// Replace the OpenAPI client's transport with one built by BuildTransport
	// so we get OTel tracing, user-agent, org-ID, and extra headers for free.
	// The OpenAPI client handles APIKey/BasicAuth itself, so we skip transport-
	// level auth and only inject OBO tokens (which the OpenAPI client doesn't
	// know about) via the AuthRoundTripper.
	transportInstalled := false
	v := reflect.ValueOf(grafanaClient.Transport)
	if v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
		if v.Kind() == reflect.Struct {
			transportField := v.FieldByName("Transport")
			if transportField.IsValid() && transportField.CanSet() {
				if _, ok := transportField.Interface().(http.RoundTripper); ok {
					var base http.RoundTripper
					if config.BaseTransport != nil {
						base = config.BaseTransport
					} else {
						base = &http.Transport{
							Proxy: http.ProxyFromEnvironment,
							DialContext: (&net.Dialer{
								Timeout:   timeout,
								KeepAlive: 30 * time.Second,
							}).DialContext,
							TLSHandshakeTimeout:   timeout,
							ResponseHeaderTimeout: timeout,
							ExpectContinueTimeout: 1 * time.Second,
							ForceAttemptHTTP2:     true,
							MaxIdleConns:          100,
							IdleConnTimeout:       90 * time.Second,
						}
					}
					// Use BuildTransport but skip APIKey/BasicAuth auth
					// (handled by the OpenAPI client). OBO tokens still need
					// transport-level injection since the OpenAPI client
					// doesn't support them natively.
					oboConfig := GrafanaConfig{
						AccessToken:               config.AccessToken,
						IDToken:                   config.IDToken,
						OrgID:                     config.OrgID,
						TLSConfig:                 config.TLSConfig,
						ExtraHeaders:              config.ExtraHeaders,
						OverrideURL:               config.OverrideURL,
						AllowCrossOriginRedirects: config.AllowCrossOriginRedirects,
						SOCKS5ProxyURL:            config.SOCKS5ProxyURL,
						Debug:                     config.Debug,
						Logger:                    config.Logger,
						UserAgent:                 config.UserAgent,
					}
					wrapped, err := BuildTransport(&oboConfig, base)
					if err != nil {
						if config.SOCKS5ProxyURL != "" {
							// Fail closed: a default transport would bypass the
							// configured proxy. Install a transport that rejects
							// every request so the failure surfaces as a graceful
							// tool error rather than aborting request handling
							// with a panic (matching the OnCall/incident paths).
							wrapped = failClosedTransport(err)
						} else {
							// No proxy configured; a TLS/transport build failure
							// here is a genuine misconfiguration with no safe
							// fallback. Panic matches the TLS error handling above.
							panic(fmt.Errorf("failed to build transport: %w", err))
						}
					}
					transportField.Set(reflect.ValueOf(wrapped))
					transportInstalled = true
					logger.Debug("HTTP tracing, user agent tracking, and timeout enabled for Grafana client", "timeout", timeout)
				}
			}
		}
	}
	if (config.SOCKS5ProxyURL != "" || config.OverrideURL != "") && !transportInstalled {
		// Fail closed: the reflection above could not reach the OpenAPI
		// client's transport field at all, so there is nowhere to install a
		// fail-closed transport and its default transport would bypass the
		// configured proxy. This is a defensive guard against a structural
		// change in the go-openapi runtime and is unreachable in practice.
		panic(fmt.Errorf("grafana OpenAPI client's guarded transport could not be replaced"))
	}

	// The public URL and version come from Grafana's frontend settings. They are
	// fetched lazily, on first use, so that building a client (which happens on
	// every HTTP JSON-RPC message, discovery included) never dials Grafana.
	fetchCfg := &GrafanaConfig{
		URL:                       grafanaURL,
		APIKey:                    apiKey,
		BasicAuth:                 auth,
		AccessToken:               config.AccessToken,
		IDToken:                   config.IDToken,
		TLSConfig:                 config.TLSConfig,
		ExtraHeaders:              config.ExtraHeaders,
		OverrideURL:               config.OverrideURL,
		AllowCrossOriginRedirects: config.AllowCrossOriginRedirects,
		SOCKS5ProxyURL:            config.SOCKS5ProxyURL,
		Logger:                    config.Logger,
		UserAgent:                 config.UserAgent,
	}
	gc := &GrafanaClient{
		GrafanaHTTPAPI: grafanaClient,
		settingsConfig: fetchCfg,
		identity:       &identityCache{},
		permissions:    &permissionsCache{},
	}
	// Fill the fields from the cache only; a miss is fetched on first use.
	if cached, ok := sharedSettingsCache.Load(grafanaURL); ok {
		settings := cached.(sharedSettings)
		gc.PublicURL = settings.AppURL
		gc.Version = settings.Version
	}
	return gc
}

// ExtractGrafanaClientFromEnv is a StdioContextFunc that creates and injects a Grafana client into the context.
// It uses configuration from GRAFANA_URL, GRAFANA_SERVICE_ACCOUNT_TOKEN (or deprecated GRAFANA_API_KEY), GRAFANA_USERNAME/PASSWORD environment variables to initialize
// the client with proper authentication.
var ExtractGrafanaClientFromEnv StdioContextFunc = func(ctx context.Context) context.Context {
	// Extract transport config from env vars
	logger := LoggerFromContext(ctx)
	grafanaURL, apiKey, _ := urlAndAPIKeyFromEnv(logger)
	if grafanaURL == "" {
		grafanaURL = defaultGrafanaURL
	}
	auth := userAndPassFromEnv()
	grafanaClient := NewGrafanaClient(ctx, grafanaURL, apiKey, auth)
	return WithGrafanaClient(ctx, grafanaClient)
}

// logDefaultOrg notes, at Debug level, that a request falls back to the
// default org. It runs on every JSON-RPC message, so it must not warn: the
// operator-facing warning is logged once at startup by WarnIfOrgIDUnset.
// Under dynamic multi-org the org is chosen per tool call, so an unset
// connection-level org is the expected starting point, not a misconfiguration.
func logDefaultOrg(logger *slog.Logger, config GrafanaConfig) {
	if config.OrgID == 0 && !DynamicMultiOrgEnabled {
		logger.Debug("No org ID found in request headers or environment variables, using default org. Set GRAFANA_ORG_ID or pass X-Grafana-Org-Id header to target a specific org.")
	}
}

// WarnIfOrgIDUnset logs one warning at startup when GRAFANA_ORG_ID is unset,
// since requests without an X-Grafana-Org-Id header then use the default org.
// It is silent under dynamic multi-org, where the org is chosen per tool call.
func WarnIfOrgIDUnset(logger *slog.Logger) {
	if DynamicMultiOrgEnabled || orgIdFromEnv(logger) != 0 {
		return
	}
	logger.Warn("GRAFANA_ORG_ID is not set, so requests without an X-Grafana-Org-Id header use the default org. Set GRAFANA_ORG_ID or pass X-Grafana-Org-Id to target a specific org.")
}

// ExtractGrafanaClientFromHeaders is a HTTPContextFunc that creates and injects a Grafana client into the context.
// It uses the resolved Grafana URL and request-scoped authentication headers.
var ExtractGrafanaClientFromHeaders httpContextFunc = func(ctx context.Context, req *http.Request) context.Context {
	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()
	logDefaultOrg(logger, config)

	// Extract transport config from request headers, and set it on the context.
	u, apiKey, basicAuth, _ := extractKeyGrafanaInfoFromReq(req, logger)
	logger.Debug("Creating Grafana client", "url", u, "api_key_set", apiKey != "", "basic_auth_set", basicAuth != nil)

	grafanaClient := NewGrafanaClient(ctx, u, apiKey, basicAuth)
	return WithGrafanaClient(ctx, grafanaClient)
}

// WithGrafanaClient sets the Grafana client in the context.
// The client can be retrieved using GrafanaClientFromContext and will be used by all Grafana-related tools in the MCP server.
func WithGrafanaClient(ctx context.Context, c *GrafanaClient) context.Context {
	return context.WithValue(ctx, grafanaClientKey{}, c)
}

// GrafanaClientFromContext retrieves the Grafana client from the context.
// Returns nil if no client has been set, which tools should handle gracefully with appropriate error messages.
func GrafanaClientFromContext(ctx context.Context) *GrafanaClient {
	c, ok := ctx.Value(grafanaClientKey{}).(*GrafanaClient)
	if !ok {
		return nil
	}
	return c
}

type kubernetesClientKey struct{}

// ExtractKubernetesClientFromEnv is a StdioContextFunc that creates and injects a
// Kubernetes-style API client into the context, used by tools that talk to
// Grafana's app-platform APIs (e.g. dashboard.grafana.app). On failure it injects
// a nil client; callers fall back to the legacy API.
var ExtractKubernetesClientFromEnv StdioContextFunc = func(ctx context.Context) context.Context {
	logger := LoggerFromContext(ctx)
	client, err := NewKubernetesClient(ctx)
	if err != nil {
		logger.Warn("Failed to create Kubernetes client; k8s APIs will be unavailable", "error", err)
		return WithKubernetesClient(ctx, nil)
	}
	return WithKubernetesClient(ctx, client)
}

// ExtractKubernetesClientFromHeaders is a HTTPContextFunc that creates and injects a
// Kubernetes-style API client into the context for HTTP/SSE transports.
var ExtractKubernetesClientFromHeaders httpContextFunc = func(ctx context.Context, req *http.Request) context.Context {
	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()
	client, err := NewKubernetesClient(ctx)
	if err != nil {
		logger.Warn("Failed to create Kubernetes client; k8s APIs will be unavailable", "error", err)
		return WithKubernetesClient(ctx, nil)
	}
	return WithKubernetesClient(ctx, client)
}

// WithKubernetesClient sets the Kubernetes-style API client in the context.
func WithKubernetesClient(ctx context.Context, c *KubernetesClient) context.Context {
	return context.WithValue(ctx, kubernetesClientKey{}, c)
}

// KubernetesClientFromContext retrieves the Kubernetes-style API client from the
// context. Returns nil if no client has been set (or creation failed); callers
// should handle nil by falling back to the legacy Grafana API.
func KubernetesClientFromContext(ctx context.Context) *KubernetesClient {
	c, ok := ctx.Value(kubernetesClientKey{}).(*KubernetesClient)
	if !ok {
		return nil
	}
	return c
}

type incidentClientKey struct{}

// newIncidentClient returns an incident client and its transport options.
// incident-go only sends bearer tokens, so without one AuthRoundTripper handles auth.
func newIncidentClient(incidentURL, apiKey string) (*incident.Client, []TransportOption) {
	client := incident.NewClient(incidentURL, apiKey)
	if apiKey == "" {
		client.BeforeRequest = nil
		return client, nil
	}
	return client, []TransportOption{WithoutAuth()}
}

// ExtractIncidentClientFromEnv is a StdioContextFunc that creates and injects a Grafana Incident client into the context.
// It configures the client using environment variables and applies any custom TLS settings from the context.
var ExtractIncidentClientFromEnv StdioContextFunc = func(ctx context.Context) context.Context {
	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()
	grafanaURL, apiKey, _ := urlAndAPIKeyFromEnv(logger)
	return context.WithValue(ctx, incidentClientKey{}, newIncidentClientFromConfig(ctx, grafanaURL, apiKey))
}

// newIncidentClientFromConfig builds an Incident client for grafanaURL and
// apiKey, applying the transport implied by the GrafanaConfig in ctx.
func newIncidentClientFromConfig(ctx context.Context, grafanaURL, apiKey string) *incident.Client {
	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()
	if grafanaURL == "" {
		grafanaURL = defaultGrafanaURL
	}
	incidentURL := fmt.Sprintf("%s/api/plugins/grafana-irm-app/resources/api/v1/", grafanaURL)
	parsedURL, err := url.Parse(incidentURL)
	if err != nil {
		panic(fmt.Errorf("invalid incident URL %s: %w", incidentURL, err))
	}
	logger.Debug("Creating Incident client", "url", parsedURL.Redacted(), "api_key_set", apiKey != "")
	client, opts := newIncidentClient(incidentURL, apiKey)

	// clientTransport applies the SOCKS5 fail-closed policy; on a non-proxy
	// build failure it returns ok=false and we keep the client's default.
	if transport, ok := config.clientTransport(nil, opts...); ok {
		client.HTTPClient.Transport = transport
	} else if config.OverrideURL != "" {
		client.HTTPClient.Transport = failClosedTransport(fmt.Errorf("grafana URL override transport could not be built"))
	}
	rejectIncidentErrorStatuses(client)
	return client
}

// ExtractIncidentClientFromHeaders is a HTTPContextFunc that creates and injects a Grafana Incident client into the context.
// It uses the resolved Grafana URL and request-scoped authentication and organization headers.
var ExtractIncidentClientFromHeaders httpContextFunc = func(ctx context.Context, req *http.Request) context.Context {
	config := GrafanaConfigFromContext(ctx)
	logger := config.LoggerOrDefault()
	grafanaURL, apiKey, _, orgID := extractKeyGrafanaInfoFromReq(req, logger)
	incidentURL := fmt.Sprintf("%s/api/plugins/grafana-irm-app/resources/api/v1/", grafanaURL)
	client, opts := newIncidentClient(incidentURL, apiKey)

	// Use orgID from the request headers rather than config, since
	// the incident client may be created with a different org context.
	config.OrgID = orgID
	// clientTransport applies the SOCKS5 fail-closed policy; on a non-proxy
	// build failure it returns ok=false and we keep the client's default.
	if transport, ok := config.clientTransport(nil, opts...); ok {
		client.HTTPClient.Transport = transport
	} else if config.OverrideURL != "" {
		client.HTTPClient.Transport = failClosedTransport(fmt.Errorf("grafana URL override transport could not be built"))
	}
	rejectIncidentErrorStatuses(client)

	return context.WithValue(ctx, incidentClientKey{}, client)
}

// WithIncidentClient sets the Grafana Incident client in the context.
// This client is used for managing incidents, activities, and other IRM (Incident Response Management) operations.
func WithIncidentClient(ctx context.Context, client *incident.Client) context.Context {
	return context.WithValue(ctx, incidentClientKey{}, client)
}

// IncidentClientFromContext retrieves the Grafana Incident client from the context.
// Returns nil if no client has been set, indicating that incident management features are not available.
func IncidentClientFromContext(ctx context.Context) *incident.Client {
	c, ok := ctx.Value(incidentClientKey{}).(*incident.Client)
	if !ok {
		return nil
	}
	return c
}

// ComposeStdioContextFuncs composes multiple StdioContextFuncs into a single one.
// Functions are applied in order, allowing each to modify the context before passing it to the next.
func ComposeStdioContextFuncs(funcs ...StdioContextFunc) StdioContextFunc {
	return func(ctx context.Context) context.Context {
		for _, f := range funcs {
			ctx = f(ctx)
		}
		return ctx
	}
}

// ComposeHTTPContextFuncs composes multiple httpContextFuncs into a single one.
// This enables chaining of context modifications for HTTP-based transports
// (SSE and streamable HTTP), allowing modular setup of authentication,
// clients, and configuration.
func ComposeHTTPContextFuncs(funcs ...httpContextFunc) httpContextFunc {
	return func(ctx context.Context, req *http.Request) context.Context {
		for _, f := range funcs {
			ctx = f(ctx, req)
		}
		return ctx
	}
}

// GrafanaContextMiddleware returns an mcp.Middleware that runs httpFn on
// every incoming JSON-RPC call for HTTP-based transports (streamable HTTP
// and SSE), synthesizing a minimal *http.Request from the call's headers
// so the existing httpContextFunc family is reused unchanged.
//
// This replaces the per-transport context-func hooks from mark3labs' SDK
// with a single hook that runs per call. When Extra.Header is populated
// (streamable HTTP POSTs, SSE message POSTs that forward headers), per-call
// auth/org-ID isolation is preserved. When headers are absent (SSE message
// POSTs from clients that don't forward headers), the httpContextFunc still
// runs with an empty header set, falling back to environment-variable config
// so tool handlers always have a valid GrafanaConfig/client.
//
// This middleware is registered only on HTTP transports (SSE, streamable
// HTTP) — never on stdio, which sets up its context once at startup via
// ComposedStdioContextFunc. It runs httpFn on every call: when the transport
// provides HTTP headers (streamable HTTP), they are forwarded for per-call
// auth/org isolation; when it does not (SSE message POSTs), httpFn runs
// with an empty header set and falls back to environment-variable config.
func GrafanaContextMiddleware(httpFn httpContextFunc) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			var header http.Header
			if extra := req.GetExtra(); extra != nil && extra.Header != nil {
				header = extra.Header
			} else {
				header = http.Header{}
			}
			// Carry ctx on the request: GrafanaURLOverrideMiddleware hands the
			// authorized target on as a request-context value, and the go-sdk
			// derives the handler ctx from the HTTP request's context.
			ctx = httpFn(ctx, (&http.Request{Header: header}).WithContext(ctx))
			return next(ctx, method, req)
		}
	}
}

// ComposedStdioContextFunc returns a StdioContextFunc that comprises all predefined StdioContextFuncs.
// It sets up the complete context for stdio transport including Grafana configuration, client initialization from environment variables, and incident management support.
func ComposedStdioContextFunc(config GrafanaConfig) StdioContextFunc {
	return ComposeStdioContextFuncs(
		func(ctx context.Context) context.Context {
			return WithGrafanaConfig(ctx, config)
		},
		ExtractGrafanaInfoFromEnv,
		ExtractGrafanaClientFromEnv,
		ExtractKubernetesClientFromEnv,
		ExtractIncidentClientFromEnv,
	)
}

// ComposedHTTPContextFunc returns a composed httpContextFunc that comprises all
// predefined HTTP context functions. It sets up the complete context for
// HTTP-based transports (SSE and streamable HTTP), extracting configuration
// from HTTP headers with environment variable fallbacks.
// If cache is non-nil, clients are cached by credentials to avoid per-request transport allocation.
func ComposedHTTPContextFunc(config GrafanaConfig, cache ...*ClientCache) httpContextFunc {
	grafanaExtractor, k8sExtractor, incidentExtractor := clientExtractors(cache)
	return ComposeHTTPContextFuncs(
		func(ctx context.Context, req *http.Request) context.Context {
			return WithGrafanaConfig(ctx, config)
		},
		ExtractGrafanaInfoFromHeaders,
		grafanaExtractor,
		k8sExtractor,
		incidentExtractor,
	)
}

// clientExtractors returns the appropriate client extraction functions,
// using cached versions if a cache is provided.
func clientExtractors(cache []*ClientCache) (grafana, k8s, incident httpContextFunc) {
	if len(cache) > 0 && cache[0] != nil {
		return extractGrafanaClientCached(cache[0]), extractKubernetesClientCached(cache[0]), extractIncidentClientCached(cache[0])
	}
	return ExtractGrafanaClientFromHeaders, ExtractKubernetesClientFromHeaders, ExtractIncidentClientFromHeaders
}
