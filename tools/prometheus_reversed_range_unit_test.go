//go:build unit

package tools

import (
	"net/http"
	"net/http/httptest"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A reversed range used to be clamped to its start, which returned one point
// as if that were the whole answer.
func TestQueryPrometheusRejectsReversedRange(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	ctx := mcpgrafana.WithGrafanaConfig(mockDatasourcesCtx(server), mcpgrafana.GrafanaConfig{URL: server.URL})

	for name, r := range map[string][2]string{
		"relative":        {"now", "now-1h"},
		"absolute":        {"2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z"},
		"default endTime": {"now+1h", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := queryPrometheus(ctx, QueryPrometheusParams{
				DatasourceUID: "prom-uid", Expr: "up", QueryType: "range", StartTime: r[0], EndTime: r[1], StepSeconds: 60,
			})
			require.ErrorContains(t, err, "endTime must not be before startTime")
		})
	}
	assert.Zero(t, requests, "a reversed range must not reach Grafana")

	t.Run("equal bounds are valid", func(t *testing.T) {
		for _, at := range []string{"now", "2026-01-01T00:00:00Z"} {
			_, err := queryPrometheus(ctx, QueryPrometheusParams{
				DatasourceUID: "prom-uid", Expr: "up", QueryType: "range", StartTime: at, EndTime: at, StepSeconds: 60,
			})
			require.Error(t, err, "the test server answers 500")
			assert.NotContains(t, err.Error(), "endTime must not be before startTime")
		}
	})
}
