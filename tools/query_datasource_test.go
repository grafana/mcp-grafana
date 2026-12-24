//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dsQueryResponse = `{"results":{
	"A":{"status":200,"frames":[{"schema":{"refId":"A","fields":[{"name":"time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"value","type":"number","typeInfo":{"frame":"float64"}}]},"data":{"values":[[1700000000000],[1.5]]}}]},
	"B":{"status":400,"error":"bad_data: parse error"}}}`

// runQueryDatasource calls the source as render_grafana_app does, against a fake /api/ds/query.
func runQueryDatasource(t *testing.T, arguments, response string) (*mcp.CallToolResult, map[string]any, error) {
	t.Helper()
	return runDatasourceTool(t, newQueryDatasource(saveListing{metricNames: true, labelValues: true}), arguments, response)
}

func runDatasourceTool(t *testing.T, tool mcpgrafana.Tool, arguments, response string, configs ...mcpgrafana.GrafanaConfig) (*mcp.CallToolResult, map[string]any, error) {
	t.Helper()
	var posted map[string]any
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The handler runs outside the test goroutine, so it must not use require.
		// Only data source prom has a name; other lookups, and the frontend settings, are not found.
		switch r.URL.Path {
		case "/api/ds/query":
		case "/api/datasources/uid/sql", "/api/datasources/uid/custom", "/api/datasources/uid/amazon", "/api/datasources/uid/vm":
			uid := strings.TrimPrefix(r.URL.Path, "/api/datasources/uid/")
			kind := map[string]string{
				"sql": "postgres", "custom": "custom-plugin",
				"amazon": "grafana-amazonprometheus-datasource", "vm": victoriaMetricsDatasourceType,
			}[uid]
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"uid":%q,"type":%q}`, uid, kind)
			return
		case "/api/datasources/uid/cloud":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"cloud","type":"stackdriver","jsonData":{"defaultProject":"configured"}}`))
			return
		case "/api/datasources/uid/prom":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"prom","name":"Prometheus","type":"prometheus"}`))
			return
		case "/api/datasources/uid/lookalike":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"lookalike","type":"grafana-foo-bar-prometheus-datasource"}`))
			return
		case "/api/datasources/uid/amp":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"amp","name":"Amazon Managed Prometheus","type":"grafana-amazonprometheus-datasource"}`))
			return
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		assert.NoError(t, json.Unmarshal(body, &posted))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(grafana.Close)
	config := mcpgrafana.GrafanaConfig{}
	if len(configs) > 0 {
		config = configs[0]
	}
	config.URL = grafana.URL
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), config)
	ctx = mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, grafana.URL, "", nil))
	result, err := tool.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: tool.Tool.Name, Arguments: json.RawMessage(arguments),
	}})
	return result, posted, err
}

func TestQueryDatasourceResult(t *testing.T) {
	before := time.Now().UnixMilli()
	result, posted, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","from":"now-6h","queries":[{"refId":"A","expr":"up","legendFormat":"{{job}}"},{"refId":"B","expr":"x("}]}`,
		dsQueryResponse)
	require.NoError(t, err)
	require.False(t, result.IsError, fmt.Sprint(result.Content[0].(*mcp.TextContent).Text))

	content, ok := result.StructuredContent.(*QueryDatasourceResult)
	require.True(t, ok)
	// tool.14: an absolute range in epoch milliseconds, and the time of the response.
	assert.Equal(t, int64(6*time.Hour/time.Millisecond), content.Data.Range.To-content.Data.Range.From)
	assert.GreaterOrEqual(t, content.Data.CapturedAt, before)
	// tool.15, tool.16: the results as they are, a partial result too.
	var results map[string]struct {
		Status int              `json:"status"`
		Frames []map[string]any `json:"frames"`
		Error  string           `json:"error"`
	}
	require.NoError(t, json.Unmarshal(content.Data.Results, &results))
	require.Len(t, results["A"].Frames, 1)
	assert.Equal(t, "bad_data: parse error", results["B"].Error)

	// tool.6, tool.12: the request has epoch milliseconds, and the defaults of each query.
	queries := posted["queries"].([]any)
	require.Len(t, queries, 2)
	first := queries[0].(map[string]any)
	assert.Equal(t, map[string]any{"uid": "prom"}, first["datasource"])
	assert.Equal(t, float64(defaultDSMaxDataPoints), first["maxDataPoints"])
	assert.Equal(t, "{{job}}", first["legendFormat"])
	// 6h over 1000 points is 21.6s, which Grafana rounds to 20s.
	assert.Equal(t, float64(20000), first["intervalMs"])
}

func TestQueryDatasourceName(t *testing.T) {
	result, _, err := runQueryDatasource(t, `{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up"}]}`, dsQueryResponse)
	require.NoError(t, err)
	assert.Equal(t, "Prometheus", result.StructuredContent.(*QueryDatasourceResult).DatasourceName)
}

