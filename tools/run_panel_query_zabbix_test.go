//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// zabbixDSQueryServer answers /api/ds/query with one frame and captures the request.
func zabbixDSQueryServer(t *testing.T, payload *map[string]interface{}, calls *int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		assert.Equal(t, "/api/ds/query", r.URL.Path)
		assert.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, json.NewDecoder(r.Body).Decode(payload))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":{"A":{"status":200,"frames":[{"schema":{"refId":"A","name":"CPU idle","fields":[{"name":"time","type":"time","typeInfo":{"frame":"time.Time"}},{"name":"value","type":"number","typeInfo":{"frame":"float64"}}]},"data":{"values":[[1705312800000],[97.5]]}}]}}}`))
	}))
}

func zabbixPanel(target map[string]interface{}) map[string]interface{} {
	target["refId"] = "A"
	return map[string]interface{}{
		"id":         float64(7),
		"title":      "CPU",
		"datasource": map[string]interface{}{"uid": "zbx", "type": ZabbixDatasourceType},
		"targets":    []interface{}{target},
	}
}

func zabbixDB(panel map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"panels": []interface{}{panel},
		"templating": map[string]interface{}{"list": []interface{}{
			map[string]interface{}{"name": "group", "type": "custom", "current": map[string]interface{}{"value": "Linux servers"}},
			map[string]interface{}{"name": "host", "type": "custom", "multi": true, "current": map[string]interface{}{"value": []interface{}{"web.1", "web.2"}}},
			map[string]interface{}{"name": "iface", "type": "custom", "current": map[string]interface{}{"value": "eth0"}},
			map[string]interface{}{"name": "ids", "type": "custom", "multi": true, "current": map[string]interface{}{"value": []interface{}{"101", "102"}}},
		}},
	}
}

func sentZabbixQuery(t *testing.T, payload map[string]interface{}) map[string]interface{} {
	t.Helper()
	queries, ok := payload["queries"].([]interface{})
	require.True(t, ok)
	require.Len(t, queries, 1)
	q, ok := queries[0].(map[string]interface{})
	require.True(t, ok)
	return q
}

func zabbixFilter(t *testing.T, q map[string]interface{}, field string) string {
	t.Helper()
	obj, ok := q[field].(map[string]interface{})
	require.True(t, ok, field)
	return obj["filter"].(string)
}

func TestZabbixInterpolateFilter(t *testing.T) {
	interp := newVariableInterpolator(templateVariableValues{
		"host": {"web.1", "web.2"}, "group": {"Linux servers"}, "re": {"/web.*/"},
	}, map[string]bool{"host": true})
	tests := []struct{ name, in, want string }{
		{"no variable", "CPU idle", "CPU idle"},
		{"regex without variable", "/CPU.*/", "/CPU.*/"},
		{"single value", "$group", "/^Linux servers$/"},
		{"single value escaped", "${group}.x", `/^Linux servers.x$/`},
		{"multi value", "$host", `/^(web\.1|web\.2)$/`},
		{"inside a regex", "/$host/", `/(web\.1|web\.2)/`},
		{"raw format", "${host:raw}", "/^web.1,web.2$/"},
		{"value that is a regex", "${re:raw}", "/web.*/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, zabbixInterpolateFilter(interp, tt.in))
		})
	}
}

func TestZabbixInterpolatePattern(t *testing.T) {
	interp := newVariableInterpolator(templateVariableValues{"iface": {"eth0"}, "host": {"a", "b"}}, map[string]bool{"host": true})
	tests := []struct{ name, in, want string }{
		{"no variable", "net.if.in[eth0]", "net.if.in[eth0]"},
		{"literal text escaped", "net.if.in[$iface]", `/^net\.if\.in\[eth0\]$/`},
		{"multi value", "system.cpu[$host]", `/^system\.cpu\[(a|b)\]$/`},
		{"regex pattern", "/net.if.in[$iface]/", "/net.if.in[eth0]/"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, zabbixInterpolatePattern(interp, tt.in))
		})
	}
}

