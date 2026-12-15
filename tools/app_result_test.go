//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrometheusAppRejectsOversizedResult(t *testing.T) {
	payload := strings.Repeat("x", maxMetricsViewBytes)
	frame := data.NewFrame("up",
		data.NewField("Time", nil, []time.Time{time.Unix(1700000000, 0)}),
		data.NewField("Value", data.Labels{"payload": payload}, []float64{1}),
	)
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/metrics-app":
			_, _ = w.Write([]byte(`{"uid":"metrics-app","type":"prometheus"}`))
		case "/api/ds/query":
			require.NoError(t, json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{
				"A": backend.DataResponse{Frames: data.Frames{frame}},
			}}))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(grafana.Close)
	ctx := mcpgrafana.WithGrafanaConfig(mockDatasourcesCtx(grafana), mcpgrafana.GrafanaConfig{URL: grafana.URL})
	c := appSession(t, ctx, QueryPrometheus)
	query := assertAppRejectsMissingView(t, c, "query_prometheus", QueryPrometheusParams{
		DatasourceUID: "metrics-app", Expr: "up", QueryType: "instant", EndTime: "2023-11-14T22:13:20Z",
	})
	text := query.Content[0].(*mcp.TextContent).Text
	assert.Greater(t, len(text), maxMetricsViewBytes)
	assert.Contains(t, text, payload)
}

func TestTraceAppRejectsUnavailableView(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
		partial bool
	}{
		{name: "oversized", payload: strings.Repeat("x", maxTraceResultBytes)},
		{name: "partial", payload: "stack", partial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := testTraceFrame(testTraceData(tc.payload))
			if tc.partial {
				frame.Meta.Custom = map[string]any{"partial": true, "message": "trace exceeded max bytes"}
			}
			grafana, cleanup := tempoTestServer(t, func(w http.ResponseWriter, _ *http.Request) {
				require.NoError(t, json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{
					"A": backend.DataResponse{Frames: data.Frames{frame}},
				}}))
			})
			t.Cleanup(cleanup)
			ctx := traceTestContext(t, mcpgrafana.GrafanaConfig{URL: grafana.URL})
			c := appSession(t, ctx, GetTempoTraceTool)
			query := assertAppRejectsMissingView(t, c, "get_tempo_trace", GetTempoTraceParams{
				DatasourceUID: "test-tempo", TraceID: testTraceID,
			})
			text := query.Content[0].(*mcp.TextContent).Text
			assert.Contains(t, text, tc.payload)
			if !tc.partial {
				assert.Greater(t, len(text), maxTraceResultBytes)
			}
		})
	}
}

func assertAppRejectsMissingView(t *testing.T, c *mcp.ClientSession, source string, args any) *mcp.CallToolResult {
	t.Helper()
	query, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: source, Arguments: args})
	require.NoError(t, err)
	require.False(t, query.IsError)
	require.Nil(t, query.StructuredContent)
	require.Len(t, query.Content, 1)
	view, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "render_grafana_app", Arguments: map[string]any{
		"toolName": source, "arguments": args,
	}})
	require.NoError(t, err)
	require.True(t, view.IsError)
	assert.Nil(t, view.StructuredContent)
	require.Len(t, view.Content, 1)
	assert.Equal(t, fmt.Sprintf("result too large or unsupported for the interactive view; use %s directly", source), view.Content[0].(*mcp.TextContent).Text)
	return query
}

func TestAppPreservesSourceResult(t *testing.T) {
	result, err := newMetricsAppResult(&QueryPrometheusResult{Data: model.Vector{}})
	require.NoError(t, err)
	original := *result
	source := QueryPrometheus
	source.Handler = func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return result, nil
	}
	c := appSession(t, t.Context(), source)
	view, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "render_grafana_app", Arguments: map[string]any{
		"toolName": source.Tool.Name, "arguments": QueryPrometheusParams{DatasourceUID: "metrics-app", Expr: "up"},
	}})
	require.NoError(t, err)
	require.False(t, view.IsError)
	assert.Equal(t, original, *result)
	assert.NotEqual(t, original.Content[0].(*mcp.TextContent).Text, view.Content[0].(*mcp.TextContent).Text)
}

type notedContent struct {
	Notes []string `json:"-"`
}

func (c notedContent) AppNotes() []string { return c.Notes }

