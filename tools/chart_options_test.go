//go:build unit

package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useFixtureChartOptions gives the chart-options.json of the set options to the Source, in place of the file of the
// Renderer (fixtures.18).
func useFixtureChartOptions(t *testing.T) {
	t.Helper()
	data, err := fs.ReadFile(vizFixtures, "options/chart-options.json")
	require.NoError(t, err)
	var file struct{ Charts map[string]chartOptionLists }
	require.NoError(t, json.Unmarshal(data, &file))
	renderer := vizChartOptions
	vizChartOptions = file.Charts
	t.Cleanup(func() { vizChartOptions = renderer })
}

// The CI check of tool.48 and tool.49: the chart-options.json in the binary passes the checks of the start of the
// server. Each default also validates against the schema of its option, so the Source can read each schema.
func TestRendererChartOptions(t *testing.T) {
	require.NoError(t, vizChartOptionsErr)
	require.NotEmpty(t, vizChartOptions)
	for chart, lists := range vizChartOptions {
		for _, option := range slices.Concat(lists.Options, lists.FieldConfig) {
			if option.Default == nil {
				continue
			}
			var value any
			require.NoError(t, json.Unmarshal(option.Default, &value))
			assert.True(t, option.accepts(value), "%s: the default of %s must be %s", chart, option.Path, optionTypeText(option.Schema))
		}
	}
}

// A chart-options.json that is not correct does not load (tool.48, tool.49).
func TestLoadChartOptionsRefusesAFileThatIsNotCorrect(t *testing.T) {
	manifestOf := func(data []byte) []byte {
		return fmt.Appendf(nil, `{"chartOptionsSha256":"%x"}`, sha256.Sum256(data))
	}
	for _, tc := range []struct {
		name   string
		change func(file map[string]any)
		want   string
	}{
		{"no entry for a chart", func(f map[string]any) { delete(f["charts"].(map[string]any), "stat") }, "charts has"},
		{"no version for a panel", func(f map[string]any) { delete(f["panels"].(map[string]any), "grafana-echartsstat-panel") }, "panels has"},
		{"not the schema", func(f map[string]any) { f["extra"] = true }, "chart-options.json: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var file map[string]any
			require.NoError(t, json.Unmarshal([]byte(mcpgrafana.VizChartOptionsJSON), &file))
			tc.change(file)
			data, err := json.Marshal(file)
			require.NoError(t, err)
			_, err = loadChartOptions(data, manifestOf(data))
			require.ErrorContains(t, err, tc.want)
		})
	}
	t.Run("not the hash of the manifest", func(t *testing.T) {
		_, err := loadChartOptions([]byte(mcpgrafana.VizChartOptionsJSON), manifestOf([]byte("another file")))
		require.ErrorContains(t, err, "sha256")
	})
}

// With a file that is not correct, the server does as with no dsquery (tool.48).
func TestResolveListsNoDsqueryWithoutChartOptions(t *testing.T) {
	vizChartOptionsErr = errors.New("not correct")
	t.Cleanup(func() { vizChartOptionsErr = nil })
	sel := Resolve(Policy{Categories: []string{"prometheus", "rendering", "dsquery"}})
	names := make([]string, len(sel.Tools))
	for i, tool := range sel.Tools {
		names[i] = tool.Tool.Name
	}
	assert.NotContains(t, names, "render_grafana_app")
	assert.Contains(t, names, "query_prometheus")
	assert.NotContains(t, names, "get_chart_options")
	assert.NotContains(t, names, "save_chart")
	assert.False(t, sel.vizRenderer, "render_grafana_app does not list query_datasource")
	for _, category := range sel.Categories {
		assert.NotEqual(t, "dsquery", category.Name)
	}
}

// The chart line follows the text line, and names save_chart when the server lists it (tool.46, save.29).
func TestAppTextHasTheChartLine(t *testing.T) {
	text := "Sent the query_datasource result to the Grafana App. The view draws after this result.\n"
	result := &QueryDatasourceResult{Chart: "barchart", notes: []string{"Query B failed: bad"}}
	assert.Equal(t, text+"Chart: barchart. get_chart_options lists its options.\nQuery B failed: bad", appText("query_datasource", result, nil))
	result.listed = saveListing{dashboard: true}
	assert.Equal(t, text+"Chart: barchart. get_chart_options lists its options. save_chart saves it to a dashboard.\nQuery B failed: bad", appText("query_datasource", result, nil))
	result.listed = saveListing{dashboard: true, noChartOptions: true}
	assert.Equal(t, text+"Chart: barchart. save_chart saves it to a dashboard.\nQuery B failed: bad", appText("query_datasource", result, nil))
}