func TestQueryDatasourceNameMissing(t *testing.T) {
	// A data source the lookup cannot find still charts, without a name.
	result, _, err := runQueryDatasource(t, `{"datasourceUid":"other","queries":[{"refId":"A","expr":"up"}]}`, dsQueryResponse)
	require.NoError(t, err)
	require.False(t, result.IsError)
	assert.Empty(t, result.StructuredContent.(*QueryDatasourceResult).DatasourceName)
}

func TestDSIntervalMsRoundsAsGrafana(t *testing.T) {
	// The range over 1000 points, rounded as rangeutil.roundInterval of Grafana. An unrounded 7d interval (604.8s) makes
	// the Prometheus data source expand $__rate_interval to 10m19.8s, which PromQL rejects.
	for _, tc := range []struct {
		span time.Duration
		want int64
	}{
		{15 * time.Minute, 1000},
		{time.Hour, 5000},
		{6 * time.Hour, 20000},
		{24 * time.Hour, 60000},
		{7 * 24 * time.Hour, 600000},
	} {
		assert.Equal(t, tc.want, dsIntervalMs(tc.span.Milliseconds(), defaultDSMaxDataPoints), tc.span.String())
	}
}

func TestQueryDatasourceGrafanaURL(t *testing.T) {
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(dsQueryResponse))
	}))
	t.Cleanup(grafana.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
	result, err := QueryDatasource.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: "query_datasource", Arguments: json.RawMessage(`{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up"}]}`),
	}})
	require.NoError(t, err)
	// tool.27: with no public URL, the configured URL.
	assert.Equal(t, grafana.URL, result.StructuredContent.(*QueryDatasourceResult).GrafanaURL)
}

func TestQueryDatasourceKeepsQueryValues(t *testing.T) {
	_, posted, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","queries":[{"refId":"A","datasource":{"uid":"prom","type":"prometheus"},"maxDataPoints":50,"intervalMs":7000}]}`,
		dsQueryResponse)
	require.NoError(t, err)
	query := posted["queries"].([]any)[0].(map[string]any)
	assert.Equal(t, float64(50), query["maxDataPoints"])
	assert.Equal(t, float64(7000), query["intervalMs"])
	assert.Equal(t, map[string]any{"uid": "prom", "type": "prometheus"}, query["datasource"])
}

