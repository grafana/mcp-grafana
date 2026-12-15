//go:build unit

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
	"github.com/stretchr/testify/require"
)

func TestPrometheusResultGuidance(t *testing.T) {
	results, _, err := decodeDSResults([]byte(`{"results":{"A":{"frames":[{"data":{"values":[[0]]}}]},"B":{"frames":[]},"C":{"error":"parse error"}}}`))
	require.NoError(t, err)
	queries := []map[string]any{{"refId": "A", "expr": "up"}, {"refId": "B", "expr": "up offset 1h"}, {"refId": "C", "expr": "up"}}
	now := time.Now()
	suggestions := emptyResultSuggestions(context.Background(), &models.DataSource{UID: "prom", Type: "grafana-amazonprometheus-datasource"}, queries, results, now.Add(-time.Hour), now, saveListing{})
	require.Len(t, suggestions, 1)
	require.Contains(t, suggestions["B"][0], "shifted")
}

func TestEmptyQueryNotesUsesFirstSuggestion(t *testing.T) {
	results := map[string]vizResult{"A": {}, "B": {}}
	suggestions := map[string][]string{"A": {"First action.", "Second action."}}
	notes := emptyQueryNotes(results, saveListing{querySchema: true}, suggestions)
	require.Len(t, notes, 2)
	require.Equal(t, "Query A: First action.", notes[0])
	require.Contains(t, notes[1], "get_query_schema")
	require.Equal(t, notes[:1], emptyQueryNotes(results, saveListing{}, suggestions))
}

func TestLongDiagnosticNote(t *testing.T) {
	action := "Check label names: " + strings.Repeat("long_label_name, ", 20)
	result := &QueryDatasourceResult{Suggestions: map[string][]string{"A": {action}}}
	result.notes = emptyQueryNotes(map[string]vizResult{"A": {}}, saveListing{}, result.Suggestions)
	require.Contains(t, appText("query_datasource", result, nil), "Query A returned no rows. See suggestions for the full diagnostic.")
	require.Equal(t, action, result.Suggestions["A"][0])
}

func TestPrometheusSchemaExamplesPrepareUnchanged(t *testing.T) {
	var queries []map[string]any
	for _, line := range strings.Split(prometheusNotes, "\n") {
		if example, ok := strings.CutPrefix(line, "Example: "); ok {
			var target map[string]any
			require.NoError(t, json.Unmarshal([]byte(example), &target))
			queries = append(queries, target)
		}
	}
	require.Len(t, queries, 2)
	now := time.Now()
	_, err := prepareDSQueries("prom", queries, now.Add(-time.Hour), now)
	require.NoError(t, err)
}

func TestEmptyResultSuggestionsCapsBatch(t *testing.T) {
	results := map[string]vizResult{}
	var queries []map[string]any
	for _, ref := range []string{"A", "B", "C", "D", "E"} {
		results[ref] = vizResult{}
		queries = append(queries, map[string]any{"refId": ref, "expr": "up offset 1h"})
	}
	now := time.Now()
	suggestions := emptyResultSuggestions(context.Background(), &models.DataSource{UID: "prom", Type: "prometheus"}, queries, results, now.Add(-time.Hour), now, saveListing{})
	require.Len(t, suggestions, 3)
	require.Len(t, suggestions["C"], 2)
}

func TestEmptyGuidanceSlowMetadataStillReturnsFrames(t *testing.T) {
	cancelled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/prom":
			io.WriteString(w, `{"uid":"prom","type":"prometheus","name":"Prometheus"}`)
		case "/api/ds/query":
			io.WriteString(w, `{"results":{"A":{"frames":[]},"B":{"frames":[]}}}`)
		default:
			if strings.Contains(r.URL.Path, "/label/") {
				<-r.Context().Done()
				close(cancelled)
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	start := time.Now()
	result, err := queryDatasourceWith(mockDatasourcesCtx(server), QueryDatasourceParams{datasourceValuesParams: datasourceValuesParams{DatasourceUID: "prom", Queries: []map[string]any{{"refId": "A", "expr": "up offset 1h"}, {"refId": "B", "expr": "up"}}}}, saveListing{})
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.Less(t, time.Since(start), 2*time.Second)
	got := result.StructuredContent.(*QueryDatasourceResult)
	require.Contains(t, got.Suggestions, "A")
	require.JSONEq(t, `{"A":{"frames":[]},"B":{"frames":[]}}`, string(got.Data.Results))
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("metadata request was not cancelled")
	}
}

func TestEmptyGuidanceNamesOnlyListedTools(t *testing.T) {
	server, _ := promCauseServer(t, map[string][]string{"up": {"job"}})
	for _, listed := range []saveListing{{}, {metricNames: true}, {labelValues: true}, {metricNames: true, labelValues: true}} {
		queries := []map[string]any{
			{"refId": "A", "expr": "unknown_metric"},
			{"refId": "B", "expr": "up"},
		}
		got := emptyResultSuggestions(mockDatasourcesCtx(server), &models.DataSource{UID: "prom", Type: "prometheus"}, queries, map[string]vizResult{"A": {}, "B": {}}, causeEnd.Add(-time.Hour), causeEnd, listed)
		require.Len(t, got["A"], 2)
		require.Len(t, got["B"], 2)
		require.Equal(t, listed.metricNames, strings.Contains(got["A"][1], "list_prometheus_metric_names"))
		require.Equal(t, listed.labelValues, strings.Contains(got["B"][1], "list_prometheus_label_values"))
	}
}
