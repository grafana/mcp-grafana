//go:build unit

package tools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/go-openapi/strfmt"
	"github.com/grafana/grafana-openapi-client-go/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// singleDatasourceServer serves one datasource of dsType and records the
// requests that reach it.
func singleDatasourceServer(t *testing.T, uid, dsType string, handle http.HandlerFunc) *httptest.Server {
	t.Helper()
	ds := map[string]any{"uid": uid, "name": uid, "type": dsType, "id": 1}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/datasources", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{ds})
	})
	mux.HandleFunc("/api/datasources/uid/"+uid, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ds)
	})
	mux.HandleFunc("/", handle)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func callTool(t *testing.T, serverURL string, tool mcpgrafana.Tool, args string) *mcp.CallToolResult {
	t.Helper()
	u, err := url.Parse(serverURL)
	require.NoError(t, err)
	cfg := client.DefaultTransportConfig()
	cfg.Host = u.Host
	cfg.Schemes = []string{"http"}
	cfg.APIKey = "test"
	ctx := mcpgrafana.WithGrafanaClient(
		mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: serverURL, APIKey: "test"}),
		&mcpgrafana.GrafanaClient{GrafanaHTTPAPI: client.NewHTTPClientWithConfig(strfmt.Default, cfg), Version: "13.2.0"},
	)
	result, err := tool.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: tool.Tool.Name, Arguments: json.RawMessage(args)}})
	require.NoError(t, err)
	require.NotNil(t, result)
	return result
}

// A model that has not seen the schema sends metricName for matches, as a bare
// metric name rather than a list, and no datasourceUid.
func TestListPrometheusLabelValuesGuessedArguments(t *testing.T) {
	var match []string
	ts := singleDatasourceServer(t, "mimir", "prometheus", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		match = r.Form["match[]"]
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":["checkout"]}`))
	})

	result := callTool(t, ts.URL, ListPrometheusLabelValues, `{"labelName":"service_name","metricName":"traces_spanmetrics_calls_total"}`)
	require.False(t, result.IsError, "%v", result.Content)
	assert.Equal(t, `["checkout"]`, result.Content[0].(*mcp.TextContent).Text)
	assert.Equal(t, []string{`{__name__="traces_spanmetrics_calls_total"}`}, match)
}

func TestListLokiLabelNamesDefaultWindowNote(t *testing.T) {
	ts := singleDatasourceServer(t, "loki", "loki", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
	})

	result := callTool(t, ts.URL, ListLokiLabelNames, `{}`)
	require.False(t, result.IsError, "%v", result.Content)
	require.Len(t, result.Content, 2)
	assert.Equal(t, `[]`, result.Content[0].(*mcp.TextContent).Text)
	assert.Contains(t, result.Content[1].(*mcp.TextContent).Text, "Pass startRfc3339")

	result = callTool(t, ts.URL, ListLokiLabelNames, `{"startRfc3339":"now-7d"}`)
	require.False(t, result.IsError)
	assert.Len(t, result.Content, 1, "an explicit range gets no note")
}
