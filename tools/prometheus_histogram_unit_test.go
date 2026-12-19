//go:build unit

package tools

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// list_prometheus_metric_names returns classic histograms with their _bucket
// suffix, so callers pass that name on. It must not become foo_bucket_bucket.
func TestQueryPrometheusHistogramAcceptsBucketSuffix(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/ds/query" {
			_, _ = io.WriteString(w, `{"results":{"A":{"frames":[]}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"uid":"prom-uid","type":"prometheus","name":"Prometheus"}`)
	}))
	defer server.Close()
	ctx := mcpgrafana.WithGrafanaConfig(mockDatasourcesCtx(server), mcpgrafana.GrafanaConfig{URL: server.URL})

	for _, metric := range []string{"http_duration", "http_duration_bucket"} {
		for labels, want := range map[string]string{
			"":          `histogram_quantile(0.95, sum(rate(http_duration_bucket[5m])) by (le))`,
			`job="api"`: `histogram_quantile(0.95, sum(rate(http_duration_bucket{job="api"}[5m])) by (le))`,
		} {
			t.Run(metric+"{"+labels+"}", func(t *testing.T) {
				res, err := queryPrometheusHistogram(ctx, QueryPrometheusHistogramParams{
					DatasourceUID: "prom-uid", Metric: metric, Percentile: 95, Labels: labels,
				})
				require.NoError(t, err)
				assert.Equal(t, want, res.Query)
			})
		}
	}
}
