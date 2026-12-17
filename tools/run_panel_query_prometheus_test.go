//go:build unit

package tools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunSinglePanelQuery_PrometheusIntervalMacros(t *testing.T) {
	for _, tc := range []struct {
		name       string
		matchers   bool
		guardrail  string
		panelLimit float64
		wantMacros bool
		wantExpr   string
	}{
		{name: "Grafana expands intervals", panelLimit: 15000, wantMacros: true},
		{name: "local expansion for label matchers", panelLimit: 15000, matchers: true},
		{name: "local expansion for guardrail", panelLimit: 15000, guardrail: mcpgrafana.PrometheusGuardrailEnforce},
		{name: "local expansion for a coarser panel interval", panelLimit: 100, wantExpr: `rate(requests_total{job="web"}[5m]) + 300000`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type request struct {
				Queries []struct {
					Expr string `json:"expr"`
				} `json:"queries"`
			}
			requests := make(chan request, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/datasources/uid/prom":
					_, _ = w.Write([]byte(`{"uid":"prom","name":"prom","type":"prometheus","jsonData":{"timeInterval":"15s"}}`))
				case "/api/ds/query":
					var req request
					if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					requests <- req
					_, _ = w.Write([]byte(`{"results":{"A":{"frames":[]}}}`))
				default:
					t.Errorf("unexpected request path %q", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			cfg := mcpgrafana.GrafanaConfig{URL: server.URL, PrometheusGuardrailMode: tc.guardrail}
			if tc.matchers {
				matchers, err := ParseEnforcedMatchers(`cluster="prod"`)
				require.NoError(t, err)
				cfg.PrometheusEnforcedMatchers = matchers
			}
			ctx := mcpgrafana.WithGrafanaConfig(enforceTestCtx(server, false), cfg)
			db := panelWithType("prom", "prometheus")
			panel := safeArray(db, "panels")[0].(map[string]interface{})
			panel["maxDataPoints"] = tc.panelLimit
			target := safeArray(panel, "targets")[0].(map[string]interface{})
			target["expr"] = `rate(requests_total{job="$job"}[$__interval]) + ${__interval_ms}`
			_, err := runSinglePanelQuery(ctx, singlePanelQueryParams{
				DB: db, PanelID: 1, Start: "2026-10-01T00:00:00Z", End: "2026-10-31T00:00:00Z",
				Variables: map[string]string{"job": "web"},
			})
			require.NoError(t, err)
			require.Len(t, requests, 1)
			req := <-requests
			require.Len(t, req.Queries, 1)
			expr := req.Queries[0].Expr
			assert.Contains(t, expr, `job="web"`)
			if tc.wantMacros {
				assert.Equal(t, `rate(requests_total{job="web"}[$__interval]) + ${__interval_ms}`, expr)
			} else if tc.wantExpr != "" {
				assert.Equal(t, tc.wantExpr, expr)
			} else {
				assert.NotContains(t, expr, "__interval")
			}
			if tc.matchers {
				assert.Contains(t, expr, `cluster="prod"`)
			}
		})
	}
}
