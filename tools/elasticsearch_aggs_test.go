package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// aggsStubGrafana serves a Grafana with one datasource "ds" of the given type
// and jsonData, whose _msearch resource handler answers with response. Any
// other route fails the call. It returns the last _msearch request body.
func aggsStubGrafana(t *testing.T, dsType, jsonData, response string) (context.Context, *string) {
	t.Helper()
	request := new(string)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/ds":
			_, _ = io.WriteString(w, `{"uid":"ds","type":"`+dsType+`","jsonData":`+jsonData+`}`)
		case "/api/plugins/elasticsearch/settings":
			_, _ = io.WriteString(w, `{"info":{"version":"12.9.3"}}`)
		case "/api/datasources/uid/ds/resources/_msearch":
			b, _ := io.ReadAll(r.Body)
			*request = string(b)
			_, _ = io.WriteString(w, `{"responses":[`+response+`]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: srv.URL, APIKey: "test"})
	return mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, srv.URL, "test", nil)), request
}

func callQueryElasticsearch(t *testing.T, ctx context.Context, arguments string) (text string, isError bool) {
	t.Helper()
	result, err := QueryElasticsearch.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: "query_elasticsearch", Arguments: json.RawMessage(arguments),
	}})
	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	return result.Content[0].(*mcp.TextContent).Text, result.IsError
}

func TestQueryElasticsearchAggs(t *testing.T) {
	const (
		aggregations = `{"by_level":{"buckets":[{"key":"error","doc_count":9007199254740993}]}}`
		okShards     = `"_shards":{"total":2,"successful":2,"failed":0}`
		args         = `{"datasourceUid":"ds","index":"logs-*","query":"level:error","aggs":{"by_level":{"terms":{"field":"level","size":5}}}`
	)
	datasources := []struct{ name, dsType, jsonData string }{
		{"elasticsearch", elasticsearchDatasourceType, `{"index":"logs-*"}`},
		{"opensearch", openSearchDatasourceType, `{"database":"logs-*"}`},
	}

	for _, ds := range datasources {
		t.Run(ds.name, func(t *testing.T) {
			t.Run("returns the raw aggregations and no documents by default", func(t *testing.T) {
				ctx, request := aggsStubGrafana(t, ds.dsType, ds.jsonData, `{`+okShards+`,"hits":{"hits":[]},"aggregations":`+aggregations+`}`)
				text, isError := callQueryElasticsearch(t, ctx, args+`,"startTime":"2024-06-15T00:00:00Z","endTime":"2024-06-15T01:00:00Z"}`)
				require.False(t, isError, text)
				// Compared as text, since the count doesn't fit a float64.
				assert.Equal(t, `{"aggregations":`+aggregations+`}`, text)

				lines := strings.Split(strings.TrimSuffix(*request, "\n"), "\n")
				require.Len(t, lines, 2)
				assert.JSONEq(t, `{"index":"logs-*","ignore_unavailable":true}`, lines[0])
				assert.JSONEq(t, `{
					"size": 0,
					"sort": [{"@timestamp": {"order": "desc", "unmapped_type": "boolean"}}],
					"query": {"bool": {"must": [
						{"range": {"@timestamp": {"gte": 1718409600000, "lte": 1718413200000, "format": "epoch_millis"}}},
						{"query_string": {"query": "level:error"}}
					]}},
					"aggs": {"by_level": {"terms": {"field": "level", "size": 5}}}
				}`, lines[1])
			})

			t.Run("limit adds formatted documents", func(t *testing.T) {
				ctx, request := aggsStubGrafana(t, ds.dsType, ds.jsonData, `{`+okShards+`,"hits":{"hits":[
					{"_id":"1","_index":"logs-1","_source":{"@timestamp":[1718452800000],"message":"boom","host":"a"}}
				]},"aggregations":`+aggregations+`}`)
				text, isError := callQueryElasticsearch(t, ctx, args+`,"limit":3,"format":"compact"}`)
				require.False(t, isError, text)
				assert.JSONEq(t, `{"aggregations":`+aggregations+`,"documents":[{"timestamp":"2024-06-15T12:00:00Z","_source":{"message":"boom"}}]}`, text)
				assert.Contains(t, *request, `"size":3,`)
			})

			t.Run("incomplete results carry warnings", func(t *testing.T) {
				for _, tc := range []struct{ response, warning string }{
					{`{"_shards":{"total":5,"successful":3,"failed":2},"aggregations":{}}`, "2 of 5 shards failed"},
					{`{` + okShards + `,"timed_out":true,"aggregations":{}}`, "timed out"},
					{`{"_shards":{"total":0,"successful":0,"failed":0}}`, "no index matched"},
				} {
					ctx, _ := aggsStubGrafana(t, ds.dsType, ds.jsonData, tc.response)
					text, isError := callQueryElasticsearch(t, ctx, args+`}`)
					require.False(t, isError, text)
					var result ElasticsearchAggregationResult
					require.NoError(t, json.Unmarshal([]byte(text), &result))
					require.Len(t, result.Warnings, 1)
					assert.Contains(t, result.Warnings[0], tc.warning)
				}
			})

			t.Run("search errors are returned", func(t *testing.T) {
				ctx, _ := aggsStubGrafana(t, ds.dsType, ds.jsonData, `{"error":{"reason":"Fielddata is disabled on [message]"},"status":400}`)
				text, isError := callQueryElasticsearch(t, ctx, args+`}`)
				assert.True(t, isError)
				assert.Contains(t, text, "Fielddata is disabled on [message]")
			})
		})
	}
}

func TestOpenSearchAggsStayOnConfiguredIndex(t *testing.T) {
	call := func(t *testing.T, jsonData, index string) (text string, isError bool, request string) {
		t.Helper()
		ctx, body := aggsStubGrafana(t, openSearchDatasourceType, jsonData, `{"aggregations":{}}`)
		text, isError = callQueryElasticsearch(t, ctx, `{"datasourceUid":"ds","index":"`+index+`","query":"*","aggs":{"n":{"value_count":{"field":"level"}}}}`)
		return text, isError, *body
	}

	t.Run("a list of indices searches only the configured one", func(t *testing.T) {
		text, isError, request := call(t, `{"database":"logs-*"}`, "logs-a,other-b")
		require.False(t, isError, text)
		assert.Contains(t, request, `"index":"logs-*"`)
		assert.NotContains(t, request, "other-b")
	})

	for _, tc := range []struct{ name, jsonData, index, message string }{
		{"incompatible index", `{"database":"logs-*"}`, "metrics-*", "not compatible"},
		{"no configured index", `{}`, "logs-*", "aggregations are not supported for a datasource with no configured index"},
		{"time-based index pattern", `{"database":"[logs-]YYYY.MM.DD","interval":"Daily"}`, "logs-*", "aggregations are not supported for a datasource with a time-based index pattern"},
	} {
		t.Run(tc.name+" is rejected before any request", func(t *testing.T) {
			text, isError, request := call(t, tc.jsonData, tc.index)
			assert.True(t, isError)
			assert.Contains(t, text, tc.message)
			assert.Empty(t, request)
		})
	}
}
