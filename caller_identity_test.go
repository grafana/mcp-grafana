package mcpgrafana

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func clearSharedCredentialEnv(t *testing.T) {
	t.Helper()
	for _, name := range sharedCredentialEnvVars {
		t.Setenv(name, "")
	}
	t.Setenv(grafanaExtraHeadersEnvVar, "")
}

func TestSharedCredentialsFromEnv(t *testing.T) {
	clearSharedCredentialEnv(t)
	assert.Empty(t, SharedCredentialsFromEnv(nil))

	t.Setenv(grafanaServiceAccountTokenEnvVar, "sa-secret")
	t.Setenv(grafanaUsernameEnvVar, "admin")
	assert.Equal(t, []string{grafanaServiceAccountTokenEnvVar, grafanaUsernameEnvVar}, SharedCredentialsFromEnv(nil))
}

func TestSharedCredentialsFromEnv_ExtraHeaders(t *testing.T) {
	cases := []struct {
		name     string
		extra    string
		identity []string
		want     []string
	}{
		{name: "authorization", extra: `{"Authorization":"Bearer sa-secret"}`, want: []string{"GRAFANA_EXTRA_HEADERS[Authorization]"}},
		{name: "cookie any case", extra: `{"cookie":"grafana_session=sa-secret"}`, want: []string{"GRAFANA_EXTRA_HEADERS[cookie]"}},
		{name: "token header", extra: `{"X-Grafana-Service-Account-Token":"sa-secret"}`, want: []string{"GRAFANA_EXTRA_HEADERS[X-Grafana-Service-Account-Token]"}},
		{name: "identity header", extra: `{"X-Webauth-User":"admin"}`, identity: []string{"X-WEBAUTH-USER"}, want: []string{"GRAFANA_EXTRA_HEADERS[X-Webauth-User]"}},
		{name: "forwarded header", extra: `{"X-Forwarded-User":"svc"}`, want: []string{"GRAFANA_EXTRA_HEADERS[X-Forwarded-User]"}},
		{name: "forwarded header any case", extra: `{"x-api-key":"svc"}`, want: []string{"GRAFANA_EXTRA_HEADERS[x-api-key]"}},
		{name: "non-credential header", extra: `{"X-Scope-OrgID":"tenant"}`},
		{name: "invalid json is ignored", extra: `not json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearSharedCredentialEnv(t)
			t.Setenv(grafanaForwardHeadersEnvVar, "X-Forwarded-User,X-Api-Key")
			t.Setenv(grafanaExtraHeadersEnvVar, tc.extra)
			got := SharedCredentialsFromEnv(tc.identity)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, strings.Join(got, ","), "sa-secret")
		})
	}
}

func TestSharedCredentialsFromEnv_URLUserinfo(t *testing.T) {
	clearSharedCredentialEnv(t)
	t.Setenv(grafanaURLEnvVar, "https://svc:pw-secret@grafana.example.com")
	got := SharedCredentialsFromEnv(nil)
	assert.Equal(t, []string{"GRAFANA_URL userinfo"}, got)
	assert.NotContains(t, strings.Join(got, ","), "pw-secret")

	t.Setenv(grafanaURLEnvVar, "https://grafana.example.com")
	assert.Empty(t, SharedCredentialsFromEnv(nil))
	t.Setenv(grafanaURLEnvVar, "")
	assert.Empty(t, SharedCredentialsFromEnv(nil))
}

// Proves the premise of the userinfo refusal: net/http sends URL userinfo as
// Authorization: Basic when the request sets no Authorization, via the
// transport this server uses for Grafana calls.
func TestGrafanaClientSendsURLUserinfoAsBasicAuth(t *testing.T) {
	var got string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(ts.Close)
	cfg := &GrafanaConfig{URL: strings.Replace(ts.URL, "http://", "http://svc:pw@", 1)}
	var out map[string]any
	require.NoError(t, grafanaGetJSON(context.Background(), cfg, "/api/user", &out))
	assert.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("svc:pw")), got)
}

func TestUnforwardedHeaders(t *testing.T) {
	t.Setenv(grafanaForwardHeadersEnvVar, "Authorization,x-webauth-user")
	assert.Empty(t, UnforwardedHeaders([]string{"X-WEBAUTH-USER"}))
	assert.Equal(t, []string{"X-Remote-User"}, UnforwardedHeaders([]string{"X-Remote-User"}))
}

func TestRequireUserCredentials(t *testing.T) {
	cases := []struct {
		name       string
		forward    string
		identity   []string
		method     string
		header     http.Header
		basicAuth  bool
		wantStatus int
	}{
		{name: "no credential", header: http.Header{}, wantStatus: http.StatusUnauthorized},
		{name: "unlisted header", header: http.Header{"X-Other": {"alice"}}, wantStatus: http.StatusUnauthorized},
		{name: "forwarded traceparent only", forward: "traceparent,tracestate,baggage", header: http.Header{"Traceparent": {"00-abc-def-01"}, "Baggage": {"k=v"}}, wantStatus: http.StatusUnauthorized},
		{name: "forwarded non-auth header", forward: "X-Webauth-User", header: http.Header{"X-Webauth-User": {"alice"}}, wantStatus: http.StatusUnauthorized},
		{name: "bearer not forwarded", header: http.Header{"Authorization": {"Bearer jwt"}}, wantStatus: http.StatusUnauthorized},
		{name: "forwarded authorization", forward: "traceparent,Authorization", header: http.Header{"Authorization": {"Bearer jwt"}}, wantStatus: http.StatusOK},
		{name: "forwarded cookie", forward: "Cookie", header: http.Header{"Cookie": {"grafana_session=x"}}, wantStatus: http.StatusOK},
		{name: "opted-in identity header", forward: "X-Webauth-User", identity: []string{"X-WEBAUTH-USER"}, header: http.Header{"X-Webauth-User": {"alice"}}, wantStatus: http.StatusOK},
		{name: "token header", header: http.Header{grafanaServiceAccountTokenHeader: {"t"}}, wantStatus: http.StatusOK},
		{name: "deprecated api key header", header: http.Header{grafanaAPIKeyHeader: {"t"}}, wantStatus: http.StatusOK},
		{name: "basic auth", header: http.Header{}, basicAuth: true, wantStatus: http.StatusOK},
		{name: "preflight", method: http.MethodOptions, header: http.Header{}, wantStatus: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(grafanaForwardHeadersEnvVar, tc.forward)
			reached := false
			handler := RequireUserCredentials(tc.identity, slog.Default())(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))
			method := tc.method
			if method == "" {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, "/mcp", nil)
			for k, vs := range tc.header {
				req.Header.Set(k, vs[0])
			}
			if tc.basicAuth {
				req.SetBasicAuth("alice", "pw")
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.Equal(t, tc.wantStatus == http.StatusOK, reached)
			assert.Empty(t, rec.Header().Get("WWW-Authenticate"), "no Bearer challenge: it would start OAuth discovery")
		})
	}
}

func unsignedJWT(payload string) string {
	return "e30." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".c2ln"
}

func TestBearerJWTExpired(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	exp := func(offset time.Duration) string {
		return unsignedJWT(fmt.Sprintf(`{"exp":%d}`, now.Add(offset).Unix()))
	}
	cases := []struct {
		name          string
		authorization string
		want          bool
	}{
		{name: "expired", authorization: "Bearer " + exp(-time.Hour), want: true},
		{name: "expires now", authorization: "Bearer " + exp(0), want: true},
		{name: "expires in one second", authorization: "Bearer " + exp(time.Second), want: false},
		{name: "valid", authorization: "Bearer " + exp(time.Hour), want: false},
		{name: "lower-case scheme", authorization: "bearer " + exp(-time.Hour), want: true},
		{name: "exp beyond int64", authorization: "Bearer " + unsignedJWT(`{"exp":1e300}`), want: false},
		{name: "exp below int64", authorization: "Bearer " + unsignedJWT(`{"exp":-1e300}`), want: true},
		{name: "no exp", authorization: "Bearer " + unsignedJWT(`{"sub":"alice"}`), want: false},
		{name: "exp not a number", authorization: "Bearer " + unsignedJWT(`{"exp":"soon"}`), want: false},
		{name: "payload not base64url", authorization: "Bearer e30.!!!.c2ln", want: false},
		{name: "opaque token", authorization: "Bearer opaque-token", want: false},
		{name: "five-part JWE", authorization: "Bearer a.b.c.d.e", want: false},
		{name: "header of separators", authorization: "Bearer " + strings.Repeat(".", 1<<20), want: false},
		{name: "basic auth", authorization: "Basic YWxpY2U6cHc=", want: false},
		{name: "scheme only", authorization: "Bearer ", want: false},
		{name: "no header", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			assert.Equal(t, tc.want, bearerJWTExpired(req, now))
		})
	}
}

func TestRequireUserCredentialsExpiredBearer(t *testing.T) {
	expired := "Bearer " + unsignedJWT(fmt.Sprintf(`{"exp":%d}`, time.Now().Add(-time.Hour).Unix()))
	cases := []struct {
		name          string
		forward       string
		method        string
		header        http.Header
		wantStatus    int
		wantChallenge string
	}{
		{
			name:          "forwarded authorization",
			forward:       "Authorization",
			wantStatus:    http.StatusUnauthorized,
			wantChallenge: `Bearer error="invalid_token", error_description="The access token expired"`,
		},
		{name: "authorization not forwarded", forward: "Cookie", wantStatus: http.StatusUnauthorized},
		{name: "preflight", forward: "Authorization", method: http.MethodOptions, wantStatus: http.StatusOK},
		{name: "with a forwarded cookie", forward: "Authorization,Cookie", header: http.Header{"Cookie": {"grafana_session=x"}}, wantStatus: http.StatusOK},
		{name: "with a token header", forward: "Authorization", header: http.Header{grafanaServiceAccountTokenHeader: {"t"}}, wantStatus: http.StatusOK},
		{name: "with an unforwarded cookie", forward: "Authorization", header: http.Header{"Cookie": {"grafana_session=x"}}, wantStatus: http.StatusUnauthorized, wantChallenge: `Bearer error="invalid_token", error_description="The access token expired"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(grafanaForwardHeadersEnvVar, tc.forward)
			reached := false
			handler := RequireUserCredentials(nil, slog.Default())(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))
			method := tc.method
			if method == "" {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, "/mcp", nil)
			req.Header.Set("Authorization", expired)
			for k, vs := range tc.header {
				req.Header.Set(k, vs[0])
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.Equal(t, tc.wantStatus == http.StatusOK, reached)
			assert.Equal(t, tc.wantChallenge, rec.Header().Get("WWW-Authenticate"))
		})
	}
}

