package mcpgrafana

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	grafanaSessionCookieEnvVar     = "GRAFANA_SESSION_COOKIE"
	grafanaSessionCookieFileEnvVar = "GRAFANA_SESSION_COOKIE_FILE"

	// sessionCookieName is the Grafana cookie that carries the session token.
	sessionCookieName = "grafana_session"
	// sessionExpiryCookieName carries the epoch seconds the current token
	// expires at; Grafana refreshes both on rotation.
	sessionExpiryCookieName = "grafana_session_expiry"

	// sessionTokenRotatePath is the endpoint the Grafana web UI calls to
	// refresh a session token without re-authenticating.
	sessionTokenRotatePath = "/api/user/auth-tokens/rotate"

	// MinCookieRotationInterval bounds --cookie-rotation-interval from below,
	// so a typo cannot turn the MCP server into a rotation flood.
	MinCookieRotationInterval = time.Minute
)

// Environment variables mirroring the session-cookie flags, exported for the
// CLI's flag-over-environment resolution.
const (
	SessionCookieEnvVar           = grafanaSessionCookieEnvVar
	SessionCookieFileEnvVar       = grafanaSessionCookieFileEnvVar
	EnableCookieRotationEnvVar    = "GRAFANA_ENABLE_COOKIE_ROTATION"
	CookieRotationIntervalEnvVar  = "GRAFANA_COOKIE_ROTATION_INTERVAL"
)

// SessionCookieSource serves the current grafana_session cookie value and,
// when constructed with a cookie file, keeps that file updated as the token
// rotates. It exists for Grafana instances that authenticate the web UI with
// cookies only (for example behind an auth proxy or an SSO that issues no API
// tokens), so the MCP server can act as the browser session would.
//
// Rotation replaces the token: the previous grafana_session value stops
// working as soon as Grafana issues a new one. A source is therefore the
// single owner of the session it holds — do not point two servers at the same
// cookie file. The zero interval disables nothing here; see Run.
//
// Safe for concurrent use.
type SessionCookieSource struct {
	mu     sync.RWMutex
	value  string
	expiry int64

	// cookieFile is the Netscape-format file the cookie was loaded from, and
	// is rewritten in place on every rotation so restarts pick up the latest
	// token. Empty when the value came from GRAFANA_SESSION_COOKIE directly.
	cookieFile string

	logger *slog.Logger
}

// NewSessionCookieSource builds a source from a literal cookie value and/or a
// Netscape cookie file (the format browser extensions export). The file, when
// given, wins for reading and receives rotation updates; the literal value is
// the fallback when the file holds no grafana_session cookie. It is an error
// for neither to supply a value.
func NewSessionCookieSource(value, cookieFile string, logger *slog.Logger) (*SessionCookieSource, error) {
	if logger == nil {
		logger = slog.Default()
	}
	s := &SessionCookieSource{value: strings.TrimSpace(value), cookieFile: cookieFile, logger: logger}
	if cookieFile != "" {
		fileValue, expiry, err := readSessionCookieFile(cookieFile)
		if err != nil {
			return nil, err
		}
		if fileValue != "" {
			s.value = fileValue
			s.expiry = expiry
		}
	}
	if s.value == "" {
		return nil, fmt.Errorf("no grafana_session cookie found: pass --session-cookie or point --session-cookie-file at a Netscape cookie file containing one")
	}
	return s, nil
}

// sessionCookieFromEnv builds a source from GRAFANA_SESSION_COOKIE and
// GRAFANA_SESSION_COOKIE_FILE. It returns (nil, nil) when neither is set.
func sessionCookieFromEnv(logger *slog.Logger) (*SessionCookieSource, error) {
	value := getEnv(grafanaSessionCookieEnvVar)
	file := getEnv(grafanaSessionCookieFileEnvVar)
	if value == "" && file == "" {
		return nil, nil
	}
	return NewSessionCookieSource(value, file, logger)
}

