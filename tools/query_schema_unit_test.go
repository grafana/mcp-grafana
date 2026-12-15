package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-openapi-client-go/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// fakeSchemaGrafana serves what get_query_schema reads from Grafana.
type fakeSchemaGrafana struct {
	t *testing.T
	// datasources maps a UID to its type.
	datasources map[string]string
	// modules maps a plugin type to its module path, relative or absolute.
	modules map[string]string
	// maps maps a path on this server to a source map.
	maps map[string]string
	// spec is the declarative query spec, and specQueries its query definitions.
	spec        string
	specQueries map[string]string
	// dashboards maps a dashboard UID to its panels; searchServed turns on search.
	dashboards   map[string][]any
	searchServed bool

	mapHits    atomic.Int32
	sawNoCreds atomic.Bool
}

func (f *fakeSchemaGrafana) serve() *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			f.sawNoCreds.Store(true)
		}
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/api/datasources/uid/") && strings.Contains(p, "/resources/spec/query"):
			rest := strings.TrimPrefix(p[strings.Index(p, "/resources/spec/query"):], "/resources/spec/query")
			if rest == "" {
				_, _ = w.Write([]byte(f.spec))
				return
			}
			q, ok := f.specQueries[strings.TrimPrefix(rest, "/")]
			if !ok {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"definition not found"}`))
				return
			}
			_, _ = w.Write([]byte(q))
		case strings.HasPrefix(p, "/api/datasources/uid/"):
			uid := strings.TrimPrefix(p, "/api/datasources/uid/")
			typ, ok := f.datasources[uid]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"uid": uid, "name": "DS " + uid, "type": typ})
		case strings.HasPrefix(p, "/api/plugins/") && strings.HasSuffix(p, "/settings"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, "/api/plugins/"), "/settings")
			mod, ok := f.modules[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"module": mod, "info": map[string]any{"version": "1.2.3"}})
		case f.maps[p] != "":
			f.mapHits.Add(1)
			_, _ = w.Write([]byte(f.maps[p]))
		case p == "/api/frontend/settings":
			_, _ = w.Write([]byte(`{"namespace":"default"}`))
		case p == "/apis/dashboard.grafana.app/v0alpha1/namespaces/default/search":
			if !f.searchServed {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var hits []map[string]any
			for uid := range f.dashboards {
				hits = append(hits, map[string]any{"name": uid})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"hits": hits})
		case strings.HasPrefix(p, "/api/dashboards/uid/"):
			uid := strings.TrimPrefix(p, "/api/dashboards/uid/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"dashboard": map[string]any{"uid": uid, "panels": f.dashboards[uid]},
				"meta":      map[string]any{},
			})
		default:
			f.t.Logf("unexpected request %s", p)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	f.t.Cleanup(srv.Close)
	return srv
}

func (f *fakeSchemaGrafana) call(srv *httptest.Server, args GetQuerySchemaParams) (string, error) {
	u, _ := url.Parse(srv.URL)
	cfg := client.DefaultTransportConfig()
	cfg.Host = u.Host
	cfg.Schemes = []string{"http"}
	cfg.APIKey = "test"
	ctx := mcpgrafana.WithGrafanaClient(f.t.Context(), &mcpgrafana.GrafanaClient{GrafanaHTTPAPI: client.NewHTTPClientWithConfig(nil, cfg)})
	ctx = mcpgrafana.WithGrafanaConfig(ctx, mcpgrafana.GrafanaConfig{URL: srv.URL, APIKey: "test"})
	return getQuerySchema(ctx, args)
}

func testSourceMap(t *testing.T, sources map[string]string) string {
	t.Helper()
	var paths []string
	var contents []string
	for p, c := range sources {
		paths = append(paths, p)
		contents = append(contents, c)
	}
	b, err := json.Marshal(map[string]any{"version": 3, "mappings": "AAAA", "sources": paths, "sourcesContent": contents})
	require.NoError(t, err)
	return string(b)
}

const schemaTestTypes = `export interface AcmeQuery extends DataQuery {
  rawSQL: string;
  format: AcmeFormat;
}

