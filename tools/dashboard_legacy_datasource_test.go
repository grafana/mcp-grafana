//go:build unit

package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Dashboards saved before schema version 33 reference a datasource by name, or
// through a datasource variable, as a plain string. Inspection has to report
// that reference like run_panel_query reads it, not as an empty datasource.
func TestExtractPanelQueries_LegacyDatasourceReferences(t *testing.T) {
	target := func(extra map[string]interface{}) map[string]interface{} {
		t := map[string]interface{}{"refId": "A", "expr": "up"}
		for k, v := range extra {
			t[k] = v
		}
		return t
	}

	tests := []struct {
		name  string
		panel map[string]interface{}
		want  datasourceInfo
	}{
		{
			name: "panel datasource name",
			panel: map[string]interface{}{
				"datasource": "Prometheus",
				"targets":    []interface{}{target(nil)},
			},
			want: datasourceInfo{UID: "Prometheus"},
		},
		{
			name: "panel datasource variable",
			panel: map[string]interface{}{
				"datasource": "$ds",
				"targets":    []interface{}{target(nil)},
			},
			want: datasourceInfo{UID: "$ds"},
		},
		{
			name: "target datasource name",
			panel: map[string]interface{}{
				"targets": []interface{}{target(map[string]interface{}{"datasource": "Loki"})},
			},
			want: datasourceInfo{UID: "Loki"},
		},
		{
			name: "target name overrides a panel object reference",
			panel: map[string]interface{}{
				"datasource": map[string]interface{}{"uid": "prom", "type": "prometheus"},
				"targets":    []interface{}{target(map[string]interface{}{"datasource": "Loki"})},
			},
			want: datasourceInfo{UID: "Loki"},
		},
		{
			name: "mixed panel keeps the target reference",
			panel: map[string]interface{}{
				"datasource": "-- Mixed --",
				"targets":    []interface{}{target(map[string]interface{}{"datasource": "Loki"})},
			},
			want: datasourceInfo{UID: "Loki"},
		},
		{
			name: "null datasource stays empty",
			panel: map[string]interface{}{
				"datasource": nil,
				"targets":    []interface{}{target(nil)},
			},
			want: datasourceInfo{},
		},
		{
			name: "object reference is unchanged",
			panel: map[string]interface{}{
				"datasource": map[string]interface{}{"uid": "prom", "type": "prometheus"},
				"targets":    []interface{}{target(nil)},
			},
			want: datasourceInfo{UID: "prom", Type: "prometheus"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queries := extractPanelQueries(tt.panel)
			require.Len(t, queries, 1)
			assert.Equal(t, tt.want, queries[0].Datasource)
		})
	}
}

// A panel on `$ds` needs a value for ds before it can run, so inspection must
// list it among the required variables.
func TestGetPanelQueries_LegacyDatasourceVariableIsRequired(t *testing.T) {
	db := map[string]interface{}{
		"templating": map[string]interface{}{"list": []interface{}{
			map[string]interface{}{"name": "ds", "type": "datasource", "query": "prometheus"},
		}},
	}
	panel := map[string]interface{}{
		"datasource": "$ds",
		"targets":    []interface{}{map[string]interface{}{"refId": "A", "expr": "up"}},
	}
	queries, err := preparePanelQueries(db, DashboardPanelQueriesParams{Variables: map[string]string{}}, extractPanelQueries(panel), extractDashboardVariables(db))
	require.NoError(t, err)
	require.Len(t, queries, 1)
	require.Len(t, queries[0].RequiredVariables, 1)
	assert.Equal(t, "ds", queries[0].RequiredVariables[0].Name)
}