func TestAppAppendsSourceNotes(t *testing.T) {
	long := strings.Repeat("x", maxAppNoteChars+10)
	notes := []string{"Query B failed:\n  bad_data", "", long, " ", "3", "4", "5", "6", "7"}
	source := mcpgrafana.MustTool("noted_source", "Test source.",
		func(context.Context, struct{}) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "{}"}},
				StructuredContent: notedContent{Notes: notes},
			}, nil
		})
	c := appSession(t, t.Context(), source)

	view, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "render_grafana_app", Arguments: map[string]any{
		"toolName": "noted_source", "arguments": map[string]any{},
	}})
	require.NoError(t, err)
	require.False(t, view.IsError)
	require.Len(t, view.Content, 1)
	want := []string{
		"Sent the noted_source result to the Grafana App. The view draws after this result.",
		"Query B failed: bad_data",
		strings.Repeat("x", maxAppNoteChars-1) + "…",
		"3", "4", "5",
		"… 2 more not shown",
	}
	assert.Equal(t, strings.Join(want, "\n"), view.Content[0].(*mcp.TextContent).Text)
}

func TestAppRefusesClientWithoutApps(t *testing.T) {
	ran := false
	source := mcpgrafana.MustTool("counted_source", "Test source.",
		func(context.Context, struct{}) (*mcp.CallToolResult, error) {
			ran = true
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "{}"}}, StructuredContent: struct{}{}}, nil
		})
	c := clientSession(t, t.Context(), &mcp.ClientCapabilities{}, source)

	view, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "render_grafana_app", Arguments: map[string]any{
		"toolName": "counted_source", "arguments": map[string]any{},
	}})
	require.NoError(t, err)
	assert.True(t, view.IsError)
	assert.Nil(t, view.StructuredContent)
	assert.Contains(t, view.Content[0].(*mcp.TextContent).Text, "does not display MCP Apps")
	assert.False(t, ran, "the source must not run")
}

func TestAppKeepsViewWhenCapabilitiesAreUnknown(t *testing.T) {
	// A stateless request of an older protocol has no client capabilities.
	want := &mcp.CallToolResult{}
	handler := requireAppHost(func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return want, nil
	})
	got, err := handler(t.Context(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "render_grafana_app"}})
	require.NoError(t, err)
	assert.Same(t, want, got)
}

// The tool list has query_datasource by name only (Grafana Beyond). A call with no arguments gives its schema.
func TestAppGivesQueryDatasourceSchemaOnRequest(t *testing.T) {
	c := appSession(t, t.Context(), QueryPrometheus, QueryDatasource)
	listed, err := c.ListTools(t.Context(), nil)
	require.NoError(t, err)
	i := slices.IndexFunc(listed.Tools, func(tool *mcp.Tool) bool { return tool.Name == "render_grafana_app" })
	require.GreaterOrEqual(t, i, 0)
	schema, err := json.Marshal(listed.Tools[i].InputSchema)
	require.NoError(t, err)
	assert.Contains(t, string(schema), `"query_datasource"`)
	assert.Contains(t, string(schema), grafanaBeyondHint)
	// The description starts with the name that users ask for, only when query_datasource is a source (#1853).
	assert.True(t, strings.HasPrefix(listed.Tools[i].Description, grafanaBeyondLead))
	assert.NotContains(t, newAppTool(QueryPrometheus).Tool.Description, "Grafana Beyond")
	assert.NotContains(t, string(schema), "/api/ds/query", "the schema of query_datasource is not in the tool list")

	view, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "render_grafana_app", Arguments: map[string]any{
		"toolName": "query_datasource", "arguments": map[string]any{},
	}})
	require.NoError(t, err)
	require.True(t, view.IsError)
	require.Len(t, view.Content, 1)
	text := view.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, text, string(QueryDatasource.Tool.InputSchema.(json.RawMessage)))
	assert.Contains(t, text, QueryDatasource.Tool.Description)
	// The App finds the schema answer by this text (SCHEMA_ANSWER in ui/mcp-apps/app/appHostState.ts).
	assert.Contains(t, text, "Schema of arguments:")

	// A call that has some arguments gets the short error of the source, not the schema.
	partial, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "render_grafana_app", Arguments: map[string]any{
		"toolName": "query_datasource", "arguments": map[string]any{"queries": []any{}},
	}})
	require.NoError(t, err)
	require.True(t, partial.IsError)
	assert.Equal(t, "datasourceUid is required", partial.Content[0].(*mcp.TextContent).Text)
}