func TestZabbixQueryType(t *testing.T) {
	assert.Equal(t, "0", zabbixQueryType(map[string]interface{}{}))
	assert.Equal(t, "0", zabbixQueryType(map[string]interface{}{"queryType": ""}))
	assert.Equal(t, "3", zabbixQueryType(map[string]interface{}{"queryType": "3"}))
	assert.Equal(t, "7", zabbixQueryType(map[string]interface{}{"queryType": float64(7)}))
}

func TestRunSinglePanelQuery_Zabbix(t *testing.T) {
	tests := []struct {
		name      string
		target    map[string]interface{}
		check     func(t *testing.T, q map[string]interface{})
		wantQuery string
	}{
		{
			name: "metrics",
			target: map[string]interface{}{
				"queryType": "0",
				"group":     map[string]interface{}{"filter": "$group"},
				"host":      map[string]interface{}{"filter": "$host"},
				"item":      map[string]interface{}{"filter": "CPU idle time"},
				"options":   map[string]interface{}{"showDisabledItems": false},
				"functions": []interface{}{
					map[string]interface{}{
						"def":    map[string]interface{}{"name": "groupBy"},
						"params": []interface{}{"$__range_s", "avg"},
					},
					map[string]interface{}{
						"def":    map[string]interface{}{"name": "setAlias"},
						"params": []interface{}{"$host $group"},
					},
				},
			},
			check: func(t *testing.T, q map[string]interface{}) {
				assert.Equal(t, "0", q["queryType"])
				assert.Equal(t, "/^Linux servers$/", zabbixFilter(t, q, "group"))
				assert.Equal(t, `/^(web\.1|web\.2)$/`, zabbixFilter(t, q, "host"))
				assert.Equal(t, "CPU idle time", zabbixFilter(t, q, "item"))
				fn := q["functions"].([]interface{})[0].(map[string]interface{})
				assert.Equal(t, []interface{}{"3600", "avg"}, fn["params"])
				alias := q["functions"].([]interface{})[1].(map[string]interface{})
				assert.Equal(t, []interface{}{"{web.1,web.2} Linux servers"}, alias["params"], "multi-value params use Grafana's glob")
				assert.Equal(t, map[string]interface{}{"showDisabledItems": false}, q["options"], "other fields pass through")
			},
			wantQuery: `group: /^Linux servers$/, host: /^(web\.1|web\.2)$/, item: CPU idle time`,
		},
		{
			name:   "item ids",
			target: map[string]interface{}{"queryType": "3", "itemids": "$ids,103"},
			check: func(t *testing.T, q map[string]interface{}) {
				assert.Equal(t, "3", q["queryType"])
				assert.Equal(t, "101,102,103", q["itemids"])
			},
			wantQuery: "itemids: 101,102,103",
		},
		{
			name: "multi-metric table",
			target: map[string]interface{}{
				"queryType": float64(7),
				"host":      map[string]interface{}{"filter": "/.*/"},
				"tableConfig": map[string]interface{}{
					"entityPattern": map[string]interface{}{"pattern": "net.if.in[$iface]"},
					"metrics":       []interface{}{map[string]interface{}{"pattern": "net.if.out[$iface]"}},
				},
			},
			check: func(t *testing.T, q map[string]interface{}) {
				assert.Equal(t, "7", q["queryType"], "sent as the string the plugin stores")
				table := q["tableConfig"].(map[string]interface{})
				assert.Equal(t, `/^net\.if\.in\[eth0\]$/`, table["entityPattern"].(map[string]interface{})["pattern"])
				assert.Equal(t, `/^net\.if\.out\[eth0\]$/`, table["metrics"].([]interface{})[0].(map[string]interface{})["pattern"])
			},
			wantQuery: "host: /.*/",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var payload map[string]interface{}
			calls := 0
			ts := zabbixDSQueryServer(t, &payload, &calls)
			defer ts.Close()
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})

			result, err := runSinglePanelQuery(ctx, singlePanelQueryParams{
				DB: zabbixDB(zabbixPanel(tt.target)), PanelID: 7,
				Start: "2024-01-15T10:00:00Z", End: "2024-01-15T11:00:00Z",
			})
			require.NoError(t, err)
			require.Equal(t, 1, calls)
			assert.Equal(t, ZabbixDatasourceType, result.DatasourceType)
			assert.Equal(t, tt.wantQuery, result.Query)
			assert.NotNil(t, result.Results, "frames are returned")
			assert.Empty(t, result.Hints, "a non-empty frame yields no hints")

			q := sentZabbixQuery(t, payload)
			assert.Equal(t, map[string]interface{}{"uid": "zbx", "type": ZabbixDatasourceType}, q["datasource"])
			assert.Equal(t, "A", q["refId"])
			tt.check(t, q)
		})
	}
}

