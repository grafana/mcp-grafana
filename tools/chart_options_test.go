//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"io/fs"
	"maps"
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
	renderer := vizChartOptions
	vizChartOptions = mustLoadChartOptions(data)
	t.Cleanup(func() { vizChartOptions = renderer })
}

// The chart-options.json in the binary has the options of each chart and of no other (tool.48), and each default
// validates against the schema of its option, so the Source can read each schema.
func TestRendererChartOptions(t *testing.T) {
	assert.ElementsMatch(t, vizChartNames(), slices.Collect(maps.Keys(vizChartOptions)))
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
		DatasourceUID: "prom", Queries: []map[string]any{{"refId": "A"}}, Options: map[string]any{"stacking": "normal"},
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
	assert.False(t, listed(Policy{Categories: []string{"rendering", "dsquery"}, ReadOnly: true}), "no query_datasource")
	assert.False(t, listed(Policy{Categories: []string{"rendering", "dsquery"}, Deny: []string{"get_chart_options"}}))
}
