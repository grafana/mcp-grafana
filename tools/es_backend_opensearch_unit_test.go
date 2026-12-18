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

func TestTimeIndexGlob(t *testing.T) {
	tests := map[string]string{
		"[logstash-]YYYY.MM.DD":    "logstash-*",
		"[logs-]YYYY.MM.DD.HH":     "logs-*",
		"[logs-]GGGG.WW":           "logs-*",
		"YYYY.MM.DD[-app]":         "*-app",
		"[logs-]YYYY.MM[-archive]": "logs-*-archive",
		"YYYY.MM.DD":               "*",
		"[logs-":                   "logs-",
	}
	for pattern, want := range tests {
		assert.Equal(t, want, timeIndexGlob(pattern), pattern)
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

	// indexMatchesPattern only checks that the requested index is compatible
	// with the configured one, so it accepts each of these. None of them may
	// reach _msearch, which forwards the index it is given.
	headerIndex := func() string {
		var header struct {
			Index string `json:"index"`
		}
		require.NoError(t, json.Unmarshal([]byte(strings.SplitN(*msearchBody, "\n", 2)[0]), &header))
		return header.Index
	}
	pinned := func(t *testing.T, b *openSearchBackend, configured string, requested ...string) {
		t.Helper()
		for _, index := range requested {
			require.True(t, indexMatchesPattern(configured, index), index)
			*routes = nil
			_, err := b.Search(ctx, index, dsl, start, end, 5)
			require.NoError(t, err, index)
			assert.Equal(t, []string{"resources/_msearch"}, *routes, index)
			assert.Equal(t, configured, headerIndex(), index)
		}
	}

	t.Run("a wildcard pattern is searched whole, whatever the request", func(t *testing.T) {
		pinned(t, b, "logs-*", "logs-2024*", "logs-a,other-b", "logs-*:*", "logs-app:other")
	})

	t.Run("an exact index is not widened", func(t *testing.T) {
		exact, err := newOpenSearchBackend(ctx, &models.DataSource{
			UID: "os", Type: openSearchDatasourceType, JSONData: map[string]interface{}{"database": "payments"},
		})
		require.NoError(t, err)
		pinned(t, exact, "payments", "payments*", "payments-private", "payments?")
	})

	t.Run("a datasource without a configured index is rejected before any request", func(t *testing.T) {
		open, err := newOpenSearchBackend(ctx, &models.DataSource{UID: "os", Type: openSearchDatasourceType})
		require.NoError(t, err)
		*routes = nil
		_, err = open.Search(ctx, "logs-2024*", dsl, start, end, 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no configured index")
		assert.Empty(t, *routes)
	})

	t.Run("a time-based index pattern is rejected before any request", func(t *testing.T) {
		const pattern = "[logstash-]YYYY.MM.DD"
		daily, err := newOpenSearchBackend(ctx, &models.DataSource{
			UID: "os", Type: openSearchDatasourceType, JSONData: map[string]interface{}{"database": pattern, "interval": "Daily"},
		})
		require.NoError(t, err)
		*routes = nil
		_, err = daily.Search(ctx, pattern, dsl, start, end, 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "time-based index pattern")
		assert.Contains(t, err.Error(), "Lucene")
		assert.Empty(t, *routes)

		// Lucene is expanded by the plugin, so it still goes to /api/ds/query.
		for _, index := range []string{pattern, "logstash-*", "logstash-2026.12.17", "logstash-2026.12.*"} {
			*routes = nil
			_, err = daily.Search(ctx, index, "level:error", start, end, 5)
			require.NoError(t, err, index)
			assert.Equal(t, []string{"ds/query"}, *routes, index)
		}

		*routes = nil
		_, err = daily.Search(ctx, "metrics-2026.12.17", "level:error", start, end, 5)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not compatible")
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

// Results of a DSL search hold whole documents, so they may be larger than
// the default response limit, as on /api/ds/query.
func TestOpenSearchBackendQueryDSLLargeResponse(t *testing.T) {
	big := strings.Repeat("a", int(defaultResponseLimitBytes)+1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"responses":[{"hits":{"hits":[{"_id":"1","_index":"logs-1","_source":{"message":"`+big+`"}}]}}]}`)
	}))
	t.Cleanup(srv.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: srv.URL})
	b, err := newOpenSearchBackend(ctx, &models.DataSource{
		UID: "os", Type: openSearchDatasourceType, JSONData: map[string]interface{}{"database": "logs-*"},
	})
	require.NoError(t, err)

	docs, err := b.Search(ctx, "logs-*", `{"match_all":{}}`, time.Time{}, time.Time{}, 5)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	assert.Len(t, docs[0].Source["message"], len(big))

	// The other users of executeMSearch keep the default limit.
	_, err = executeMSearch(ctx, http.DefaultClient, srv.URL, "logs-*", map[string]interface{}{}, defaultTimeField)
	require.ErrorIs(t, err, errResponseBodyTooLarge)
}

func TestOpenSearchBackendQueryDSLError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"responses":[{"error":{"type":"parsing_exception","reason":"unknown query [bogus]"}}]}`)
	}))
	t.Cleanup(srv.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: srv.URL})
	b, err := newOpenSearchBackend(ctx, &models.DataSource{
		UID: "os", Type: openSearchDatasourceType, JSONData: map[string]interface{}{"database": "logs-*"},
	})
	require.NoError(t, err)

	_, err = b.Search(ctx, "logs-*", `{"bogus":{}}`, time.Time{}, time.Time{}, 5)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "querying OpenSearch")
	assert.Contains(t, err.Error(), "unknown query [bogus]")
}