// fakeGrafana serves /api/user: the forwarded X-Webauth-User is the login,
// and "Bearer bad" is rejected with 401. It counts lookups per login.
type fakeGrafana struct {
	mu   sync.Mutex
	hits map[string]int
}

func (f *fakeGrafana) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/user" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Authorization") == "Bearer bad" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	login := r.Header.Get("X-Webauth-User")
	f.mu.Lock()
	f.hits[login]++
	f.mu.Unlock()
	ids := map[string]int64{"alice": 1, "bob": 2}
	_ = json.NewEncoder(w).Encode(map[string]any{"login": login, "id": ids[login], "orgId": 3})
}

func (f *fakeGrafana) hitsFor(login string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[login]
}

// logBuffer is safe to read while the call log goroutine writes to it.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type callLogHarness struct {
	grafana *fakeGrafana
	url     string
	logs    *logBuffer
	handler mcp.MethodHandler
}

func newCallLogHarness(t *testing.T, toolResult *mcp.CallToolResult) *callLogHarness {
	t.Helper()
	g := &fakeGrafana{hits: map[string]int{}}
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	clearSharedCredentialEnv(t)
	t.Setenv(grafanaURLEnvVar, ts.URL)
	t.Setenv(grafanaForwardHeadersEnvVar, "X-Webauth-User")

	cache := NewClientCache(nil)
	t.Cleanup(cache.Close)
	logs := &logBuffer{}
	tool := func(context.Context, string, mcp.Request) (mcp.Result, error) { return toolResult, nil }
	h := ToolCallLogMiddleware(slog.New(slog.NewJSONHandler(logs, nil)))(tool)
	h = GrafanaContextMiddleware(ComposedHTTPContextFunc(GrafanaConfig{}, cache))(h)
	return &callLogHarness{grafana: g, url: ts.URL, logs: logs, handler: h}
}