func TestRunSinglePanelQuery_ZabbixRefusals(t *testing.T) {
	tests := []struct {
		name    string
		target  map[string]interface{}
		wantErr string
	}{
		{"problems", map[string]interface{}{"queryType": "5"}, "zabbix problems queries run in the browser"},
		{"text", map[string]interface{}{"queryType": "2"}, "zabbix text queries run in the browser"},
		{"unknown type", map[string]interface{}{"queryType": "9"}, "zabbix type 9 queries run in the browser"},
		{
			"host tag with a variable",
			map[string]interface{}{"hostTags": []interface{}{map[string]interface{}{"tag": "env", "value": "$group", "operator": "1"}}},
			"zabbix host tag filters with variables ($group) are not supported",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var payload map[string]interface{}
			calls := 0
			ts := zabbixDSQueryServer(t, &payload, &calls)
			defer ts.Close()
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})

			_, err := runSinglePanelQuery(ctx, singlePanelQueryParams{
				DB: zabbixDB(zabbixPanel(tt.target)), PanelID: 7, Start: "now-1h", End: "now",
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Zero(t, calls, "nothing is sent")
		})
	}
}

func TestRunSinglePanelQuery_ZabbixHostTagsWithoutVariablesPassThrough(t *testing.T) {
	var payload map[string]interface{}
	calls := 0
	ts := zabbixDSQueryServer(t, &payload, &calls)
	defer ts.Close()
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})

	tags := []interface{}{map[string]interface{}{"tag": "env", "value": "prod", "operator": "1"}}
	_, err := runSinglePanelQuery(ctx, singlePanelQueryParams{
		DB:      zabbixDB(zabbixPanel(map[string]interface{}{"hostTags": tags, "evaltype": "0"})),
		PanelID: 7, Start: "now-1h", End: "now",
	})
	require.NoError(t, err)
	assert.Equal(t, tags, sentZabbixQuery(t, payload)["hostTags"])
}

func TestRunSinglePanelQuery_UnsupportedTypeStillErrors(t *testing.T) {
	panel := zabbixPanel(map[string]interface{}{"query": "x"})
	panel["datasource"] = map[string]interface{}{"uid": "x", "type": "acme-zabbix-datasource"}
	_, err := runSinglePanelQuery(context.Background(), singlePanelQueryParams{
		DB: map[string]interface{}{"panels": []interface{}{panel}}, PanelID: 7, Start: "now-1h", End: "now",
	})
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "not supported by run_panel_query"), err.Error())
}

// Without intervalMs the plugin groups series over maxDataPoints by 1s and pads the gaps with nulls.
func TestRunSinglePanelQuery_ZabbixSendsInterval(t *testing.T) {
	for _, tt := range []struct {
		end        string
		intervalMs float64
	}{
		{"2024-01-15T11:00:00Z", 30000},
		{"2024-01-16T10:00:00Z", 900000},
		{"2024-01-22T10:00:00Z", 7200000},
	} {
		t.Run(tt.end, func(t *testing.T) {
			var payload map[string]interface{}
			calls := 0
			ts := zabbixDSQueryServer(t, &payload, &calls)
			defer ts.Close()
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})

			_, err := runSinglePanelQuery(ctx, singlePanelQueryParams{
				DB: zabbixDB(zabbixPanel(map[string]interface{}{"queryType": "0", "item": map[string]interface{}{"filter": "CPU idle time"}})), PanelID: 7,
				Start: "2024-01-15T10:00:00Z", End: tt.end,
			})
			require.NoError(t, err)
			q := sentZabbixQuery(t, payload)
			assert.EqualValues(t, tt.intervalMs, q["intervalMs"])
			assert.EqualValues(t, defaultMaxDataPoints, q["maxDataPoints"])
		})
	}
}
