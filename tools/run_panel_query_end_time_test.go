//go:build unit

package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Grafana rounds a range's end up, so "now-1d/d" to "now-1d/d" (the
// Yesterday preset) and a date-only start and end each cover a whole day.
func TestRunSinglePanelQuery_EndTimeRoundsUp(t *testing.T) {
	tests := []struct {
		name, uid, dsType, expr string
	}{
		{name: "Prometheus", uid: "prom", dsType: "prometheus", expr: `up`},
		{name: "Loki", uid: "loki", dsType: "loki", expr: `{job="api"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var from, to time.Time
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/api/datasources/uid/"+tt.uid:
					_, _ = io.WriteString(w, `{"id":1,"uid":"`+tt.uid+`","type":"`+tt.dsType+`"}`)
				case r.URL.Path == "/api/ds/query": // Prometheus
					var payload struct {
						From string `json:"from"`
						To   string `json:"to"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
					fromMs, err := strconv.ParseInt(payload.From, 10, 64)
					require.NoError(t, err)
					toMs, err := strconv.ParseInt(payload.To, 10, 64)
					require.NoError(t, err)
					from, to = time.UnixMilli(fromMs), time.UnixMilli(toMs)
					_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": {}}})
				case strings.HasSuffix(r.URL.Path, "/api/v1/query_range"): // Loki
					require.NoError(t, r.ParseForm())
					startNs, err := strconv.ParseInt(r.Form.Get("start"), 10, 64)
					require.NoError(t, err)
					endNs, err := strconv.ParseInt(r.Form.Get("end"), 10, 64)
					require.NoError(t, err)
					from, to = time.Unix(0, startNs), time.Unix(0, endNs)
					_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"streams","result":[]}}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			_, err := runSinglePanelQuery(enforceTestCtx(server, false), singlePanelQueryParams{
				DB:      multiValuePanelDashboard(tt.uid, tt.dsType, tt.expr),
				PanelID: 1,
				Start:   "2024-01-15",
				End:     "2024-01-15",
			})
			require.NoError(t, err)
			assert.Equal(t, time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC), from.UTC())
			assert.Equal(t, time.Date(2024, 1, 15, 23, 59, 59, 999e6, time.UTC), to.UTC())
		})
	}
}