func (h *callLogHarness) call(t *testing.T, header http.Header, args string) {
	t.Helper()
	h.callCtx(t, context.Background(), header, args)
}

func (h *callLogHarness) callCtx(t *testing.T, ctx context.Context, header http.Header, args string) {
	t.Helper()
	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "query_prometheus", Arguments: json.RawMessage(args)},
		Extra:  &mcp.RequestExtra{Header: header},
	}
	before := strings.Count(h.logs.String(), "\n")
	_, err := h.handler(ctx, "tools/call", req)
	assert.NoError(t, err) // assert, not require: also called from goroutines
	// The line is written after the call returns, once the lookup finishes.
	assert.Eventually(t, func() bool {
		return strings.Count(h.logs.String(), "\n") > before
	}, 5*time.Second, 10*time.Millisecond)
}

func (h *callLogHarness) lines(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(h.logs.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &m))
		out = append(out, m)
	}
	return out
}

func TestToolCallLog_KeyedPerForwardedIdentity(t *testing.T) {
	h := newCallLogHarness(t, &mcp.CallToolResult{})
	for _, user := range []string{"alice", "bob", "alice"} {
		h.call(t, http.Header{"X-Webauth-User": {user}}, `{}`)
	}

	lines := h.lines(t)
	require.Len(t, lines, 3)
	for i, want := range []struct {
		user   string
		id     float64
		cached bool
	}{{"alice", 1, false}, {"bob", 2, false}, {"alice", 1, true}} {
		assert.Equal(t, want.user, lines[i]["grafana_user"])
		assert.Equal(t, want.id, lines[i]["user_id"])
		assert.Equal(t, float64(3), lines[i]["org_id"])
		assert.Equal(t, float64(http.StatusOK), lines[i]["identity_status"])
		assert.Equal(t, want.cached, lines[i]["identity_cached"])
		assert.Equal(t, "ok", lines[i]["result"])
		assert.Equal(t, "query_prometheus", lines[i]["tool"])
	}
	// Same forwarded identity reuses the cached client and its identity.
	assert.Equal(t, 1, h.grafana.hitsFor("alice"))
	assert.Equal(t, 1, h.grafana.hitsFor("bob"))
}