// A result with queries tells the model their format when the server lists save_chart (tool.86, save.29, fixtures.58).
func TestAppChartLineHasTheQueryFormat(t *testing.T) {
	result := &QueryDatasourceResult{Chart: "heatmap", Queries: []map[string]any{{"refId": "A", "format": "heatmap"}}}
	assert.Equal(t, "Chart: heatmap. get_chart_options lists its options.", result.AppChartLine())
	result.listed = saveListing{dashboard: true}
	assert.Equal(t, "Chart: heatmap. get_chart_options lists its options. save_chart saves it to a dashboard. Save it with format heatmap on each query.", result.AppChartLine())
	result.Queries = nil
	assert.Equal(t, "Chart: heatmap. get_chart_options lists its options. save_chart saves it to a dashboard.", result.AppChartLine())
}

// The queries keep their keys and get the format, and the arguments do not change (tool.86).
func TestDSChartQueriesCopiesTheQueries(t *testing.T) {
	queries := []map[string]any{{"refId": "A", "expr": "x_bucket", "format": "time_series"}}
	got := dsChartQueries("heatmap", map[string]any{"isClassicHistograms": true}, queries)
	assert.Equal(t, []map[string]any{{"refId": "A", "expr": "x_bucket", "format": "heatmap"}}, got)
	assert.Equal(t, "time_series", queries[0]["format"])
	assert.Nil(t, dsChartQueries("heatmap", map[string]any{"isClassicHistograms": false}, queries))
	assert.Nil(t, dsChartQueries("timeseries", map[string]any{"isClassicHistograms": true}, queries))
}

// A policy can deny get_chart_options and keep query_datasource. No text for the model then names the tool: the
// chart line, the invalid-options error of a query and of a save, and the schema of query_datasource.
func TestDeniedGetChartOptionsIsNotNamed(t *testing.T) {
	useFixtureChartOptions(t)
	sel := Resolve(Policy{Categories: []string{"rendering", "dsquery"}, Deny: []string{"get_chart_options"}})
	call := func(name string, arguments any) string {
		t.Helper()
		i := slices.IndexFunc(sel.Tools, func(tool mcpgrafana.Tool) bool { return tool.Tool.Name == name })
		require.GreaterOrEqual(t, i, 0, "%s is listed", name)
		body, err := json.Marshal(arguments)
		require.NoError(t, err)
		grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var response struct{ Body json.RawMessage }
			require.True(t, readFixtureJSON(t, "options", "response.json", &response))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(response.Body)
		}))
		t.Cleanup(grafana.Close)
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
		got, err := sel.Tools[i].Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: name, Arguments: body}})
		require.NoError(t, err)
		require.Len(t, got.Content, 1)
		return got.Content[0].(*mcp.TextContent).Text
	}
	query := func(set string) string {
		var args map[string]any
		require.True(t, readFixtureJSON(t, set, "args.json", &args))
		return call("render_grafana_app", map[string]any{"toolName": "query_datasource", "arguments": args})
	}

	assert.Equal(t, "Sent the query_datasource result to the Grafana App. The view draws after this result.\n"+
		"Chart: timeseries. save_chart saves it to a dashboard.", query("options"))
	const invalid = "invalid-options: timeseries does not accept these options: options.legend.position is not an option."
	assert.Equal(t, invalid, query("options-stale"))
	var save map[string]any
	require.True(t, readFixtureJSON(t, "save-invalid-options", "save-args.json", &save))
	assert.Equal(t, invalid, call("save_chart", save))

	schema := call("render_grafana_app", map[string]any{"toolName": "query_datasource", "arguments": map[string]any{}})
	assert.Contains(t, schema, `"fieldConfig"`)
	assert.Contains(t, schema, `Optional panel options of the chart, as in a Grafana panel JSON. Needs type."`)
	assert.NotContains(t, schema, "get_chart_options")
}

// The sets of fixtures.17 with no response.json: the Source gives invalid-options, and it does not query (tool.39).
func TestQueryDatasourceInvalidOptions(t *testing.T) {
	useFixtureChartOptions(t)
	for _, dir := range []string{"options-invalid", "options-stale"} {
		t.Run(dir, func(t *testing.T) {
			var args json.RawMessage
			var want struct{ Content []mcp.TextContent }
			require.True(t, readFixtureJSON(t, dir, "args.json", &args))
			require.True(t, readFixtureJSON(t, dir, "result.json", &want))
			grafana := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Error("the Source must not query")
			}))
			t.Cleanup(grafana.Close)
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
			got, err := QueryDatasource.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Name: "query_datasource", Arguments: args,
			}})
			require.NoError(t, err)
			require.True(t, got.IsError)
			assert.Equal(t, want.Content[0].Text, got.Content[0].(*mcp.TextContent).Text)
		})
	}
}

