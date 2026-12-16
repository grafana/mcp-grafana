package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIndexMatchesPattern(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		index   string
		want    bool
	}{
		{name: "empty pattern matches anything", pattern: "", index: "logs-2024.01.01", want: true},
		{name: "exact match", pattern: "logs-*", index: "logs-*", want: true},
		{name: "wildcard matches specific index", pattern: "logs-*", index: "logs-2024.01.01", want: true},
		{name: "wildcard matches sub-pattern", pattern: "logs-*", index: "logs-2024*", want: true},
		{name: "incompatible index rejected", pattern: "logs-*", index: "metrics-2024.01.01", want: false},
		{name: "incompatible pattern rejected", pattern: "logs-*", index: "metrics-*", want: false},
		{name: "specific pattern matches exact", pattern: "logs-2024.01.01", index: "logs-2024.01.01", want: true},
		{name: "specific pattern rejects different index", pattern: "logs-2024.01.01", index: "logs-2024.01.02", want: false},
		{name: "star matches everything", pattern: "*", index: "anything", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := indexMatchesPattern(tt.pattern, tt.index)
			assert.Equal(t, tt.want, got)
		})
	}
}

// openSearchStub serves an OpenSearch datasource: /api/ds/query answers with
// a raw_document frame and the plugin's _msearch resource handler with an
// _msearch response. It records the routes hit and the last _msearch request.
func openSearchStub(t *testing.T) (ctx context.Context, routes *[]string, msearchBody *string, msearchContentType *string) {
	t.Helper()
	routes, msearchBody, msearchContentType = &[]string{}, new(string), new(string)

	doc := json.RawMessage(`{"_id":"1","_index":"logs-1","@timestamp":["2024-06-15T12:00:00Z"],"message":"lucene"}`)
	frames, err := json.Marshal(&backend.QueryDataResponse{Responses: backend.Responses{
		"A": {Frames: data.Frames{data.NewFrame("A", data.NewField("A", nil, []*json.RawMessage{&doc}))}},
	}})
	require.NoError(t, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/ds/query":
			*routes = append(*routes, "ds/query")
			_, _ = w.Write(frames)
		case r.Method == http.MethodPost && r.URL.Path == "/api/datasources/uid/os/resources/_msearch":
			*routes = append(*routes, "resources/_msearch")
			b, _ := io.ReadAll(r.Body)
			*msearchBody, *msearchContentType = string(b), r.Header.Get("Content-Type")
			_, _ = io.WriteString(w, `{"responses":[{"hits":{"hits":[{"_id":"2","_index":"logs-1","_source":{"@timestamp":1718452800000,"message":"dsl"}}]}}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: srv.URL}), routes, msearchBody, msearchContentType
}

func TestOpenSearchBackendQueryDSL(t *testing.T) {
	ctx, routes, msearchBody, msearchContentType := openSearchStub(t)
	b, err := newOpenSearchBackend(ctx, &models.DataSource{
		UID:      "os",
		Type:     openSearchDatasourceType,
		JSONData: map[string]interface{}{"database": "logs-*"},
	})
	require.NoError(t, err)
	start := time.Date(2024, 6, 15, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	const dsl = `{"term":{"level":"error"}}`

	t.Run("lucene stays on /api/ds/query", func(t *testing.T) {
		*routes = nil
		docs, err := b.Search(ctx, "logs-*", "level:error", start, end, 5)
		require.NoError(t, err)
		require.Len(t, docs, 1)
		assert.Equal(t, "lucene", docs[0].Source["message"])
		assert.Equal(t, []string{"ds/query"}, *routes)
	})

	t.Run("query DSL goes through the _msearch resource handler", func(t *testing.T) {
		*routes = nil
		docs, err := b.Search(ctx, "logs-*", dsl, start, end, 5)
		require.NoError(t, err)
		assert.Equal(t, []string{"resources/_msearch"}, *routes)
		assert.Equal(t, "application/x-ndjson", *msearchContentType)

		// The time field holds epoch milliseconds, which become the timestamp.
		require.Len(t, docs, 1)
		assert.Equal(t, "dsl", docs[0].Source["message"])
		assert.Equal(t, "2024-06-15T12:00:00Z", docs[0].Timestamp)

		// NDJSON: the header names the requested index, then the search body.
		lines := strings.Split(strings.TrimSuffix(*msearchBody, "\n"), "\n")
		require.Len(t, lines, 2)
		assert.JSONEq(t, `{"index":"logs-*","ignore_unavailable":true}`, lines[0])
		assert.JSONEq(t, `{
			"size": 5,
			"sort": [{"@timestamp": {"order": "desc", "unmapped_type": "boolean"}}],
			"query": {"bool": {"must": [
				{"range": {"@timestamp": {"gte": 1718409600000, "lte": 1718413200000, "format": "epoch_millis"}}},
				{"term": {"level": "error"}}
			]}}
		}`, lines[1])
	})

	t.Run("query DSL without a time range has no range clause", func(t *testing.T) {
		*routes = nil
		_, err := b.Search(ctx, "logs-*", dsl, time.Time{}, time.Time{}, 5)
		require.NoError(t, err)
		lines := strings.Split(strings.TrimSuffix(*msearchBody, "\n"), "\n")
		require.Len(t, lines, 2)
		assert.JSONEq(t, `{
			"size": 5,
			"sort": [{"@timestamp": {"order": "desc", "unmapped_type": "boolean"}}],
			"query": {"term": {"level": "error"}}
		}`, lines[1])
	})

	t.Run("a list of indices is rejected before any request", func(t *testing.T) {
		*routes = nil
		// indexMatchesPattern accepts the list, as it matches the wildcard.
		require.True(t, indexMatchesPattern("logs-*", "logs-a,other-b"))
		_, err := b.Search(ctx, "logs-a,other-b", dsl, start, end, 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "single index or index pattern")
		assert.Empty(t, *routes)
	})

	t.Run("an index outside the configured pattern is rejected before any request", func(t *testing.T) {
		*routes = nil
		_, err := b.Search(ctx, "metrics-*", dsl, start, end, 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not compatible")
		assert.Empty(t, *routes)
	})
}

func TestOpenSearchBackendQueryDSLError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"responses":[{"error":{"type":"parsing_exception","reason":"unknown query [bogus]"}}]}`)
	}))
	t.Cleanup(srv.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: srv.URL})
	b, err := newOpenSearchBackend(ctx, &models.DataSource{UID: "os", Type: openSearchDatasourceType})
	require.NoError(t, err)

	_, err = b.Search(ctx, "logs-*", `{"bogus":{}}`, time.Time{}, time.Time{}, 5)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "querying OpenSearch")
	assert.Contains(t, err.Error(), "unknown query [bogus]")
}