func TestToolCallLog_ConcurrentCallsShareOneLookup(t *testing.T) {
	h := newCallLogHarness(t, &mcp.CallToolResult{})
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.call(t, http.Header{"X-Webauth-User": {"alice"}}, `{}`)
		}()
	}
	wg.Wait()
	assert.Equal(t, 1, h.grafana.hitsFor("alice"))
}

func TestToolCallLog_UnauthorizedCallIsLogged(t *testing.T) {
	h := newCallLogHarness(t, &mcp.CallToolResult{IsError: true})
	h.call(t, http.Header{grafanaServiceAccountTokenHeader: {"bad"}}, `{}`)

	lines := h.lines(t)
	require.Len(t, lines, 1)
	assert.Equal(t, "", lines[0]["grafana_user"])
	assert.Equal(t, float64(0), lines[0]["user_id"])
	assert.Equal(t, float64(http.StatusUnauthorized), lines[0]["identity_status"])
	assert.Equal(t, false, lines[0]["identity_cached"])
	assert.Equal(t, "error", lines[0]["result"])
	assert.NotContains(t, h.logs.String(), "bad", "credential must not be logged")
}

func TestToolCallLog_SharedFreshIdentityIsNotCached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := &identityCache{}
		release := make(chan struct{})
		// Hold a fresh lookup open until the middleware has joined it.
		flight := cache.flight.DoChan("", func() (any, error) {
			<-release
			return identityResult{identity: callerIdentity{Login: "alice"}, status: http.StatusOK}, nil
		})
		ctx := WithGrafanaClient(context.Background(), &GrafanaClient{identity: cache})
		logs := &logBuffer{}
		next := func(context.Context, string, mcp.Request) (mcp.Result, error) {
			return &mcp.CallToolResult{}, nil
		}
		h := ToolCallLogMiddleware(slog.New(slog.NewJSONHandler(logs, nil)))(next)
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "query_prometheus"}}
		_, err := h(ctx, "tools/call", req)
		require.NoError(t, err)
		synctest.Wait()
		close(release)
		assert.True(t, (<-flight).Shared)
		synctest.Wait()

		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(logs.String()), &record))
		assert.Equal(t, "alice", record["grafana_user"])
		assert.Equal(t, false, record["identity_cached"])
	})
}

