//go:build unit

package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An interval variable set to "auto" is stored as "$__auto_interval_<name>".
// Grafana replaces it with an interval computed from the time range, the
// variable's step count and its minimum (MySQL Overview, 7362, does this), so
// the query sent to the datasource must carry that interval, not the placeholder.
func TestRunSinglePanelQuery_AutoIntervalVariable(t *testing.T) {
	tests := []struct {
		name, expr, start, end, want string
		variable                     map[string]interface{}
	}{
		{
			name: "auto_count and auto_min from the dashboard", expr: "rate(q[$interval])",
			start: "2024-01-15T10:00:00Z", end: "2024-01-15T11:00:00Z", want: "rate(q[20s])",
			variable: map[string]interface{}{"auto_count": float64(200), "auto_min": "1s"},
		},
		{
			name: "Grafana's defaults: 30 steps, 10s minimum", expr: "rate(q[$interval])",
			start: "2024-01-15T10:00:00Z", end: "2024-01-15T11:00:00Z", want: "rate(q[2m])",
			variable: map[string]interface{}{},
		},
		{
			name: "the minimum wins on a short range", expr: "rate(q[${interval}])",
			start: "2024-01-15T10:00:00Z", end: "2024-01-15T10:05:00Z", want: "rate(q[10s])",
			variable: map[string]interface{}{"auto_count": float64(200), "auto_min": "10s"},
		},
		{
			name: "a day rounds to an hour", expr: "rate(q[$interval])",
			start: "2024-01-15T00:00:00Z", end: "2024-01-16T00:00:00Z", want: "rate(q[1h])",
			variable: map[string]interface{}{},
		},
		{
			name: "legacy $__auto_interval references", expr: "rate(q[$__auto_interval_interval]) + rate(q[$__auto_interval])",
			start: "2024-01-15T10:00:00Z", end: "2024-01-15T11:00:00Z", want: "rate(q[2m]) + rate(q[2m])",
			variable: map[string]interface{}{},
		},
		{
			name: "auto saved by the scenes UI as $__auto", expr: "rate(q[$interval])",
			start: "2024-01-15T10:00:00Z", end: "2024-01-15T11:00:00Z", want: "rate(q[2m])",
			variable: map[string]interface{}{"current": map[string]interface{}{"text": "$__auto", "value": "$__auto"}},
		},
		{
			name: "a fixed selection is left alone", expr: "rate(q[$interval])",
			start: "2024-01-15T10:00:00Z", end: "2024-01-15T11:00:00Z", want: "rate(q[5m])",
			variable: map[string]interface{}{"current": map[string]interface{}{"text": "5m", "value": "5m"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sentExpr string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/datasources/uid/prom-uid":
					_, _ = io.WriteString(w, `{"uid":"prom-uid","type":"prometheus"}`)
				case "/api/ds/query":
					var payload struct {
						Queries []map[string]interface{} `json:"queries"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
					sentExpr = safeString(payload.Queries[0], "expr")
					_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {}}})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			variable := map[string]interface{}{
				"name": "interval", "type": "interval", "auto": true,
				"query":   "1m,5m,1h",
				"current": map[string]interface{}{"text": "auto", "value": "$__auto_interval_interval"},
			}
			for k, v := range tt.variable {
				variable[k] = v
			}
			db := map[string]interface{}{
				"templating": map[string]interface{}{"list": []interface{}{variable}},
				"panels": []interface{}{map[string]interface{}{
					"id": float64(1), "title": "rate",
					"datasource": map[string]interface{}{"type": "prometheus", "uid": "prom-uid"},
					"targets":    []interface{}{map[string]interface{}{"refId": "A", "expr": tt.expr}},
				}},
			}
			_, err := runSinglePanelQuery(enforceTestCtx(server, false), singlePanelQueryParams{DB: db, PanelID: 1, Start: tt.start, End: tt.end})
			require.NoError(t, err)
			assert.Equal(t, tt.want, sentExpr)
		})
	}
}

// grafanaCalculateInterval matches Grafana's rangeutil.calculateInterval output.
func TestRunSinglePanelQuery_AutoIntervalVariableV2(t *testing.T) {
	// The scenes UI, which v2 dashboards come from, saves auto as "$__auto".
	for _, current := range []string{"$__auto_interval_interval", "$__auto"} {
		t.Run(current, func(t *testing.T) {
			var sentExpr string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/datasources/uid/prometheus-uid":
					_, _ = io.WriteString(w, `{"uid":"prometheus-uid","type":"prometheus"}`)
				case "/api/ds/query":
					var payload struct {
						Queries []map[string]interface{} `json:"queries"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
					sentExpr = safeString(payload.Queries[0], "expr")
					_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"B": {}}})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			spec := map[string]interface{}{
				"elements": map[string]interface{}{
					"panel-7": map[string]interface{}{
						"kind": "Panel",
						"spec": v2PanelWithQuery("prometheus", map[string]interface{}{"expr": "rate(q[$interval])"}),
					},
				},
				"variables": []interface{}{map[string]interface{}{
					"kind": "IntervalVariable",
					"spec": map[string]interface{}{
						"name": "interval", "query": "1m,5m,1h", "auto": true, "auto_count": float64(200), "auto_min": "1s",
						"current": map[string]interface{}{"text": "auto", "value": current},
					},
				}},
			}
			_, err := runSinglePanelQuery(enforceTestCtx(server, false), singlePanelQueryParams{
				DB: spec, IsV2: true, PanelID: 7, Start: "2024-01-15T10:00:00Z", End: "2024-01-15T11:00:00Z",
			})
			require.NoError(t, err)
			assert.Equal(t, "rate(q[20s])", sentExpr)
		})
	}
}

