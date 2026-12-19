//go:build unit

package tools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// list_prometheus_metric_names returns histogram names with the _bucket
// suffix, so passing one back must not query <name>_bucket_bucket.
func TestQueryPrometheusHistogramBucketSuffix(t *testing.T) {
	var exprs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/datasources/uid/prom-uid":
			_ = json.NewEncoder(w).Encode(models.DataSource{UID: "prom-uid", Type: "prometheus"})
		case "/api/ds/query":
			var payload struct {
				Queries []struct {
					Expr string `json:"expr"`
				} `json:"queries"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			require.Len(t, payload.Queries, 1)
			exprs = append(exprs, payload.Queries[0].Expr)
			_ = json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{"A": backend.DataResponse{}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	ctx := mcpgrafana.WithGrafanaConfig(mockDatasourcesCtx(server), mcpgrafana.GrafanaConfig{URL: server.URL})
	for _, metric := range []string{"http_request_duration_seconds", "http_request_duration_seconds_bucket"} {
		_, err := queryPrometheusHistogram(ctx, QueryPrometheusHistogramParams{DatasourceUID: "prom-uid", Metric: metric, Percentile: 95})
		require.NoError(t, err, metric)
	}
	want := "histogram_quantile(0.95, sum(rate(http_request_duration_seconds_bucket[5m])) by (le))"
	assert.Equal(t, []string{want, want}, exprs)
}
