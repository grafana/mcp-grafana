//go:build unit

package tools

import (
	"context"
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
