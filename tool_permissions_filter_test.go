package mcpgrafana

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func toolWith(name string, opts ...ToolOption) *mcp.Tool {
	t := &mcp.Tool{Name: name}
	for _, opt := range opts {
		opt(t)
	}
	return t
}

func toolNames(tools []*mcp.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return names
}

func TestFilterToolsByPermissions(t *testing.T) {
	tools := []*mcp.Tool{
		toolWith("declares_none", RequiresPermissions()),
		toolWith("undeclared"),
		toolWith("read", RequiresPermissions("dashboards:read")),
		// A route that accepts either action: holding one is enough.
		toolWith("either", RequiresPermissions("dashboards:write", "dashboards:read")),
		toolWith("write", RequiresPermissions("dashboards:write", "dashboards:create")),
	}
	viewer := func(action string) bool { return action == "dashboards:read" }

	kept := FilterToolsByPermissions(tools, viewer)

	assert.Equal(t, []string{"declares_none", "undeclared", "read", "either"}, toolNames(kept))
	assert.Len(t, tools, 5, "the input is not modified")
}

// permissionsGrafana serves /api/access-control/user/permissions for the
// forwarded X-Webauth-User and counts lookups per login. With status set, it
// answers that status instead, as a Grafana without the endpoint would; with
// body set, it answers that body; with stall set, it waits until stall closes.
type permissionsGrafana struct {
	mu     sync.Mutex
	hits   map[string]int
	status int
	body   string
	stall  chan struct{}
}

func (f *permissionsGrafana) set(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.body = status, body
}

func (f *permissionsGrafana) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != callerPermissionsPath {
		http.NotFound(w, r)
		return
	}
	login := r.Header.Get("X-Webauth-User")
	f.mu.Lock()
	f.hits[login]++
	status, body, stall := f.status, f.body, f.stall
	f.mu.Unlock()
	if stall != nil {
		<-stall
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if body != "" {
		_, _ = w.Write([]byte(body))
		return
	}
	held := map[string]map[string][]string{
		"viewer": {"dashboards:read": {"dashboards:*"}},
		"editor": {"dashboards:read": {"dashboards:*"}, "dashboards:write": {"dashboards:*"}},
	}
	_ = json.NewEncoder(w).Encode(held[login])
}

func (f *permissionsGrafana) hitsFor(login string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[login]
}

type filterHarness struct {
	grafana *permissionsGrafana
	handler mcp.MethodHandler
}

func demoTools() []*mcp.Tool {
	return []*mcp.Tool{
		toolWith("search", RequiresPermissions()),
		toolWith("get_dashboard", RequiresPermissions("dashboards:read")),
		toolWith("update_dashboard", RequiresPermissions("dashboards:write")),
	}
}

func newFilterHarness(t *testing.T) *filterHarness {
	t.Helper()
	list := func(_ context.Context, method string, _ mcp.Request) (mcp.Result, error) {
		if method != "tools/list" {
			return &mcp.CallToolResult{}, nil
		}
		return &mcp.ListToolsResult{Tools: demoTools()}, nil
	}
	return newFilterHarnessWith(t, list, nil)
}

// newFilterHarnessWith builds the filter over list, with wrap, when set,
// between the filter and GrafanaContextMiddleware.
func newFilterHarnessWith(t *testing.T, list mcp.MethodHandler, wrap mcp.Middleware) *filterHarness {
	t.Helper()
	g := &permissionsGrafana{hits: map[string]int{}}
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	clearSharedCredentialEnv(t)
	t.Setenv(grafanaURLEnvVar, ts.URL)
	t.Setenv(grafanaForwardHeadersEnvVar, "X-Webauth-User")

	cache := NewClientCache(nil)
	t.Cleanup(cache.Close)
	h := ToolPermissionFilterMiddleware(nil)(list)
	if wrap != nil {
		h = wrap(h)
	}
	h = GrafanaContextMiddleware(ComposedHTTPContextFunc(GrafanaConfig{}, cache))(h)
	return &filterHarness{grafana: g, handler: h}
}

func (h *filterHarness) listAs(t *testing.T, login string) []string {
	t.Helper()
	return h.listAsCtx(t, context.Background(), login)
}

func (h *filterHarness) listAsCtx(t *testing.T, ctx context.Context, login string) []string {
	t.Helper()
	result, err := h.list(ctx, http.Header{"X-Webauth-User": {login}})
	require.NoError(t, err)
	return toolNames(result.Tools)
}