func TestToolCallLog_WithoutIdentityCache(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		login  string
		status int
	}{
		{"fresh", `{"login":"alice","id":1,"orgId":1}`, "alice", http.StatusOK},
		{"failed lookup", "invalid JSON", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(ts.Close)
			logs := &logBuffer{}
			next := func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return &mcp.CallToolResult{}, nil
			}
			h := &callLogHarness{logs: logs, handler: ToolCallLogMiddleware(slog.New(slog.NewJSONHandler(logs, nil)))(next)}
			ctx := WithGrafanaConfig(context.Background(), GrafanaConfig{URL: ts.URL})
			h.callCtx(t, ctx, nil, `{}`)
			lines := h.lines(t)
			require.Len(t, lines, 1)
			assert.Equal(t, tc.login, lines[0]["grafana_user"])
			assert.Equal(t, float64(tc.status), lines[0]["identity_status"])
			assert.Equal(t, false, lines[0]["identity_cached"])
		})
	}
}

func TestToolCallLog_GrafanaUID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile string
		uid     string
		login   string
		id      float64
	}{
		{
			name:    "service account",
			profile: `{"id":0,"uid":"service-account:2","login":"sa-alpha","orgId":1}`,
			uid:     "service-account:2",
			login:   "sa-alpha",
		},
		{
			name:    "human user",
			profile: `{"id":1,"uid":"user-uid","login":"alice","orgId":1}`,
			uid:     "user-uid",
			login:   "alice",
			id:      1,
		},
		{
			name:    "profile without uid",
			profile: `{"id":7,"login":"legacy","orgId":1}`,
			login:   "legacy",
			id:      7,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/user", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.profile))
			}))
			defer ts.Close()

			ctx := context.Background()
			identity, status := fetchCallerIdentity(ctx, &GrafanaConfig{URL: ts.URL})
			require.Equal(t, http.StatusOK, status)
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))
			call := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "query_prometheus"}}
			logToolCall(ctx, logger, call, &mcp.CallToolResult{}, nil, 0, identityResult{identity: identity, status: status})

			var record map[string]any
			require.NoError(t, json.Unmarshal(buf.Bytes(), &record))
			assert.Equal(t, tc.login, record["grafana_user"])
			assert.Equal(t, tc.id, record["user_id"])
			assert.Equal(t, float64(1), record["org_id"])
			if tc.uid == "" {
				assert.NotContains(t, record, "grafana_uid")
			} else {
				assert.Equal(t, tc.uid, record["grafana_uid"])
			}
		})
	}
}

func TestToolCallLog_DatasourceUIDWithoutArguments(t *testing.T) {
	h := newCallLogHarness(t, &mcp.CallToolResult{})
	h.call(t, http.Header{"X-Webauth-User": {"alice"}},
		`{"datasourceUid":"prom-1","expr":"up{customer=\"acme-secret\"}"}`)
	h.call(t, http.Header{"X-Webauth-User": {"alice"}}, `{"query":"no uid here"}`)

	lines := h.lines(t)
	require.Len(t, lines, 2)
	assert.Equal(t, "prom-1", lines[0]["datasource_uid"])
	assert.NotContains(t, lines[1], "datasource_uid")
	out := h.logs.String()
	for _, leaked := range []string{"acme-secret", "expr", "no uid here"} {
		assert.NotContains(t, out, leaked)
	}
}