func TestGrafanaCalculateInterval(t *testing.T) {
	assert.Equal(t, "20s", grafanaCalculateInterval(3600e9, 200, "1s"))
	assert.Equal(t, "500ms", grafanaCalculateInterval(60e9, 100, "1ms"))
	assert.Equal(t, "1d", grafanaCalculateInterval(7*24*3600e9, 7, "10s"))
	assert.Equal(t, "1y", grafanaCalculateInterval(10*365*24*3600e9, 2, "10s"))
}

// A panel that names its datasource's type skips the type lookup, but Grafana
// still takes the datasource's timeInterval as the scrape interval: with 1m it
// expands $__interval to 1m and $__rate_interval to 4m over 30 minutes. A panel
// min interval of 30s lowers $__interval but not the scrape; a query Min step of
// 2m replaces the scrape.
func TestRunSinglePanelQuery_DatasourceTimeInterval(t *testing.T) {
	both := "rate(q[$__rate_interval]) + rate(q[$__interval])"
	// The 30s panel interval loses to the executor's 60s minimum step, so
	// $__interval is 1m: a 30s window on a 1m scrape could never hold the
	// two samples rate() needs at 60s steps. $__rate_interval is unaffected.
	for _, tt := range []struct {
		name          string
		panelInterval string
		minStep       string
		expr          string
		want          string
	}{
		{"datasource scrape", "", "", both, "rate(q[4m]) + rate(q[1m])"},
		{"panel interval 30s", "30s", "", both, "rate(q[4m]) + rate(q[1m])"},
		{"min step 2m", "", "2m", "rate(q[$__rate_interval])", "rate(q[8m])"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, runDatasourceTimeIntervalPanel(t, tt.panelInterval, tt.minStep, tt.expr))
		})
	}
}

