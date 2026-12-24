//go:build unit

package tools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The InfluxDB plugin formats variables by the datasource's query language: a
// Flux datasource runs the query through templateSrv.replace with no format, so
// an unformatted multi-value reference falls back to glob ({a,b} for several
// values, the bare value otherwise), InfluxQL uses the (a|b) group and SQL a
// quoted list.
// The plugin's backend also runs the query in the datasource's language, so the
// dialect sent is the one the text was formatted for (wantSent; empty skips).
func TestRunSinglePanelQuery_InfluxDBMultiValueByDialect(t *testing.T) {
	tests := []struct {
		name, version, queryType string
		values                   []interface{}
		want, wantSent           string
	}{
		{name: "flux one value", version: "Flux", values: []interface{}{"a"}, want: `r.host == "a"`},
		{name: "flux two values", version: "Flux", values: []interface{}{"a", "b"}, want: `r.host == "{a,b}"`},
		{name: "flux no value", version: "Flux", values: []interface{}{}, want: `r.host == ""`},
		{name: "influxql two values", version: "InfluxQL", values: []interface{}{"a", "b"}, want: `r.host == "(a|b)"`},
		{name: "sql two values", version: "SQL", values: []interface{}{"a", "O'Brien"}, want: `r.host == "'a', 'O''Brien'"`},
		{name: "sql one value", version: "SQL", values: []interface{}{"a.b"}, want: `r.host == "'a.b'"`},
		{name: "no version defaults to influxql", values: []interface{}{"a"}, want: `r.host == "(a)"`},
		// The plugin reads the datasource's version; the panel's queryType only
		// decides when the datasource doesn't say.
		{name: "datasource version wins", version: "InfluxQL", queryType: "flux", values: []interface{}{"a"}, want: `r.host == "(a)"`, wantSent: "influxql"},
		{name: "flux datasource wins over influxql queryType", version: "Flux", queryType: "influxql", values: []interface{}{"a", "b"}, want: `r.host == "{a,b}"`, wantSent: "flux"},
		{name: "panel queryType without version", queryType: "flux", values: []interface{}{"a"}, want: `r.host == "a"`, wantSent: "flux"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent, sentDialect string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/datasources/uid/influx-uid":
					jsonData := map[string]interface{}{}
					if tt.version != "" {
						jsonData["version"] = tt.version
					}
					_ = json.NewEncoder(w).Encode(map[string]interface{}{"uid": "influx-uid", "type": "influxdb", "jsonData": jsonData})
				case "/api/ds/query":
					var payload struct {
						Queries []map[string]interface{} `json:"queries"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
					sent = safeString(payload.Queries[0], "query")
					sentDialect = safeString(payload.Queries[0], "queryType")
					_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {}}})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			target := map[string]interface{}{"refId": "A", "query": `from(bucket: "b") |> filter(fn: (r) => r.host == "$host")`}
			if tt.queryType != "" {
				target["queryType"] = tt.queryType
			}
			db := map[string]interface{}{
				"templating": map[string]interface{}{"list": []interface{}{map[string]interface{}{
					"name": "host", "type": "custom", "multi": true,
					"current": map[string]interface{}{"text": tt.values, "value": tt.values},
				}}},
				"panels": []interface{}{map[string]interface{}{
					"id": float64(1), "title": "p",
					"datasource": map[string]interface{}{"type": "influxdb", "uid": "influx-uid"},
					"targets":    []interface{}{target},
				}},
			}
			_, _ = runSinglePanelQuery(enforceTestCtx(server, false), singlePanelQueryParams{DB: db, PanelID: 1, Start: "2024-01-15T10:00:00Z", End: "2024-01-15T11:00:00Z"})
			assert.Contains(t, sent, tt.want)
			if tt.wantSent != "" {
				assert.Equal(t, tt.wantSent, sentDialect)
			}
		})
	}
}
