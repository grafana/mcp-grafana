//go:build unit

package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func allValueDashboard() map[string]interface{} {
	all := map[string]interface{}{"text": "All", "value": []interface{}{"$__all"}}
	return map[string]interface{}{"templating": map[string]interface{}{"list": []interface{}{
		map[string]interface{}{"name": "ns", "type": "query", "multi": true, "includeAll": true, "allValue": ".+", "current": all},
		map[string]interface{}{"name": "single", "type": "query", "includeAll": true, "allValue": `a\.b|c'd`, "current": map[string]interface{}{"value": "$__all"}},
		map[string]interface{}{"name": "picked", "type": "query", "multi": true, "includeAll": true, "allValue": ".*", "current": map[string]interface{}{"value": []interface{}{"a.b"}}},
		map[string]interface{}{"name": "options", "type": "query", "multi": true, "includeAll": true, "allValue": "", "current": all},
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

func TestTemplatingV1FromV2KeepsAllValue(t *testing.T) {
	db := templatingV1FromV2(map[string]interface{}{"variables": []interface{}{
		map[string]interface{}{"kind": "QueryVariable", "spec": map[string]interface{}{
			"name": "ns", "multi": true, "includeAll": true, "allValue": ".+",
			"current": map[string]interface{}{"text": "All", "value": "$__all"},
		}},
	}})
	assert.Equal(t, `up{ns=~".+"}`, newDashboardInterpolator(db, nil).interpolateQuery(`up{ns=~"$ns"}`, "prometheus"))
}