export enum AcmeFormat {
  TimeSeries,
  Table,
}

export interface AcmeOptions {
  region: string;
}
`

const schemaTestDatasource = `export class DataSource extends DataSourceWithBackend<AcmeQuery, AcmeOptions> {}`

func panelWith(uid, typ string, targets ...map[string]any) map[string]any {
	return map[string]any{"type": "table", "title": "p", "datasource": map[string]any{"uid": uid, "type": typ}, "targets": targets}
}

func TestGetQuerySchemaFromSourceMap(t *testing.T) {
	f := &fakeSchemaGrafana{t: t,
		datasources: map[string]string{"acme1": "acme-datasource"},
		modules:     map[string]string{"acme-datasource": "public/plugins/acme-datasource/module.js"},
		maps: map[string]string{"/public/plugins/acme-datasource/module.js.map": testSourceMap(t, map[string]string{
			"webpack://acme/./types.ts":      schemaTestTypes,
			"webpack://acme/./datasource.ts": schemaTestDatasource,
		})},
		searchServed: true,
		dashboards: map[string][]any{
			"d1": {
				// Another data source of the type, then this one: its own come first.
				panelWith("acme2", "acme-datasource", map[string]any{"refId": "A", "rawSQL": "SELECT 2", "format": 1, "table": "t", "hide": false, "datasource": map[string]any{"uid": "acme2", "type": "acme-datasource"}}),
				panelWith("acme1", "acme-datasource",
					map[string]any{"refId": "A", "rawSQL": "SELECT a FROM t WHERE x < 1", "format": 1},
					// The same shape as the one before: left out.
					map[string]any{"refId": "B", "rawSQL": "SELECT b FROM t", "format": 0},
					map[string]any{"refId": "C", "rawSQL": strings.Repeat("x", maxExampleBytes)},
					map[string]any{"refId": "D", "queryType": "upload", "rawSQL": "a"},
				),
				panelWith("prom", "prometheus", map[string]any{"refId": "A", "expr": "up"}),
			},
		},
	}
	srv := f.serve()

	out, err := f.call(srv, GetQuerySchemaParams{DatasourceUID: "acme1"})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "DS acme1 (acme-datasource 1.2.3): TypeScript of the query"), out)
	assert.Contains(t, out, "export interface AcmeQuery extends DataQuery")
	assert.Contains(t, out, "export enum AcmeFormat")
	assert.NotContains(t, out, "AcmeOptions", "settings are not part of the query")

	_, examples, ok := strings.Cut(out, "Queries from dashboards on this Grafana:\n")
	require.True(t, ok, out)
	lines := strings.Split(strings.TrimSpace(examples), "\n")
	require.Equal(t, []string{
		`{"format":1,"rawSQL":"SELECT a FROM t WHERE x < 1","refId":"A"}`,
		`{"format":1,"rawSQL":"SELECT 2","refId":"B","table":"t"}`,
	}, lines, "own data source first, one per shape, HTML not escaped, too long and upload queries left out")

	// The examples can be sent together as they are, to this data source.
	var shown []map[string]any
	for _, line := range lines {
		var q map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &q))
		shown = append(shown, q)
	}
	now := time.Now()
	prepared, err := prepareDSQueries("acme1", shown, now.Add(-time.Hour), now)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"uid": "acme1"}, prepared[1]["datasource"])

	// The source map is read once per plugin version.
	_, err = f.call(srv, GetQuerySchemaParams{DatasourceUID: "acme1"})
	require.NoError(t, err)
	assert.Equal(t, int32(1), f.mapHits.Load())

	// A named type is shown on its own, without examples.
	out, err = f.call(srv, GetQuerySchemaParams{DatasourceUID: "acme1", Type: "AcmeFormat"})
	require.NoError(t, err)
	assert.Contains(t, out, "export enum AcmeFormat")
	assert.NotContains(t, out, "interface AcmeQuery")
	assert.NotContains(t, out, "Queries from dashboards")

	_, err = f.call(srv, GetQuerySchemaParams{DatasourceUID: "acme1", Type: "Nope"})
	assert.ErrorContains(t, err, `no type named "Nope"`)
}

func TestGetQuerySchemaCDNWithoutCredentials(t *testing.T) {
	var cdnAuth atomic.Value
	cdn := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnAuth.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(testSourceMap(t, map[string]string{
			"webpack://acme/./types.ts":      schemaTestTypes,
			"webpack://acme/./datasource.ts": schemaTestDatasource,
		})))
	}))
	t.Cleanup(cdn.Close)
	cdnTransport = cdn.Client().Transport
	t.Cleanup(func() { cdnTransport = nil })

	f := &fakeSchemaGrafana{t: t,
		datasources: map[string]string{"acme1": "acme-cdn-datasource"},
		modules:     map[string]string{"acme-cdn-datasource": cdn.URL + "/acme/1.2.3/public/plugins/acme/module.js"},
	}
	out, err := f.call(f.serve(), GetQuerySchemaParams{DatasourceUID: "acme1"})
	require.NoError(t, err)
	assert.Contains(t, out, "interface AcmeQuery")
	assert.Equal(t, "", cdnAuth.Load(), "the CDN gets no credentials")
	assert.False(t, f.sawNoCreds.Load(), "Grafana does")
	assert.Contains(t, out, "No dashboard queries for this data source type were found", "search that is not served gives no examples")

	// A CDN redirect is not followed, so the request cannot be sent elsewhere.
	var elsewhere atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Store(true) }))
	t.Cleanup(other.Close)
	redirecting := httptest.NewUnstartedServer(http.RedirectHandler(other.URL+"/module.js.map", http.StatusFound))
	redirecting.TLS = cdn.TLS // the same certificate, which the transport trusts
	redirecting.StartTLS()
	t.Cleanup(redirecting.Close)
	f.modules["acme-cdn-datasource"] = redirecting.URL + "/acme/1.2.4/public/plugins/acme/module.js"
	out, err = f.call(f.serve(), GetQuerySchemaParams{DatasourceUID: "acme1"})
	require.NoError(t, err)
	assert.Contains(t, out, "The plugin's source map could not be read: status 302")
	assert.False(t, elsewhere.Load())

	// A module that is not served over https is not fetched.
	f.modules["acme-cdn-datasource"] = other.URL + "/acme/1.2.5/public/plugins/acme/module.js"
	out, err = f.call(f.serve(), GetQuerySchemaParams{DatasourceUID: "acme1"})
	require.NoError(t, err)
	assert.Contains(t, out, "The plugin's source map could not be read: the plugin's module is not served over https")
	assert.False(t, elsewhere.Load())
}

func TestGetQuerySchemaDeclarative(t *testing.T) {
	f := &fakeSchemaGrafana{t: t,
		datasources: map[string]string{"zd": "acme-decl-datasource"},
		modules:     map[string]string{"acme-decl-datasource": "public/plugins/acme-decl-datasource/module.js"},
		maps: map[string]string{"/public/plugins/acme-decl-datasource/module.js.map": testSourceMap(t, map[string]string{
			"webpack://zd/../../../packages/declarative-plugin/src/datasource.ts": "export class DataSource<TQuery extends Query = Query> extends DataSourceWithBackend<TQuery> {}",
		})},
		spec: `{"services":["tickets"],"$defs":{
			"services":{"tickets":{"type":"rest","name":"Tickets","queries":["search","count"]}},
			"queries":{"search":{"name":"Search","description":"Search   tickets,\nusers and organizations"},"count":{"name":"Count"}}}}`,
		specQueries: map[string]string{
			"search": `{"name":"Search","description":"Search tickets","params":[
				{"key":"query","name":"Search query","type":"string","required":true,"default":"type:ticket","placeholder":"status:open"},
				{"key":"sort","name":"Sort","options":[{"label":"Newest","value":"desc"},{"label":"Oldest","value":"asc"}]}]}`,
		},
		searchServed: true,
		dashboards: map[string][]any{"d1": {panelWith("zd", "acme-decl-datasource",
			map[string]any{"refId": "A", "serviceId": "tickets", "queryType": "search", "params": map[string]any{"query": "type:user"}},
			map[string]any{"refId": "B", "serviceId": "tickets", "queryType": "count"},
		)}},
	}
	srv := f.serve()

	out, err := f.call(srv, GetQuerySchemaParams{DatasourceUID: "zd"})
	require.NoError(t, err)
	assert.Contains(t, out, "query definitions from the plugin's backend")
	assert.Contains(t, out, `Query object: {"serviceId":"<service>","queryType":"<query>","params":{"<key>":<value>}}`)
	assert.Contains(t, out, "tickets (Tickets):\n  search: Search tickets, users and organizations\n  count\n")
	assert.Contains(t, out, `"queryType":"count"`)

	out, err = f.call(srv, GetQuerySchemaParams{DatasourceUID: "zd", Type: "search"})
	require.NoError(t, err)
	assert.Contains(t, out, `Query object: {"serviceId":"tickets","queryType":"search","params":{...}}`)
	assert.Contains(t, out, `  query (string, required, default "type:ticket"): Search query e.g. status:open`)
	assert.Contains(t, out, `  sort (one of "desc", "asc"): Sort`)
	assert.Contains(t, out, `"queryType":"search"`)
	assert.NotContains(t, out, `"queryType":"count"`, "examples of other queries are left out")

	_, err = f.call(srv, GetQuerySchemaParams{DatasourceUID: "zd", Type: "nope"})
	assert.ErrorContains(t, err, `query "nope"`)
}

func TestGetQuerySchemaNotesAndFallbacks(t *testing.T) {
	declarationOnly := func(root string, extra map[string]string) string {
		src := map[string]string{"webpack://p/./datasource.ts": fmt.Sprintf("export class DS extends DataSourceWithBackend<%s, Opts> {}", root)}
		for k, v := range extra {
			src[k] = v
		}
		return testSourceMap(t, src)
	}
	f := &fakeSchemaGrafana{t: t,
		datasources: map[string]string{
			"prom": "prometheus", "amp": "acme-prom-datasource", "dbx": "acme-sql-datasource",
			"gh": "acme-gh-datasource", "nomod": "acme-app",
		},
		modules: map[string]string{
			"acme-prom-datasource": "public/plugins/amp/module.js",
			"acme-sql-datasource":  "public/plugins/dbx/module.js",
			"acme-gh-datasource":   "public/plugins/gh/module.js",
			"acme-app":             "",
		},
		maps: map[string]string{
			"/public/plugins/amp/module.js.map": declarationOnly("PromQuery", map[string]string{"webpack://p/../node_modules/@grafana/prometheus/dist/esm/index.js": ""}),
			// The editor's own query type would be a guess: the SQL notes beat it.
			"/public/plugins/dbx/module.js.map": declarationOnly("SQLQuery", map[string]string{
				"webpack://p/./types.ts": "export interface EditorQuery extends DataQuery {\n  text: string;\n}\n",
			}),
			"/public/plugins/gh/module.js.map": declarationOnly("GitHubQuery", nil),
		},
	}
	srv := f.serve()

	cases := []struct{ uid, want string }{
		{"prom", "(prometheus): query object fields\n"},
		{"amp", "Prometheus-compatible: query object fields"},
		{"dbx", "shared SQL query: query object fields"},
		{"gh", "no query model found\nThe plugin's bundle does not carry its query type, GitHubQuery."},
		{"nomod", "The plugin's settings could not be read: the plugin has no frontend module"},
	}
	for _, c := range cases {
		t.Run(c.uid, func(t *testing.T) {
			out, err := f.call(srv, GetQuerySchemaParams{DatasourceUID: c.uid})
			require.NoError(t, err)
			assert.Contains(t, out, c.want)
		})
	}
	assert.Equal(t, int32(3), f.mapHits.Load(), "a type with notes needs no source map")

	_, err := f.call(srv, GetQuerySchemaParams{DatasourceUID: "prom", Type: "PromQuery"})
	assert.Error(t, err)
}

func TestGetQuerySchemaSourceMapTooLarge(t *testing.T) {
	big := `{"sources":["a.ts"],"sourcesContent":["` + strings.Repeat("x", sourceMapMaxBytes) + `"]}`
	f := &fakeSchemaGrafana{t: t,
		datasources: map[string]string{"big": "acme-big-datasource"},
		modules:     map[string]string{"acme-big-datasource": "public/plugins/big/module.js"},
		maps:        map[string]string{"/public/plugins/big/module.js.map": big},
	}
	out, err := f.call(f.serve(), GetQuerySchemaParams{DatasourceUID: "big"})
	require.NoError(t, err)
	assert.Contains(t, out, "no query model found")
	assert.Contains(t, out, "larger than")
}

// A query with no rows gets a note naming get_query_schema, but only from a
// server that lists that tool.
func TestQueryDatasourceEmptyQueryNote(t *testing.T) {
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/ds/query" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		frame := func(values string) string {
			return `{"schema":{"fields":[{"name":"time","type":"time"},{"name":"v","type":"number"}]},"data":{"values":` + values + `}}`
		}
		_, _ = w.Write([]byte(`{"results":{"A":{"frames":[` + frame(`[[],[]]`) + `]},"B":{"frames":[` + frame(`[[1700000000000],[2]]`) + `]}}}`))
	}))
	t.Cleanup(grafana.Close)
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
	args := map[string]any{"toolName": "query_datasource", "arguments": map[string]any{
		"datasourceUid": "ds",
		"queries":       []any{map[string]any{"refId": "A", "expr": "x"}, map[string]any{"refId": "B", "expr": "y"}},
	}}
	body, err := json.Marshal(args)
	require.NoError(t, err)

	text := func(categories ...string) string {
		sel := Resolve(Policy{Categories: categories})
		for _, tool := range sel.Tools {
			if tool.Tool.Name == "render_grafana_app" {
				got, err := tool.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "render_grafana_app", Arguments: body}})
				require.NoError(t, err)
				return got.Content[0].(*mcp.TextContent).Text
			}
		}
		t.Fatal("render_grafana_app is not listed")
		return ""
	}
	const note = "Query A returned no rows. If data was expected, get_query_schema describes the query object of the data source."
	with := text("rendering", "dsquery", "examples")
	assert.Contains(t, with, note)
	assert.NotContains(t, with, "Query B returned no rows")
	assert.NotContains(t, text("rendering", "dsquery"), "get_query_schema")
}

func TestQueryNotesExamplesRun(t *testing.T) {
	for dsType, notes := range queryNotes {
		var queries []map[string]any
		for _, line := range strings.Split(notes, "\n") {
			if example, ok := strings.CutPrefix(line, "Example: "); ok {
				var query map[string]any
				require.NoError(t, json.Unmarshal([]byte(example), &query), dsType)
				queries = append(queries, query)
			}
		}
		require.NotEmpty(t, queries, dsType)
		now := time.Now()
		_, err := prepareDSQueries("uid", queries, now.Add(-time.Hour), now)
		require.NoError(t, err, "%s: the examples can be sent as they are", dsType)
	}
}