func TestQueryDatasourceTimeFormats(t *testing.T) {
	for name, arguments := range map[string]string{
		"integer":  `{"datasourceUid":"prom","from":1700000000000,"to":1700003600000,"queries":[{"refId":"A"}]}`,
		"string":   `{"datasourceUid":"prom","from":"1700000000000","to":"1700003600000","queries":[{"refId":"A"}]}`,
		"relative": `{"datasourceUid":"prom","from":"now-1h","to":"now","queries":[{"refId":"A"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			result, _, err := runQueryDatasource(t, arguments, dsQueryResponse)
			require.NoError(t, err)
			content := result.StructuredContent.(*QueryDatasourceResult)
			assert.Equal(t, int64(time.Hour/time.Millisecond), content.Data.Range.To-content.Data.Range.From)
		})
	}
}

func TestQueryDatasourceRejectsBadArguments(t *testing.T) {
	for name, tc := range map[string]struct{ arguments, message string }{
		"no queries":      {`{"datasourceUid":"prom","queries":[]}`, "at least one query"},
		"no refId":        {`{"datasourceUid":"prom","queries":[{"expr":"up"}]}`, "no refId"},
		"duplicate refId": {`{"datasourceUid":"prom","queries":[{"refId":"A"},{"refId":"A"}]}`, "more than once"},
		"other source":    {`{"datasourceUid":"prom","queries":[{"refId":"A","datasource":{"uid":"loki"}}]}`, "another data source"},
		"name as source":  {`{"datasourceUid":"prom","queries":[{"refId":"A","datasource":"Prometheus"}]}`, "another data source"},
		"bad maxPoints":   {`{"datasourceUid":"prom","queries":[{"refId":"A","maxDataPoints":0}]}`, "maxDataPoints"},
		"reversed range":  {`{"datasourceUid":"prom","from":"now","to":"now-1h","queries":[{"refId":"A"}]}`, "before"},
		"bad time":        {`{"datasourceUid":"prom","from":"yesterday-ish","queries":[{"refId":"A"}]}`, "from"},
		"empty title":     {`{"datasourceUid":"prom","title":"","queries":[{"refId":"A"}]}`, "white space"},
		"blank title":     {`{"datasourceUid":"prom","title":" \t","queries":[{"refId":"A"}]}`, "white space"},
		"long title":      {`{"datasourceUid":"prom","title":"` + strings.Repeat("é", 101) + `","queries":[{"refId":"A"}]}`, "at most 100"},
		"bom title":       {`{"datasourceUid":"prom","title":"\ufeff\u3000","queries":[{"refId":"A"}]}`, "white space"},
	} {
		t.Run(name, func(t *testing.T) {
			queried := false
			grafana := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { queried = true }))
			t.Cleanup(grafana.Close)
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
			result, err := QueryDatasource.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Name: "query_datasource", Arguments: json.RawMessage(tc.arguments),
			}})
			message := ""
			if err != nil {
				message = err.Error()
			} else {
				require.True(t, result.IsError)
				message = result.Content[0].(*mcp.TextContent).Text
			}
			assert.Contains(t, message, tc.message)
			assert.False(t, queried, "tool.4, tool.10: no query")
		})
	}
}

func TestQueryDatasourceNullDatasourceGetsTheDefault(t *testing.T) {
	_, posted, err := runQueryDatasource(t, `{"datasourceUid":"prom","queries":[{"refId":"A","datasource":null}]}`, `{"results":{"A":{"status":200}}}`)
	require.NoError(t, err)
	query := posted["queries"].([]any)[0].(map[string]any)
	assert.Equal(t, map[string]any{"uid": "prom"}, query["datasource"])
}

// dsStringBody is a response whose size is n bytes: one frame with a string and a number, so a chart fits.
func dsStringBody(n int) string {
	head := `{"results":{"A":{"status":200,"frames":[{"schema":{"fields":[{"name":"v","type":"string"},{"name":"n","type":"number"}]},"data":{"values":[["`
	tail := `"],[1]]}}]}}}`
	return head + strings.Repeat("x", n-len(head)-len(tail)) + tail
}

func TestQueryDatasourceTooLarge(t *testing.T) {
	for name, size := range map[string]int{
		"body past the budget":            maxDSResultBytes + 1,
		"body in, result past the budget": maxDSResultBytes - 10,
	} {
		t.Run(name, func(t *testing.T) {
			result, _, err := runQueryDatasource(t, `{"datasourceUid":"prom","queries":[{"refId":"A"}]}`, dsStringBody(size))
			require.NoError(t, err)
			// tool.24, tool.25: the too-large tool error, one text item, and no structured content.
			require.True(t, result.IsError)
			assert.Nil(t, result.StructuredContent)
			require.Len(t, result.Content, 1)
			assert.Equal(t,
				"too-large: The result is larger than 1048576 bytes. Use a shorter range, a larger intervalMs or fewer series.",
				result.Content[0].(*mcp.TextContent).Text)
		})
	}
}

func TestQueryDatasourceResultSizeIsTheMarshaledSize(t *testing.T) {
	result, _, err := runQueryDatasource(t, `{"datasourceUid":"prom","title":"t","unit":"s","queries":[{"refId":"A"}]}`, dsStringBody(4096))
	require.NoError(t, err)
	require.False(t, result.IsError)
	content := result.StructuredContent.(*QueryDatasourceResult)
	body, err := json.Marshal(content)
	require.NoError(t, err)
	size, err := dsResultSize(*content)
	require.NoError(t, err)
	assert.Equal(t, len(body), size)
	assert.NotNil(t, content.Data.Results, "the size does not change the result")
}

func TestQueryDatasourceSchemaOfTitle(t *testing.T) {
	var schema struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(QueryDatasource.Tool.InputSchema.(json.RawMessage), &schema))
	title := schema.Properties["title"]
	assert.Equal(t, "string", title["type"])
	assert.Equal(t, `\S`, title["pattern"])
	assert.Equal(t, float64(maxDSTitleChars), title["maxLength"])
	assert.NotEmpty(t, title["description"])
}

func TestQueryDatasourceSchemaAcceptsIntegerTimes(t *testing.T) {
	body, err := json.Marshal(QueryDatasource.Tool.InputSchema)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"integer"`)
	assert.Contains(t, string(body), `"datasourceUid"`)
}

func TestQueryDatasourceFailedQueryNotes(t *testing.T) {
	// tool.29: one note for each entry with an error, also when every entry has one.
	for name, tc := range map[string]struct {
		response string
		want     []string
	}{
		"partial": {dsQueryResponse, []string{"Query B failed: bad_data: parse error"}},
		"all": {
			`{"results":{"B":{"status":400,"error":"two"},"A":{"status":500,"error":"one"}}}`,
			[]string{"Query A failed: one", "Query B failed: two"},
		},
		"none": {`{"results":{"A":{"status":200,"frames":[]}}}`, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			result, _, err := runQueryDatasource(t,
				`{"datasourceUid":"prom","queries":[{"refId":"A"},{"refId":"B"}]}`, tc.response)
			require.NoError(t, err)
			content := result.StructuredContent.(*QueryDatasourceResult)
			assert.Equal(t, tc.want, content.AppNotes())
			// The notes are for render_grafana_app: they are not in the structured content.
			body, err := json.Marshal(content)
			require.NoError(t, err)
			assert.NotContains(t, string(body), "notes")
		})
	}
}

func TestQueryDatasourceTypeAndUnit(t *testing.T) {
	// tool.7, tool.21 to tool.23: the type of the model, the unit on the panel and on each alternative.
	result, _, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","type":"streamgraph","unit":"reqps","queries":[{"refId":"A"}]}`,
		`{"results":{"A":{"status":200,"frames":[{"schema":{"fields":[{"name":"time","type":"time"},{"name":"v","type":"number"}]},"data":{"values":[[1700000000000,1700000060000],[1,2]]}}]}}}`)
	require.NoError(t, err)
	require.False(t, result.IsError)
	content := result.StructuredContent.(*QueryDatasourceResult)
	assert.Equal(t, "streamgraph", content.Chart)
	assert.Equal(t, "grafana-echartsstream-panel", content.Panel.Type)
	assert.Equal(t, map[string]any{"streamChartType": "river"}, content.Panel.Options)
	unit := map[string]any{"defaults": map[string]any{"unit": "reqps"}}
	assert.Equal(t, unit, content.Panel.FieldConfig)
	require.NotEmpty(t, content.Alternatives)
	for _, alternative := range content.Alternatives {
		assert.NotEqual(t, "streamgraph", alternative.Chart)
		assert.Equal(t, unit, alternative.Panel.FieldConfig)
	}
	body, err := json.Marshal(content)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"fieldConfig":{"defaults":{"unit":"reqps"}}`)
}

func TestQueryDatasourceNoUnitHasNoFieldConfig(t *testing.T) {
	result, _, err := runQueryDatasource(t, `{"datasourceUid":"prom","queries":[{"refId":"A"}]}`, dsQueryResponse)
	require.NoError(t, err)
	body, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "fieldConfig")
}

func TestQueryDatasourceOffsetGuidanceWithoutPrometheusTools(t *testing.T) {
	result, _, err := runQueryDatasource(t, `{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up offset 1h"}]}`, `{"results":{"A":{"frames":[]}}}`)
	require.NoError(t, err)
	require.Contains(t, appText("query_datasource", result.StructuredContent, nil), "Query A: The query uses an offset or @ modifier")
}

func TestQueryDatasourceNoRowsDoesNotCheckType(t *testing.T) {
	// tool.19: with no rows the type is not checked, and the chart is the chart of the type.
	result, _, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","type":"sankey","queries":[{"refId":"A"}]}`,
		`{"results":{"A":{"status":200,"frames":[]}}}`)
	require.NoError(t, err)
	require.False(t, result.IsError)
	assert.Equal(t, "sankey", result.StructuredContent.(*QueryDatasourceResult).Chart)
}

func TestQueryDatasourceRejectsUnknownType(t *testing.T) {
	result, posted, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","type":"pie","queries":[{"refId":"A"}]}`, dsQueryResponse)
	if err == nil {
		require.True(t, result.IsError)
	}
	assert.Nil(t, posted, "tool.4: no query")
	body, err := json.Marshal(QueryDatasource.Tool.InputSchema)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"sankey"`)
	// tool.50: the description of type does not list the data that each chart needs.
	assert.Contains(t, string(body), `"description":"Optional chart to draw. With no type, the chart comes from the data. get_chart_options gives the data that a chart needs."`)
	assert.NotContains(t, string(body), "a time field and number fields")
}

func TestQueryDatasourceTypeMismatchWhenNoChartFits(t *testing.T) {
	// tool.20: if no chart fits, <charts> is none.
	result, _, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","type":"sankey","queries":[{"refId":"A"}]}`,
		`{"results":{"A":{"status":200,"frames":[{"schema":{"fields":[{"name":"ok","type":"boolean"}]},"data":{"values":[[true,false]]}}]}}}`)
	require.NoError(t, err)
	require.True(t, result.IsError)
	assert.Equal(t,
		"type-mismatch: sankey needs source, target and value fields, or number fields with source and target labels. Charts that fit: none.",
		result.Content[0].(*mcp.TextContent).Text)
}

func runQueryDatasourceStatus(t *testing.T, status int, response string) (*mcp.CallToolResult, error) {
	t.Helper()
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(grafana.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
	return QueryDatasource.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: "query_datasource", Arguments: json.RawMessage(`{"datasourceUid":"prom","queries":[{"refId":"A"},{"refId":"B"}]}`),
	}})
}

// Grafana answers a failed query with 400 and the results of each query: a partial result (tool.16, tool.29).
func TestQueryDatasourcePartialFailure(t *testing.T) {
	result, err := runQueryDatasourceStatus(t, http.StatusBadRequest, `{"results":{`+
		`"A":{"status":200,"frames":[{"schema":{"fields":[{"name":"Time","type":"time"},{"name":"Value","type":"number"}]},"data":{"values":[[1,2],[3,4]]}}]},`+
		`"B":{"status":400,"error":"parse error","frames":[{"schema":{},"data":{"values":[]}}]}}}`)
	require.NoError(t, err)
	require.False(t, result.IsError)
	content := result.StructuredContent.(*QueryDatasourceResult)
	assert.Equal(t, "timeseries", content.Chart)
	assert.Equal(t, []string{"Query B failed: parse error"}, content.AppNotes())
}

func TestQueryDatasourceStatusWithoutResults(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		response string
	}{
		"not found":     {http.StatusNotFound, `{"message":"Data source not found"}`},
		"no entries":    {http.StatusBadRequest, `{"results":{}}`},
		"not JSON":      {http.StatusInternalServerError, `<html>bad gateway</html>`},
		"empty body":    {http.StatusBadGateway, ``},
		"no results ok": {http.StatusOK, `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := runQueryDatasourceStatus(t, tc.status, tc.response)
			require.NoError(t, err)
			require.True(t, result.IsError)
			assert.Nil(t, result.StructuredContent)
			message := result.Content[0].(*mcp.TextContent).Text
			if tc.status != http.StatusOK {
				assert.Contains(t, message, fmt.Sprintf("query returned status %d: %s", tc.status, tc.response))
			} else {
				assert.Contains(t, message, "returned no results")
			}
		})
	}
}

func TestQueryDatasourcePicksStatForOneRow(t *testing.T) {
	// One row matches the single-value rule of pick.json, which picks stat.
	response := `{"results":{"A":{"status":200,"frames":[{"schema":{"refId":"A","fields":[{"name":"time","type":"time"},{"name":"value","type":"number"}]},"data":{"values":[[1700000000000],[1.5]]}}]}}}`
	result, _, err := runQueryDatasource(t, `{"datasourceUid":"prom","queries":[{"refId":"A"}]}`, response)
	require.NoError(t, err)
	require.False(t, result.IsError)
	assert.Equal(t, "stat", result.StructuredContent.(*QueryDatasourceResult).Chart)

	result, posted, err := runQueryDatasource(t, `{"datasourceUid":"prom","type":"stat","queries":[{"refId":"A"}]}`, response)
	require.NoError(t, err)
	assert.False(t, result.IsError)
	assert.NotNil(t, posted)
}

// query_datasource posts through doDSQueryRaw, so --loki-enforced-matchers applies to it: dsquery in the default set
// is no way around the enforcement (#1821).
func TestQueryDatasourceAppliesLokiEnforcedMatchers(t *testing.T) {
	var posted map[string]any
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/logs":
			_, _ = w.Write([]byte(`{"uid":"logs","name":"Loki","type":"loki"}`))
		case "/api/ds/query":
			body, _ := io.ReadAll(r.Body)
			assert.NoError(t, json.Unmarshal(body, &posted))
			_, _ = w.Write([]byte(dsQueryResponse))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(grafana.Close)
	call := func(arguments string) (*mcp.CallToolResult, error) {
		return QueryDatasource.Handler(enforceTestCtx(grafana, true), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
			Name: "query_datasource", Arguments: json.RawMessage(arguments),
		}})
	}

	_, err := call(`{"datasourceUid":"logs","queries":[{"refId":"A","expr":"{app=\"secret\"}"}]}`)
	require.NoError(t, err)
	require.NotNil(t, posted, "the query reached /api/ds/query")
	expr := posted["queries"].([]any)[0].(map[string]any)["expr"].(string)
	assert.Contains(t, expr, `agent_safe="true"`, "the enforced matcher is in the LogQL that Grafana gets")

	// A Loki query that the matchers cannot go into is refused, not sent.
	posted = nil
	result, err := call(`{"datasourceUid":"logs","queries":[{"refId":"A","rawSql":"select 1"}]}`)
	refused := err != nil || (result != nil && result.IsError)
	assert.True(t, refused)
	assert.Nil(t, posted)
}

func TestDatasourceExecutionParity(t *testing.T) {
	const frames = `{"results":{"A":{"frames":[{"schema":{"refId":"A","fields":[{"name":"time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"value","type":"number","labels":{"job":"probe"},"typeInfo":{"frame":"float64"}}]},"data":{"values":[[1700000000000],[1.5]]}}]}}}`
	for _, kind := range []string{"range", "instant"} {
		t.Run(kind, func(t *testing.T) {
			legacy, lp, err := runDatasourceTool(t, QueryPrometheus, fmt.Sprintf(`{"datasourceUid":"prom","expr":"up","queryType":%q,"startTime":"2023-11-14T21:13:20Z","endTime":"2023-11-14T22:13:20Z","stepSeconds":30}`, kind), frames)
			require.NoError(t, err)
			require.False(t, legacy.IsError)
			actual, posted, err := runQueryDatasource(t, fmt.Sprintf(`{"datasourceUid":"prom","from":"1699996400000","to":"1700000000000","queries":[{"refId":"A","datasource":{"uid":"prom","type":"prometheus"},"expr":"up","instant":%t,"range":%t,"interval":"30s","intervalMs":30000,"maxDataPoints":11000}]}`, kind == "instant", kind == "range"), frames)
			require.NoError(t, err)
			require.False(t, actual.IsError)
			require.Equal(t, lp["queries"], posted["queries"])
			require.Equal(t, lp["to"], posted["to"])
			if kind == "range" {
				require.Equal(t, lp["from"], posted["from"])
			}
			require.Contains(t, legacy.Content[0].(*mcp.TextContent).Text, "1.5")
			require.Contains(t, legacy.Content[0].(*mcp.TextContent).Text, "probe")
			require.Contains(t, string(actual.StructuredContent.(*QueryDatasourceResult).Data.Results), "1.5")
		})
	}
}

func TestQueryDatasourceDirectReturnsValues(t *testing.T) {
	args, err := os.ReadFile("testdata/direct-query/values-args.json")
	require.NoError(t, err)
	expected, err := os.ReadFile("testdata/direct-query/values-result.json")
	require.NoError(t, err)
	result, _, err := runDatasourceTool(t, queryDatasourceValues, string(args), string(expected))
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Len(t, result.Content, 1)
	require.JSONEq(t, string(expected), result.Content[0].(*mcp.TextContent).Text)
	require.Nil(t, result.StructuredContent)
}
func TestInstantDatasourceQueryPreservesRangeMacro(t *testing.T) {
	matchers, err := ParseEnforcedMatchers(`tenant="example"`)
	require.NoError(t, err)
	result, posted, err := runDatasourceTool(t, QueryDatasource,
		`{"datasourceUid":"prom","from":"now-1h","to":"now","queries":[{"refId":"A","expr":"increase(requests_total[$__range])","instant":true}]}`,
		dsQueryResponse, mcpgrafana.GrafanaConfig{PrometheusEnforcedMatchers: matchers})
	require.NoError(t, err)
	require.False(t, result.IsError)
	expr := posted["queries"].([]any)[0].(map[string]any)["expr"]
	require.Equal(t, `increase(requests_total{tenant="example"}[1h])`, expr)
}

func TestDirectDatasourcePreservesHTMLCharacters(t *testing.T) {
	value := strings.Repeat("<>&", 2000)
	response := `{"results":{"A":{"frames":[{"data":{"values":[["` + value + `"]]}}]}}}`
	result, posted, err := runDatasourceTool(t, queryDatasourceValues, `{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up"}]}`, response)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Contains(t, result.Content[0].(*mcp.TextContent).Text, value)
	require.EqualValues(t, 20, posted["queries"].([]any)[0].(map[string]any)["maxDataPoints"])
}

func TestDirectDatasourceResultLimit(t *testing.T) {
	// Grafana's response may be up to 1 MB, so that trace frames can be turned into span trees, but any other result
	// must still fit in 32 KB.
	for _, size := range []int{directResultBytes, maxDSResultBytes} {
		value := strings.Repeat("x", size)
		response := `{"results":{"A":{"frames":[{"data":{"values":[["` + value + `"]]}}]}}}`
		result, _, err := runDatasourceTool(t, queryDatasourceValues, `{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up"}]}`, response)
		require.NoError(t, err)
		require.True(t, result.IsError, size)
		require.Contains(t, result.Content[0].(*mcp.TextContent).Text, "too-large", size)
	}
}

func TestDatasourceMatcherPolicyRefusesUnverifiedQueries(t *testing.T) {
	matchers, err := ParseEnforcedMatchers(`tenant="example"`)
	require.NoError(t, err)
	for _, args := range []string{
		`{"datasourceUid":"unknown","queries":[{"refId":"A","expr":"up"}]}`,
		`{"datasourceUid":"prom","queries":[{"refId":"A"}]}`,
	} {
		result, posted, err := runDatasourceTool(t, QueryDatasource, args, dsQueryResponse, mcpgrafana.GrafanaConfig{PrometheusEnforcedMatchers: matchers})
		require.True(t, err != nil || result.IsError)
		require.Nil(t, posted)
	}
}

func TestDatasourcePrometheusTiming(t *testing.T) {
	matchers, err := ParseEnforcedMatchers(`tenant="example"`)
	require.NoError(t, err)
	for _, tc := range []struct{ interval, want string }{{"", "[1m]"}, {`,"interval":"1s"`, "[6s]"}, {`,"interval":"0s"`, "[1m]"}, {`,"interval":"$__rate_interval"`, "[1m]"}, {`,"interval":"$__interval"`, "[20s]"}, {`,"interval":"$__interval_ms"`, "[20s]"}, {`,"interval":"${__interval_ms}"`, "[20s]"}, {`,"interval":"1m"`, "[4m]"}, {`,"interval":"1d"`, "[4d]"}, {`,"interval":"<10m>"`, "[40m]"}, {`,"interval":"30"`, "[2m]"}} {
		args := `{"datasourceUid":"prom","from":"now-1h","queries":[{"refId":"A","expr":"rate(x[$__rate_interval])","intervalMs":5000.5` + tc.interval + `}]}`
		result, posted, err := runDatasourceTool(t, QueryDatasource, args, dsQueryResponse, mcpgrafana.GrafanaConfig{PrometheusEnforcedMatchers: matchers})
		require.NoError(t, err)
		require.False(t, result.IsError)
		require.Contains(t, posted["queries"].([]any)[0].(map[string]any)["expr"], tc.want)
	}
	policy := mcpgrafana.GrafanaConfig{PrometheusGuardrailMode: "enforce", PrometheusGuardrailMaxPoints: 1000, PrometheusGuardrailMaxRange: 24 * time.Hour}
	for _, tc := range []struct {
		window, target string
		blocked        bool
	}{
		{"1m", `"expr":"up","interval":"500ms","maxDataPoints":11000`, false},
		{"3h", `"expr":"up","interval":"1s","intervalFactor":1000000`, false},
		{"10m", `"expr":"up","interval":"500ms","maxDataPoints":11000`, true},
		{"3h", `"expr":"up","intervalMs":3600000,"interval":"1s","maxDataPoints":11000`, true},
		{"3h", `"expr":"up","intervalMs":1000,"interval":"1h","maxDataPoints":11000`, false},
		{"30d", `"expr":"increase(x[$__range])","instant":true`, true},
	} {
		args := `{"datasourceUid":"prom","from":"now-` + tc.window + `","queries":[{"refId":"A",` + tc.target + `}]}`
		result, posted, err := runDatasourceTool(t, QueryDatasource, args, dsQueryResponse, policy)
		require.Equal(t, tc.blocked, err != nil || result.IsError)
		require.Equal(t, tc.blocked, posted == nil)
	}
}

func TestRestrictedPrometheusBatch(t *testing.T) {
	restricted := saveListing{restricted: true}
	matchers, err := ParseEnforcedMatchers(`tenant="example"`)
	require.NoError(t, err)
	for _, tool := range []mcpgrafana.Tool{newQueryDatasource(restricted), newDatasourceValues(restricted)} {
		result, posted, err := runDatasourceTool(t, tool, `{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up"}]}`, dsQueryResponse)
		require.NoError(t, err)
		require.False(t, result.IsError)
		target := posted["queries"].([]any)[0].(map[string]any)
		require.Equal(t, false, target["instant"])
		require.Equal(t, true, target["range"])
		require.Equal(t, map[string]any{"uid": "prom", "type": "prometheus"}, target["datasource"])
		for _, uid := range []string{"sql", "custom", "cloud", "lookalike", "unknown"} {
			result, posted, err := runDatasourceTool(t, tool, fmt.Sprintf(`{"datasourceUid":%q,"queries":[{"refId":"A","expr":"up"}]}`, uid), dsQueryResponse)
			require.True(t, err != nil || result.IsError)
			require.Nil(t, posted)
		}
		for _, uid := range []string{"vm", "cloud"} {
			for _, cfg := range []mcpgrafana.GrafanaConfig{{}, {PrometheusEnforcedMatchers: matchers}} {
				args := fmt.Sprintf(`{"datasourceUid":%q,"queries":[{"refId":"A","expr":"up"}]}`, uid)
				result, posted, err := runDatasourceTool(t, tool, args, dsQueryResponse, cfg)
				if err != nil {
					require.ErrorContains(t, err, "read-only queries require a resolved Prometheus datasource")
				} else {
					require.True(t, result.IsError)
					require.Contains(t, result.Content[0].(*mcp.TextContent).Text, "read-only queries require a resolved Prometheus datasource")
				}
				require.Nil(t, posted)
			}
		}
		// A Grafana Prometheus flavor is accepted, keeps its own plugin type in the target, and gets the matchers.
		for _, ds := range []string{`"datasource":{"uid":"amp"},`, `"datasource":{"uid":"amp","type":"prometheus"},`, `"datasource":{"uid":"amp","type":"grafana-amazonprometheus-datasource"},`, ``} {
			result, posted, err := runDatasourceTool(t, tool, fmt.Sprintf(`{"datasourceUid":"amp","queries":[{"refId":"A",%s"expr":"up"}]}`, ds), dsQueryResponse,
				mcpgrafana.GrafanaConfig{PrometheusEnforcedMatchers: matchers})
			require.NoError(t, err)
			require.False(t, result.IsError)
			target := posted["queries"].([]any)[0].(map[string]any)
			require.Equal(t, map[string]any{"uid": "amp", "type": "grafana-amazonprometheus-datasource"}, target["datasource"])
			require.Equal(t, `up{tenant="example"}`, target["expr"])
		}
		result, posted, err = runDatasourceTool(t, tool, `{"datasourceUid":"amp","queries":[{"refId":"A","datasource":{"uid":"amp","type":"mysql"},"expr":"up"}]}`, dsQueryResponse)
		require.True(t, err != nil || result.IsError)
		require.Nil(t, posted)
		result, posted, err = runDatasourceTool(t, tool,
			`{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up"},{"refId":"B","expr":"up("}]}`,
			dsQueryResponse, mcpgrafana.GrafanaConfig{PrometheusGuardrailMode: "off"})
		require.True(t, err != nil || result.IsError)
		require.Nil(t, posted)
		for _, mode := range []string{"off", "enforce"} {
			cfg := mcpgrafana.GrafanaConfig{PrometheusGuardrailMode: mode, PrometheusEnforcedMatchers: matchers}
			for _, kind := range []string{"instant", "range"} {
				result, posted, err := runDatasourceTool(t, tool, fmt.Sprintf(`{"datasourceUid":"prom","from":"now-1m","queries":[{"refId":"A","expr":"up","%s":true}]}`, kind), dsQueryResponse, cfg)
				require.NoError(t, err)
				require.False(t, result.IsError)
				require.Equal(t, `up{tenant="example"}`, posted["queries"].([]any)[0].(map[string]any)["expr"])
			}
			for _, extra := range []string{`"rawSql":"select 1"`, `"datasource":{"uid":"prom","type":"mysql"}`, `"queryType":"metadata"`} {
				result, posted, err := runDatasourceTool(t, tool, fmt.Sprintf(`{"datasourceUid":"prom","queries":[{"refId":"A","expr":"up"},{"refId":"B","expr":"up",%s}]}`, extra), dsQueryResponse, cfg)
				require.True(t, err != nil || result.IsError)
				require.Nil(t, posted)
			}
		}
	}
}

func TestLegacyPrometheusRangeConvertsEverySampleReturned(t *testing.T) {
	const start = int64(1700000000000)
	var times, values []int64
	for i := int64(0); i < 61; i++ {
		times = append(times, start+i*30000)
		values = append(values, i)
	}
	columns, err := json.Marshal([][]int64{times, values})
	require.NoError(t, err)
	response := fmt.Sprintf(`{"results":{"A":{"frames":[{"schema":{"refId":"A","fields":[{"name":"time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"value","type":"number","labels":{"job":"probe"},"typeInfo":{"frame":"float64"}}]},"data":{"values":%s}}]}}}`, columns)
	result, posted, err := runDatasourceTool(t, QueryPrometheus,
		`{"datasourceUid":"prom","expr":"up","queryType":"range","startTime":"1700000000000","endTime":"1700001800000","stepSeconds":30}`, response)
	require.NoError(t, err)
	require.False(t, result.IsError)
	target := posted["queries"].([]any)[0].(map[string]any)
	require.EqualValues(t, 30000, target["intervalMs"])
	direct, directPost, err := runDatasourceTool(t, queryDatasourceValues,
		`{"datasourceUid":"prom","from":"1700000000000","to":"1700001800000","queries":[{"refId":"A","datasource":{"uid":"prom","type":"prometheus"},"expr":"up","range":true,"instant":false,"interval":"30s","intervalMs":30000,"maxDataPoints":11000}]}`, response)
	require.NoError(t, err)
	require.False(t, direct.IsError)
	require.Equal(t, posted, directPost)
	require.JSONEq(t, response, direct.Content[0].(*mcp.TextContent).Text)
	var decoded struct {
		Data []struct {
			Metric map[string]string
			Values [][]any
		}
	}
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &decoded))
	require.Len(t, decoded.Data, 1)
	require.Equal(t, "probe", decoded.Data[0].Metric["job"])
	require.Len(t, decoded.Data[0].Values, len(times))
	for i, sample := range decoded.Data[0].Values {
		require.Equal(t, []any{float64(times[i]) / 1000, fmt.Sprint(values[i])}, sample)
	}
}

func TestLegacyPrometheusCloudMonitoringProject(t *testing.T) {
	for _, tc := range []struct{ override, want string }{{"", "configured"}, {"other", "other"}} {
		t.Run(tc.want, func(t *testing.T) {
			result, posted, err := runDatasourceTool(t, QueryPrometheus, fmt.Sprintf(
				`{"datasourceUid":"cloud","expr":"up","queryType":"instant","endTime":"1700000000000","projectName":%q}`, tc.override), dsQueryResponse)
			require.NoError(t, err)
			require.False(t, result.IsError)
			target := posted["queries"].([]any)[0].(map[string]any)
			require.Equal(t, tc.want, target["promQLQuery"].(map[string]any)["projectName"])
			require.Equal(t, tc.want, target["timeSeriesList"].(map[string]any)["projectName"])
		})
	}
}
