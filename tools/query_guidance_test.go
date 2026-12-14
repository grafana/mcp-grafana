//go:build unit

package tools

import (
	"context"
	"encoding/json"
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
	suggestions := emptyResultSuggestions(context.Background(), &models.DataSource{UID: "prom", Type: "grafana-amazonprometheus-datasource"}, queries, results, now.Add(-time.Hour), now)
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
	require.Contains(t, appText("query_datasource", result), "Query A returned no rows. See suggestions for the full diagnostic.")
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
	suggestions := emptyResultSuggestions(context.Background(), &models.DataSource{UID: "prom", Type: "prometheus"}, queries, results, now.Add(-time.Hour), now)
	require.Len(t, suggestions, 3)
	require.Len(t, suggestions["C"], 2)
}