// list is safe to call from goroutines: it asserts nothing.
func (h *filterHarness) list(ctx context.Context, header http.Header) (*mcp.ListToolsResult, error) {
	req := &mcp.ListToolsRequest{Params: &mcp.ListToolsParams{}, Extra: &mcp.RequestExtra{Header: header}}
	result, err := h.handler(ctx, "tools/list", req)
	if err != nil {
		return nil, err
	}
	return result.(*mcp.ListToolsResult), nil
}

var everyTool = []string{"search", "get_dashboard", "update_dashboard"}

func TestToolPermissionFilter_ListsOnlyWhatTheCallerCanUse(t *testing.T) {
	h := newFilterHarness(t)

	assert.Equal(t, []string{"search", "get_dashboard"}, h.listAs(t, "viewer"))
	assert.Equal(t, []string{"search", "get_dashboard", "update_dashboard"}, h.listAs(t, "editor"))
}

func TestToolPermissionFilter_CachesPerCaller(t *testing.T) {
	h := newFilterHarness(t)

	h.listAs(t, "viewer")
	h.listAs(t, "viewer")
	h.listAs(t, "editor")

	assert.Equal(t, 1, h.grafana.hitsFor("viewer"))
	assert.Equal(t, 1, h.grafana.hitsFor("editor"))
}

func TestToolPermissionFilter_FullListWhenTheLookupFails(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			h := newFilterHarness(t)
			h.grafana.set(status, "")
			assert.Equal(t, everyTool, h.listAs(t, "viewer"))

			// A failure isn't cached: the next list asks again and filters.
			h.grafana.set(0, "")
			assert.Equal(t, []string{"search", "get_dashboard"}, h.listAs(t, "viewer"))
			assert.Equal(t, 2, h.grafana.hitsFor("viewer"))
		})
	}
}

func TestToolPermissionFilter_ConcurrentListsShareOneLookup(t *testing.T) {
	h := newFilterHarness(t)
	stall := make(chan struct{})
	h.grafana.mu.Lock()
	h.grafana.stall = stall
	h.grafana.mu.Unlock()

	const callers = 8
	results := make(chan []string, callers)
	for range callers {
		go func() {
			r, err := h.list(context.Background(), http.Header{"X-Webauth-User": {"viewer"}})
			if err != nil {
				results <- nil
				return
			}
			results <- toolNames(r.Tools)
		}()
	}
	require.Eventually(t, func() bool { return h.grafana.hitsFor("viewer") == 1 }, 5*time.Second, 10*time.Millisecond)
	close(stall)

	for range callers {
		assert.Equal(t, []string{"search", "get_dashboard"}, <-results)
	}
	assert.Equal(t, 1, h.grafana.hitsFor("viewer"))
}

func TestPermissionsCache_AsksAgainOnceExpired(t *testing.T) {
	g := &permissionsGrafana{hits: map[string]int{}}
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	cfg := &GrafanaConfig{URL: ts.URL, ExtraHeaders: map[string]string{"X-Webauth-User": "viewer"}}
	c := &permissionsCache{}

	_, status := c.lookup(context.Background(), cfg)
	require.Equal(t, http.StatusOK, status)
	_, _ = c.lookup(context.Background(), cfg)
	require.Equal(t, 1, g.hitsFor("viewer"))

	c.mu.Lock()
	c.expires = time.Now().Add(-time.Second)
	c.mu.Unlock()
	held, status := c.lookup(context.Background(), cfg)

	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, held, "dashboards:read")
	assert.Equal(t, 2, g.hitsFor("viewer"))
}

func TestToolPermissionFilter_NeverCachesOnBehalfOfCallers(t *testing.T) {
	// On-behalf-of tokens aren't in the client cache key, so two such callers
	// can share a client: each list must ask Grafana for its own caller.
	onBehalfOf := func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			ctx = MustWithOnBehalfOfAuth(ctx, "access-token", "id-token")
			return next(ctx, method, req)
		}
	}
	list := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return &mcp.ListToolsResult{Tools: demoTools()}, nil
	}
	h := newFilterHarnessWith(t, list, onBehalfOf)

	h.listAs(t, "viewer")
	h.listAs(t, "viewer")

	assert.Equal(t, 2, h.grafana.hitsFor("viewer"))
}

func TestToolPermissionFilter_EachOrgHasItsOwnPermissions(t *testing.T) {
	h := newFilterHarness(t)
	inOrg := func(org string) http.Header {
		return http.Header{"X-Webauth-User": {"viewer"}, "X-Grafana-Org-Id": {org}}
	}

	for _, org := range []string{"1", "2", "1"} {
		_, err := h.list(context.Background(), inOrg(org))
		require.NoError(t, err)
	}

	assert.Equal(t, 2, h.grafana.hitsFor("viewer"), "one lookup per org, the second org 1 list is cached")
}