func TestQueryDatasourceOptionsNeedType(t *testing.T) {
	_, err := queryDatasourceWith(context.Background(), QueryDatasourceParams{
		datasourceValuesParams: datasourceValuesParams{DatasourceUID: "prom", Queries: []map[string]any{{"refId": "A"}}}, Options: map[string]any{"stacking": "normal"},
	}, saveListing{})
	require.ErrorContains(t, err, "need type")
}

// The sets of fixtures.17 with options-args.json (fixtures.18).
func TestGetChartOptionsConformance(t *testing.T) {
	useFixtureChartOptions(t)
	for _, dir := range []string{"options-list", "options-list-advanced", "options-list-unknown"} {
		t.Run(dir, func(t *testing.T) {
			var args json.RawMessage
			var want struct {
				IsError bool
				Content []mcp.TextContent
			}
			require.True(t, readFixtureJSON(t, dir, "options-args.json", &args))
			require.True(t, readFixtureJSON(t, dir, "options-result.json", &want))
			got, err := GetChartOptions.Handler(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Name: "get_chart_options", Arguments: args,
			}})
			require.NoError(t, err)
			assert.Equal(t, want.IsError, got.IsError)
			require.Len(t, got.Content, 1)
			assert.Equal(t, want.Content[0].Text, got.Content[0].(*mcp.TextContent).Text)
			assert.Nil(t, got.StructuredContent, "a call draws no view (tool.43)")
		})
	}
}

// get_chart_options is listed when render_grafana_app lists query_datasource (tool.43).
func TestGetChartOptionsListing(t *testing.T) {
	listed := func(p Policy) bool {
		return slices.ContainsFunc(Resolve(p).Tools, func(tool mcpgrafana.Tool) bool {
			return tool.Tool.Name == GetChartOptions.Tool.Name
		})
	}
	assert.True(t, listed(Policy{Categories: []string{"rendering", "dsquery"}}))
	assert.False(t, listed(Policy{Categories: []string{"dsquery"}}), "no render_grafana_app")
	assert.True(t, listed(Policy{Categories: []string{"rendering", "dsquery"}, ReadOnly: true}), "restricted Prometheus charts use chart options")
	assert.False(t, listed(Policy{Categories: []string{"rendering", "dsquery"}, Deny: []string{"get_chart_options"}}))
}

func TestChartPresetSchema(t *testing.T) {
	var schema struct {
		Properties        map[string]map[string]any
		DependentRequired map[string][]string
	}
	require.NoError(t, json.Unmarshal(QueryDatasource.Tool.InputSchema.(json.RawMessage), &schema))
	preset := schema.Properties["preset"]
	assert.Equal(t, "string", preset["type"])
	assert.EqualValues(t, 1, preset["minLength"])
	assert.NotContains(t, preset, "enum")
	assert.Equal(t, []string{"type"}, schema.DependentRequired["preset"])
}

func TestInvalidChartPresetArguments(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{`"preset":"connected"`, "preset needs type"},
		{`"type":"timeseries","preset":""`, "preset must be a non-empty string"},
		{`"type":"timeseries","preset":null`, "preset must be a non-empty string"},
		{`"type":"timeseries","preset":42`, "preset must be a non-empty string"},
	} {
		result, posted, err := runQueryDatasource(t,
			`{"datasourceUid":"prom","queries":[{"refId":"A"}],`+tc.args+`}`, dsQueryResponse)
		require.NoError(t, err)
		require.True(t, result.IsError)
		assert.Contains(t, result.Content[0].(*mcp.TextContent).Text, tc.want)
		assert.Nil(t, posted)
	}
}

func TestChartWithoutPresets(t *testing.T) {
	useFixtureChartOptions(t)
	result, posted, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","queries":[{"refId":"A"}],"type":"stat","preset":"connected"}`, dsQueryResponse)
	require.NoError(t, err)
	require.True(t, result.IsError)
	assert.Contains(t, result.Content[0].(*mcp.TextContent).Text, "invalid-options: stat does not accept these options: preset is not an option.")
	assert.Nil(t, posted)
}

func TestChartPresetWithoutExplicitOptions(t *testing.T) {
	useFixtureChartOptions(t)
	result, _, err := runQueryDatasource(t,
		`{"datasourceUid":"prom","queries":[{"refId":"A"}],"type":"timeseries","preset":"connected"}`, dsQueryResponse)
	require.NoError(t, err)
	require.False(t, result.IsError)
	panel := result.StructuredContent.(*QueryDatasourceResult).Panel
	assert.EqualValues(t, 4, panel.Options["lineWidth"])
	assert.Equal(t, map[string]any{"defaults": map[string]any{
		"decimals": float64(0), "custom": map[string]any{"spanNulls": true},
	}}, panel.FieldConfig)
}