func TestToolCallLog_SkipsOtherMethods(t *testing.T) {
	h := newCallLogHarness(t, &mcp.CallToolResult{})
	_, err := h.handler(context.Background(), "tools/list", &mcp.ListToolsRequest{})
	require.NoError(t, err)
	assert.Empty(t, h.logs.String())
}

func TestToolCallLog_OverrideIsMarked(t *testing.T) {
	h := newCallLogHarness(t, &mcp.CallToolResult{})
	h.call(t, http.Header{"X-Webauth-User": {"alice"}}, `{}`)
	h.callCtx(t, context.WithValue(context.Background(), grafanaOverrideKey{}, h.url),
		http.Header{"X-Webauth-User": {"alice"}}, `{}`)

	lines := h.lines(t)
	require.Len(t, lines, 2)
	assert.NotContains(t, lines[0], "override")
	assert.Equal(t, true, lines[1]["override"])
}

func TestToolCallLog_LookupStartsBeforeTool(t *testing.T) {
	lookedUp := make(chan struct{}, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lookedUp <- struct{}{}
		_, _ = w.Write([]byte(`{"login":"alice","id":1,"orgId":1}`))
	}))
	t.Cleanup(ts.Close)
	clearSharedCredentialEnv(t)
	t.Setenv(grafanaURLEnvVar, ts.URL)
	cache := NewClientCache(nil)
	t.Cleanup(cache.Close)

	var toolSawLookup bool
	tool := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		select {
		case <-lookedUp: // only reachable if the lookup began before the tool ran
			toolSawLookup = true
		case <-time.After(5 * time.Second):
		}
		return &mcp.CallToolResult{}, nil
	}
	logs := &logBuffer{}
	h := ToolCallLogMiddleware(slog.New(slog.NewJSONHandler(logs, nil)))(tool)
	h = GrafanaContextMiddleware(ComposedHTTPContextFunc(GrafanaConfig{}, cache))(h)
	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "t", Arguments: json.RawMessage(`{}`)},
		Extra:  &mcp.RequestExtra{Header: http.Header{}},
	}
	_, err := h(context.Background(), "tools/call", req)
	require.NoError(t, err)
	assert.True(t, toolSawLookup)
	assert.Eventually(t, func() bool {
		return strings.Contains(logs.String(), `"grafana_user":"alice"`)
	}, 5*time.Second, 10*time.Millisecond)
}

func TestToolCallLog_SlowLookupDoesNotDelayResult(t *testing.T) {
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write([]byte(`{"login":"alice","id":1,"orgId":1}`))
	}))
	t.Cleanup(ts.Close)
	clearSharedCredentialEnv(t)
	t.Setenv(grafanaURLEnvVar, ts.URL)
	cache := NewClientCache(nil)
	t.Cleanup(cache.Close)

	tool := func(context.Context, string, mcp.Request) (mcp.Result, error) { return &mcp.CallToolResult{}, nil }
	logs := &logBuffer{}
	h := ToolCallLogMiddleware(slog.New(slog.NewJSONHandler(logs, nil)))(tool)
	h = GrafanaContextMiddleware(ComposedHTTPContextFunc(GrafanaConfig{}, cache))(h)
	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "t", Arguments: json.RawMessage(`{}`)},
		Extra:  &mcp.RequestExtra{Header: http.Header{}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, err := h(ctx, "tools/call", req)
	require.NoError(t, err)
	cancel() // the SDK cancels the request context once the result is sent
	assert.Empty(t, logs.String(), "the call is logged once the lookup finishes")

	close(release)
	assert.Eventually(t, func() bool {
		return strings.Contains(logs.String(), `"grafana_user":"alice"`)
	}, 5*time.Second, 10*time.Millisecond)
}

func TestIdentityLookupWaitRespectsCancellation(t *testing.T) {
	l := identityLookup{done: make(chan identityResult, 1)} // never completes
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.Equal(t, identityResult{}, l.wait(ctx))

	l.done <- identityResult{identity: callerIdentity{Login: "alice"}, status: 200}
	assert.Equal(t, "alice", l.wait(context.Background()).identity.Login)
}