func TestToolPermissionFilter_LeavesASharedResultAlone(t *testing.T) {
	shared := &mcp.ListToolsResult{Tools: demoTools()}
	list := func(context.Context, string, mcp.Request) (mcp.Result, error) { return shared, nil }
	h := newFilterHarnessWith(t, list, nil)

	result, err := h.list(context.Background(), http.Header{"X-Webauth-User": {"viewer"}})
	require.NoError(t, err)

	assert.Equal(t, []string{"search", "get_dashboard"}, toolNames(result.Tools))
	assert.Equal(t, "private", result.CacheScope, "the list depends on the caller")
	assert.Equal(t, everyTool, toolNames(shared.Tools), "the handler's result is not modified")
	assert.Empty(t, shared.CacheScope)
}

func TestToolPermissionFilter_NullIsNotAnEmptyPermissionSet(t *testing.T) {
	h := newFilterHarness(t)
	h.grafana.set(0, "null")
	assert.Equal(t, everyTool, h.listAs(t, "viewer"))

	h.grafana.set(0, "{}")
	assert.Equal(t, []string{"search"}, h.listAs(t, "viewer"), "an empty object is a caller holding nothing")
	assert.Equal(t, 2, h.grafana.hitsFor("viewer"), "the null answer wasn't cached")
}

func TestToolPermissionFilter_NothingWithDynamicMultiOrg(t *testing.T) {
	DynamicMultiOrgEnabled = true
	t.Cleanup(func() { DynamicMultiOrgEnabled = false })
	h := newFilterHarness(t)

	assert.Equal(t, everyTool, h.listAs(t, "viewer"))
	assert.Zero(t, h.grafana.hitsFor("viewer"))
}

func TestToolPermissionFilter_CanceledListDoesNotWaitForAStalledGrafana(t *testing.T) {
	h := newFilterHarness(t)
	stall := make(chan struct{})
	h.grafana.mu.Lock()
	h.grafana.stall = stall
	h.grafana.mu.Unlock()
	t.Cleanup(func() { close(stall) })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	names := h.listAsCtx(t, ctx, "viewer")

	assert.Less(t, time.Since(start), time.Second)
	assert.Equal(t, everyTool, names)
}

// The SDK paginates tools/list before the middleware sees it, so a page can
// lose every tool. Its next cursor must survive, so a client following the
// cursors still finds the tools on later pages.
func TestToolPermissionFilter_ClientFollowsCursorsPastAnEmptiedPage(t *testing.T) {
	g := &permissionsGrafana{hits: map[string]int{}}
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	clearSharedCredentialEnv(t)
	t.Setenv(grafanaURLEnvVar, ts.URL)
	t.Setenv(grafanaForwardHeadersEnvVar, "X-Webauth-User")

	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ServerOptions{PageSize: 1})
	noop := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	}
	schema := map[string]any{"type": "object"}
	// Tools list in name order, so the first page holds only a write tool.
	for _, tool := range []*mcp.Tool{
		toolWith("a_update_dashboard", RequiresPermissions("dashboards:write")),
		toolWith("b_get_dashboard", RequiresPermissions("dashboards:read")),
		toolWith("c_search", RequiresPermissions()),
	} {
		tool.InputSchema = schema
		s.AddTool(tool, noop)
	}
	s.AddReceivingMiddleware(ToolPermissionFilterMiddleware(nil))
	// Every call runs as the viewer, as a forwarded header would make it.
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			cfg := GrafanaConfig{URL: ts.URL, ExtraHeaders: map[string]string{"X-Webauth-User": "viewer"}}
			return next(WithGrafanaConfig(ctx, cfg), method, req)
		}
	})

	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := s.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil).Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })

	var names []string
	for tool, err := range cs.Tools(ctx, nil) {
		require.NoError(t, err)
		names = append(names, tool.Name)
	}

	assert.Equal(t, []string{"b_get_dashboard", "c_search"}, names)
}

func TestToolPermissionFilter_LeavesOtherMethodsAlone(t *testing.T) {
	h := newFilterHarness(t)
	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "update_dashboard"},
		Extra:  &mcp.RequestExtra{Header: http.Header{"X-Webauth-User": {"viewer"}}},
	}

	_, err := h.handler(context.Background(), "tools/call", req)

	require.NoError(t, err)
	assert.Zero(t, h.grafana.hitsFor("viewer"), "a tool call looks nothing up")
}