// CookieHeader renders the Cookie header for the current token.
func (s *SessionCookieSource) CookieHeader() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sessionCookieName + "=" + s.value
}

// Value returns the current token value.
func (s *SessionCookieSource) Value() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value
}

// Expiry returns the epoch seconds the current token expires at, when known.
func (s *SessionCookieSource) Expiry() int64 {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.expiry
}

// Rotate refreshes the session token through the Grafana rotate endpoint and
// records the new cookies. baseURL is the Grafana instance the token belongs
// to; transport may be nil for the default. A failed rotation leaves the
// previous token in place, so the error is safe to log and retry.
func (s *SessionCookieSource) Rotate(ctx context.Context, baseURL string, transport http.RoundTripper) error {
	if transport == nil {
		transport = http.DefaultTransport
	}
	u := strings.TrimRight(baseURL, "/") + sessionTokenRotatePath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return fmt.Errorf("build rotate request: %w", err)
	}
	req.Header.Set("Cookie", s.CookieHeader())
	req.Header.Set("User-Agent", "mcp-grafana/"+Version())

	resp, err := transport.RoundTrip(req)
	if err != nil {
		return fmt.Errorf("rotate session cookie: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("rotate session cookie: Grafana rejected the current session (401); the cookie has likely expired, export a fresh one")
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("rotate session cookie: unexpected status %d", resp.StatusCode)
	}

	var newValue string
	var newExpiry int64
	for _, c := range resp.Cookies() {
		switch c.Name {
		case sessionCookieName:
			newValue = c.Value
		case sessionExpiryCookieName:
			newExpiry, _ = strconv.ParseInt(c.Value, 10, 64)
		}
	}
	if newValue == "" {
		// Some proxies strip Set-Cookie from API responses; without the new
		// token we cannot update, and the old one may already be invalid.
		return fmt.Errorf("rotate session cookie: response carried no %s cookie", sessionCookieName)
	}

	s.mu.Lock()
	previous := s.value
	s.value = newValue
	s.expiry = newExpiry
	s.mu.Unlock()
	s.logger.Info("Rotated Grafana session cookie", "previous", redactCookieValue(previous), "expiry", newExpiry)

	if s.cookieFile != "" {
		if err := writeSessionCookieFile(s.cookieFile, newValue, newExpiry); err != nil {
			// The in-memory token is already current; a stale file only
			// matters after a restart, so warn rather than fail.
			s.logger.Warn("Failed to persist rotated session cookie", "path", s.cookieFile, "error", err)
		}
	}
	return nil
}

// Run rotates the cookie immediately and then every interval until ctx is
// done. cfg supplies the Grafana instance (its URL, or GRAFANA_URL when
// unset) and the client settings rotation must honour — TLS, SOCKS5 proxy,
// extra headers, timeout — so a rotate reaches Grafana the same way the API
// client does. Each attempt gets its own timeout, so a hung rotate cannot
// stall the loop. Failures are logged and retried on the next tick.
func (s *SessionCookieSource) Run(ctx context.Context, cfg GrafanaConfig, interval time.Duration) {
	baseURL := normalizeGrafanaURL(cfg.URL)
	if baseURL == "" {
		baseURL = normalizeGrafanaURL(getEnv(grafanaURLEnvVar))
	}
	if baseURL == "" {
		baseURL = defaultGrafanaURL
	}
	// Strip the cookie itself from the rotation transport: Rotate sets the
	// Cookie header to the current value on each attempt, and the auth layer
	// would only duplicate it.
	rotationConfig := cfg
	rotationConfig.SessionCookie = nil
	transport, err := BuildTransport(&rotationConfig, nil)
	if err != nil {
		s.logger.Error("Session cookie rotation disabled: cannot build transport", "error", err)
		return
	}
	timeout := cfg.TimeoutOr(DefaultGrafanaClientTimeout)
	rotate := func() {
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := s.Rotate(attemptCtx, baseURL, transport); err != nil && ctx.Err() == nil {
			s.logger.Warn("Session cookie rotation failed; will retry", "error", err)
		}
	}
	rotate()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rotate()
		}
	}
}

