//go:build unit

package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func allValueDashboard() map[string]interface{} {
	all := map[string]interface{}{"text": "All", "value": []interface{}{"$__all"}}
	return map[string]interface{}{"templating": map[string]interface{}{"list": []interface{}{
		map[string]interface{}{"name": "ns", "type": "query", "multi": true, "includeAll": true, "allValue": ".+", "current": all},
		map[string]interface{}{"name": "single", "type": "query", "includeAll": true, "allValue": `a\.b|c'd`, "current": map[string]interface{}{"value": "$__all"}},
		map[string]interface{}{"name": "picked", "type": "query", "multi": true, "includeAll": true, "allValue": ".*", "current": map[string]interface{}{"value": []interface{}{"a.b"}}},
		map[string]interface{}{"name": "options", "type": "query", "multi": true, "includeAll": true, "allValue": "", "current": all},
		map[string]interface{}{"name": "stale", "type": "query", "includeAll": false, "allValue": ".*", "current": all},
		map[string]interface{}{"name": "ds", "type": "datasource", "includeAll": true, "allValue": ".*", "current": map[string]interface{}{"value": "$__all"}},
	}}}
}

// Grafana inserts a custom all value as it is, in every format except text.
func TestDashboardInterpolatorCustomAllValue(t *testing.T) {
	in := newDashboardInterpolator(allValueDashboard(), nil)
	assert.Empty(t, in.allSelectionWarning("ns"))
	for _, tt := range []struct{ datasourceType, query, want string }{
		{"prometheus", `up{ns=~"$ns"}`, `up{ns=~".+"}`},
		{"prometheus", `up{ns=~"${ns:regex}",a=~"[[ns:pipe]]"}`, `up{ns=~".+",a=~".+"}`},
		{"prometheus", `up{a=~"$single"}`, `up{a=~"a\.b|c'd"}`},
		{"loki", `{ns=~"$ns"}`, `{ns=~".+"}`},
		{"postgres", `ns ~ $ns AND ${ns:sqlstring}`, `ns ~ .+ AND .+`},
		{elasticsearchDatasourceType, `ns:$ns ${ns:lucene}`, `ns:.+ .+`},
		{clickHouseDatasourceType, `$ns`, `.+`},
		{"prometheus", `${ns:text}`, `All`},
	} {
		assert.Equal(t, tt.want, in.interpolateQuery(tt.query, tt.datasourceType), "%s %s", tt.datasourceType, tt.query)
	}

	assert.Equal(t, `up{a=~"a\\.b"}`, in.interpolateQuery(`up{a=~"$picked"}`, "prometheus"), "a picked value is still escaped")
	assert.Contains(t, in.allSelectionWarning("options"), "set to All", "All without a custom value needs the options")
	assert.Contains(t, in.allSelectionWarning("stale"), "set to All", "a custom all value needs include All")
	literal := newDashboardInterpolator(allValueDashboard(), map[string]string{"stale": ".*"})
	assert.Equal(t, `up{a=~".*"}`, literal.interpolateQuery(`up{a=~"$stale"}`, "prometheus"))
	assert.False(t, literal.all["stale"], "without include All an override is a plain value")
	_, ok := in.firstValue("ds")
	assert.False(t, ok, "an all value is not a datasource UID")

	// $__conditionalAll still sees the selection as All.
	assert.Equal(t, "1=1", in.applyConditionalAll("$__conditionalAll(x IN ($ns), $ns)", clickHouseDatasourceType))
}

// Grafana reads a URL value equal to the custom all value as All.
func TestDashboardInterpolatorCustomAllValueOverride(t *testing.T) {
	for override, want := range map[string]string{"$__all": ".*", ".*": ".*", ".+": `\\.\\+`, "x": "x"} {
		overrides := map[string]string{"picked": override}
		in := newDashboardInterpolator(allValueDashboard(), overrides)
		assert.Empty(t, in.allSelectionWarning("picked"))
		assert.Equal(t, want, in.interpolateQuery("$picked", "prometheus"))
		assert.Equal(t, map[string]string{"picked": override}, overrides, "the caller's overrides are not changed")
	}
}

// Structured and SQL targets are substituted field by field, with the same all
// value as the query expression.
func TestRunPanelQueryCustomAllValueInTarget(t *testing.T) {
	for _, datasourceType := range []string{"cloudwatch", InfinityDatasourceType, Neo4jDatasourceType, "mysql"} {
		t.Run(datasourceType, func(t *testing.T) {
			var target map[string]interface{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var payload struct {
					Queries []map[string]interface{} `json:"queries"`
				}
				if r.URL.Path == "/api/ds/query" && json.NewDecoder(r.Body).Decode(&payload) == nil && len(payload.Queries) > 0 {
					target = payload.Queries[0]
				}
				_, _ = io.WriteString(w, `{"results":{"A":{"status":200,"frames":[]}}}`)
			}))
			defer server.Close()
			ctx := mcpgrafana.WithGrafanaConfig(mockDatasourcesCtx(server), mcpgrafana.GrafanaConfig{URL: server.URL})

			db := allValueDashboard()
			db["panels"] = []interface{}{map[string]interface{}{
				"id": float64(1), "type": "table", "datasource": map[string]interface{}{"uid": "x", "type": datasourceType},
				"targets": []interface{}{map[string]interface{}{
					"refId": "A", "type": "json", "source": "url", "parser": "backend", "url": "http://example.com/${ns:regex}",
					"cypherQuery": "RETURN 1", "rawSql": "SELECT 1", "namespace": "AWS/EC2", "metricName": "CPUUtilization",
					"extra": "${ns:regex} ${ns:sqlstring} ${ns:text} $ns",
				}},
			}}
			_, _ = runSinglePanelQuery(ctx, singlePanelQueryParams{DB: db, PanelID: 1, Start: "now-1h", End: "now"})
			require.NotNil(t, target, "the query reaches Grafana")
			assert.Equal(t, ".+ .+ All .+", target["extra"])
		})
	}
}

func TestTemplatingV1FromV2KeepsAllValue(t *testing.T) {
	db := templatingV1FromV2(map[string]interface{}{"variables": []interface{}{
		map[string]interface{}{"kind": "QueryVariable", "spec": map[string]interface{}{
			"name": "ns", "multi": true, "includeAll": true, "allValue": ".+",
			"current": map[string]interface{}{"text": "All", "value": "$__all"},
		}},
	}})
	assert.Equal(t, `up{ns=~".+"}`, newDashboardInterpolator(db, nil).interpolateQuery(`up{ns=~"$ns"}`, "prometheus"))
}