func runDatasourceTimeIntervalPanel(t *testing.T, panelInterval, minStep, expr string) string {
	var sentExpr string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/prom-uid":
			_, _ = io.WriteString(w, `{"uid":"prom-uid","type":"prometheus","jsonData":{"timeInterval":"1m"}}`)
		case "/api/ds/query":
			var payload struct {
				Queries []map[string]interface{} `json:"queries"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			sentExpr = safeString(payload.Queries[0], "expr")
			_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	db := map[string]interface{}{
		"panels": []interface{}{map[string]interface{}{
			"id": float64(1), "title": "rate", "interval": panelInterval,
			"datasource": map[string]interface{}{"type": "prometheus", "uid": "prom-uid"},
			"targets": []interface{}{map[string]interface{}{
				"refId": "A", "expr": expr, "interval": minStep,
			}},
		}},
	}
	_, err := runSinglePanelQuery(enforceTestCtx(server, false), singlePanelQueryParams{DB: db, PanelID: 1, Start: "2024-01-15T10:00:00Z", End: "2024-01-15T10:30:00Z"})
	require.NoError(t, err)
	return sentExpr
}

// get_dashboard_panel_queries reports the query run_panel_query would send, so an
// auto interval variable resolves there too.
func TestPreparePanelQueries_AutoIntervalVariable(t *testing.T) {
	for _, current := range []string{"$__auto_interval_interval", "$__auto"} {
		t.Run(current, func(t *testing.T) {
			db := map[string]interface{}{
				"templating": map[string]interface{}{"list": []interface{}{map[string]interface{}{
					"name": "interval", "type": "interval", "auto": true, "query": "1m,5m,1h",
					"current": map[string]interface{}{"text": "auto", "value": current},
				}}},
			}
			queries := extractPanelQueries(map[string]interface{}{
				"id": float64(1), "title": "rate",
				"datasource": map[string]interface{}{"type": "prometheus", "uid": "prom-uid"},
				"targets":    []interface{}{map[string]interface{}{"refId": "A", "expr": "rate(q[$interval])"}},
			})
			got, err := preparePanelQueries(db, DashboardPanelQueriesParams{Start: "2024-01-15T10:00:00Z", End: "2024-01-15T11:00:00Z"}, queries, extractDashboardVariables(db))
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, "rate(q[2m])", got[0].ProcessedQuery)
		})
	}
}

// The same holds for the SQL and Elasticsearch data sources, where Grafana takes
// the datasource's timeInterval as the lower limit of $__interval: a Postgres
// datasource with 5m expands it to 5m over one hour, not the SQL default 1m.
func TestRunSinglePanelQuery_DatasourceTimeIntervalLowerLimit(t *testing.T) {
	var lookups int
	var sent map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/pg-uid":
			lookups++
			_, _ = io.WriteString(w, `{"uid":"pg-uid","type":"grafana-postgresql-datasource","jsonData":{"timeInterval":"5m"}}`)
		case "/api/datasources/uid/es-uid":
			lookups++
			_, _ = io.WriteString(w, `{"uid":"es-uid","type":"elasticsearch","jsonData":{"timeInterval":"1m","timeField":"@timestamp"}}`)
		case "/api/ds/query":
			var payload struct {
				Queries []map[string]interface{} `json:"queries"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			sent = payload.Queries[0]
			_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	panel := func(dsType, uid string, target map[string]interface{}) map[string]interface{} {
		target["refId"] = "A"
		return map[string]interface{}{"panels": []interface{}{map[string]interface{}{
			"id": float64(1), "title": "p",
			"datasource": map[string]interface{}{"type": dsType, "uid": uid},
			"targets":    []interface{}{target},
		}}}
	}
	params := singlePanelQueryParams{PanelID: 1, Start: "2024-01-15T10:00:00Z", End: "2024-01-15T11:00:00Z"}

	params.DB = panel("grafana-postgresql-datasource", "pg-uid", map[string]interface{}{
		"format": "time_series", "rawQuery": true,
		"rawSql": "SELECT $__timeGroupAlias(t, $__interval), count(*) FROM m GROUP BY 1",
	})
	_, err := runSinglePanelQuery(enforceTestCtx(server, false), params)
	require.NoError(t, err)
	assert.Contains(t, safeString(sent, "rawSql"), "$__timeGroupAlias(t, 5m)")
	assert.NotContains(t, safeString(sent, "rawSql"), "$__interval")

	params.DB = panel("elasticsearch", "es-uid", map[string]interface{}{
		"query":      "",
		"metrics":    []interface{}{map[string]interface{}{"id": "1", "type": "count"}},
		"bucketAggs": []interface{}{map[string]interface{}{"id": "2", "type": "date_histogram", "field": "@timestamp", "settings": map[string]interface{}{"interval": "auto"}}},
	})
	_, err = runSinglePanelQuery(enforceTestCtx(server, false), params)
	require.NoError(t, err)
	assert.EqualValues(t, 60000, sent["intervalMs"])
	assert.Equal(t, 2, lookups)
}

// The datasource API reports the canonical plugin ID, so a panel that still
// declares the "postgres" alias must keep the datasource's timeInterval, while a
// lookup that returns a different plugin is ignored.
func TestRunSinglePanelQuery_DatasourceTimeIntervalPluginAlias(t *testing.T) {
	for _, tc := range []struct {
		panelType, dsType, want string
	}{
		{"postgres", "postgres", "5m"},
		{"postgres", "grafana-postgresql-datasource", "5m"},
		{"grafana-postgresql-datasource", "postgres", "5m"},
		{"grafana-postgresql-datasource", "grafana-postgresql-datasource", "5m"},
		{"mysql", "grafana-postgresql-datasource", "1m"},
	} {
		t.Run(tc.panelType+"/"+tc.dsType, func(t *testing.T) {
			var sent map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/datasources/uid/sql-uid":
					_, _ = io.WriteString(w, `{"uid":"sql-uid","type":"`+tc.dsType+`","jsonData":{"timeInterval":"5m"}}`)
				case "/api/ds/query":
					var payload struct {
						Queries []map[string]interface{} `json:"queries"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
					sent = payload.Queries[0]
					_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {}}})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			db := map[string]interface{}{"panels": []interface{}{map[string]interface{}{
				"id": float64(1), "title": "p",
				"datasource": map[string]interface{}{"type": tc.panelType, "uid": "sql-uid"},
				"targets": []interface{}{map[string]interface{}{
					"refId": "A", "format": "time_series", "rawQuery": true,
					"rawSql": "SELECT $__timeGroupAlias(t, $__interval), count(*) FROM m GROUP BY 1",
				}},
			}}}
			_, err := runSinglePanelQuery(enforceTestCtx(server, false), singlePanelQueryParams{DB: db, PanelID: 1, Start: "2024-01-15T10:00:00Z", End: "2024-01-15T11:00:00Z"})
			require.NoError(t, err)
			assert.Contains(t, safeString(sent, "rawSql"), "$__timeGroupAlias(t, "+tc.want+")")
		})
	}
}