// readSessionCookieFile scans a Netscape cookie file for grafana_session and
// grafana_session_expiry, returning the token and its expiry epoch.
func readSessionCookieFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("read cookie file %s: %w", path, err)
	}
	defer f.Close()

	var value string
	var expiry int64
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Split(strings.TrimRight(scanner.Text(), "\r"), "\t")
		if len(fields) != 7 || fields[0] == "#" {
			continue
		}
		switch fields[5] {
		case sessionCookieName:
			value = fields[6]
		case sessionExpiryCookieName:
			expiry, _ = strconv.ParseInt(fields[6], 10, 64)
		}
	}
	if err := scanner.Err(); err != nil {
		return "", 0, fmt.Errorf("scan cookie file %s: %w", path, err)
	}
	return value, expiry, nil
}

// writeSessionCookieFile rewrites the grafana_session and
// grafana_session_expiry rows of a Netscape cookie file, leaving every other
// line untouched, and appends the rows when they are missing. The file is
// replaced atomically.
func writeSessionCookieFile(path, value string, expiry int64) error {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read cookie file %s: %w", path, err)
	}

	expiryStr := strconv.FormatInt(expiry, 10)
	var b strings.Builder
	sessionSeen, expirySeen := false, false
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimRight(line, "\r")
		fields := strings.Split(trimmed, "\t")
		switch {
		case len(fields) == 7 && fields[0] != "#" && fields[5] == sessionCookieName:
			fields[4] = expiryStr
			fields[6] = value
			trimmed = strings.Join(fields, "\t")
			sessionSeen = true
		case len(fields) == 7 && fields[0] != "#" && fields[5] == sessionExpiryCookieName:
			fields[4] = expiryStr
			fields[6] = expiryStr
			trimmed = strings.Join(fields, "\t")
			expirySeen = true
		}
		b.WriteString(trimmed)
		b.WriteString("\n")
	}
	domain := cookieFileDomain(string(raw))
	if !sessionSeen {
		fmt.Fprintf(&b, "%s\tTRUE\t/\tFALSE\t%s\t%s\t%s\n", domain, expiryStr, sessionCookieName, value)
	}
	if !expirySeen {
		fmt.Fprintf(&b, "%s\tTRUE\t/\tFALSE\t%s\t%s\t%s\n", domain, expiryStr, sessionExpiryCookieName, expiryStr)
	}

	// Windows renames fail across volumes and open handles, and so does any
	// cross-filesystem rename (EXDEV). Write the temporary file beside the
	// target, which also keeps the swap atomic on POSIX; a bare filename
	// resolves to the working directory rather than a system temp dir on
	// another volume.
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	temporary, err := os.CreateTemp(dir, "."+name+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary cookie file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if _, err := temporary.WriteString(b.String()); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("write temporary cookie file %s: %w", temporaryPath, err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close temporary cookie file %s: %w", temporaryPath, err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("publish cookie file %s: %w", path, err)
	}
	return nil
}

// cookieFileDomain picks the domain for appended rows: the one the existing
// grafana cookies already use, or the GRAFANA_URL host for a file without
// them.
func cookieFileDomain(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(fields) == 7 && fields[0] != "#" && (fields[5] == sessionCookieName || fields[5] == sessionExpiryCookieName) {
			return fields[0]
		}
	}
	if u, err := url.Parse(normalizeGrafanaURL(getEnv(grafanaURLEnvVar))); err == nil && u.Host != "" {
		return u.Hostname()
	}
	return ""
}

// redactCookieValue masks a cookie value for logs, keeping just enough to
// recognize it. Same shape as redactHeaderValue in mcpgrafana.go.
func redactCookieValue(v string) string {
	if len(v) < 12 {
		return "[REDACTED]"
	}
	return v[:4] + "***" + v[len(v)-4:]
}
