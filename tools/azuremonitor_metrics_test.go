//go:build unit

package tools

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var azureMetricsTestParams = AzureMonitorMetricsQueryParams{
	DatasourceUID: "azure",
	ResourceID:    "/Subscriptions/00000000-0000-0000-0000-000000000000/ResourceGroups/rg/Providers/Microsoft.Sql/servers/sql1/databases/db1",
	MetricName:    "cpu_percent",
	Aggregation:   "Average",
	TimeGrain:     "PT1M",
	End:           "2026-02-02T20:00:00Z",
}

func TestQueryAzureMonitorMetrics_QueryPayload(t *testing.T) {
	for _, tc := range []struct {
		name, resourceID, resourceName, namespace, metricName, grain, start, from string
	}{
		{"nested SQL with end only", azureMetricsTestParams.ResourceID, "sql1/db1", "Microsoft.Sql/servers/databases", "cpu_percent", "PT1M", "", "1770058800000"},
		{"App Service with explicit start", "/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/rg/providers/Microsoft.Web/sites/web1", "web1", "Microsoft.Web/sites", "Http5xx", "PT1H", "2026-02-02T18:00:00Z", "1770055200000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			zero := 0.0
			frame := data.NewFrame("",
				data.NewField("Time", nil, []time.Time{time.UnixMilli(2000), time.UnixMilli(1000)}),
				data.NewField("Http Server Errors", data.Labels{"region": "west"}, []*float64{nil, &zero}).SetConfig(&data.FieldConfig{Unit: "short"}),
			)
			var body map[string]interface{}
			ctx := newAzureMonitorMockGrafana(t, AzureMonitorDatasourceType, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				assert.NoError(t, json.NewEncoder(w).Encode(backend.QueryDataResponse{Responses: backend.Responses{
					"A": {Frames: data.Frames{frame}},
				}}))
			})
			args := azureMetricsTestParams
			args.ResourceID, args.MetricName, args.TimeGrain, args.Start = tc.resourceID, " "+tc.metricName+" ", " "+tc.grain+" ", tc.start
			result, err := queryAzureMonitorMetrics(ctx, args)
			require.NoError(t, err)
			assert.Equal(t, map[string]interface{}{
				"from": tc.from,
				"to":   "1770062400000",
				"queries": []interface{}{map[string]interface{}{
					"refId":        "A",
					"datasource":   map[string]interface{}{"uid": "azure", "type": AzureMonitorDatasourceType},
					"queryType":    "Azure Monitor",
					"subscription": "00000000-0000-0000-0000-000000000000",
					"azureMonitor": map[string]interface{}{
						"resources":       []interface{}{map[string]interface{}{"subscription": "00000000-0000-0000-0000-000000000000", "resourceGroup": "rg", "resourceName": tc.resourceName, "metricNamespace": tc.namespace}},
						"metricNamespace": tc.namespace,
						"metricName":      tc.metricName,
						"aggregation":     "Average",
						"timeGrain":       tc.grain,
					},
				}},
			}, body)
			require.Len(t, result.Series, 1)
			assert.Equal(t, AzureMonitorMetricSeries{
				MetricName: tc.metricName,
				Labels:     map[string]string{"region": "west"},
				Unit:       "short",
				Samples:    []AzureMonitorMetricSample{{TimestampMs: 1000, Value: &zero}, {TimestampMs: 2000}},
			}, result.Series[0])
			assert.False(t, result.Truncated)
			assert.Nil(t, result.Hints)
		})
	}
}

func TestQueryAzureMonitorMetrics_Validation(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid input reached Grafana: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(ts.Close)
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: ts.URL, APIKey: "test-api-key"})
	ctx = mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, ts.URL, "test-api-key", nil))

	for _, tc := range []struct {
		name string
		set  func(*AzureMonitorMetricsQueryParams)
		want string
	}{
		{"missing UID", func(a *AzureMonitorMetricsQueryParams) { a.DatasourceUID = "" }, "datasourceUid"},
		{"blank metric", func(a *AzureMonitorMetricsQueryParams) { a.MetricName = " " }, "metricName"},
		{"metric list", func(a *AzureMonitorMetricsQueryParams) { a.MetricName = "cpu,ram" }, "metricName"},
		{"missing aggregation", func(a *AzureMonitorMetricsQueryParams) { a.Aggregation = "" }, "aggregation"},
		{"wrong aggregation case", func(a *AzureMonitorMetricsQueryParams) { a.Aggregation = "average" }, "aggregation"},
		{"missing grain", func(a *AzureMonitorMetricsQueryParams) { a.TimeGrain = "" }, "timeGrain"},
		{"invalid grain", func(a *AzureMonitorMetricsQueryParams) { a.TimeGrain = "PT1X" }, "timeGrain"},
		{"incomplete grain", func(a *AzureMonitorMetricsQueryParams) { a.TimeGrain = "P1DT" }, "timeGrain"},
		{"missing resource name", func(a *AzureMonitorMetricsQueryParams) { a.ResourceID += "/type" }, "resourceId"},
		{"extension resource", func(a *AzureMonitorMetricsQueryParams) {
			a.ResourceID += "/pRoViDeRs/Microsoft.Insights/settings/default"
		}, "extension resources"},
		{"path normalization", func(a *AzureMonitorMetricsQueryParams) { a.ResourceID += "/type/.." }, "invalid path segment"},
		{"invalid start", func(a *AzureMonitorMetricsQueryParams) { a.Start = "yesterday" }, "parsing start time"},
		{"reversed range", func(a *AzureMonitorMetricsQueryParams) { a.Start = "2026-02-02T21:00:00Z" }, "end time must be after start time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := azureMetricsTestParams
			tc.set(&args)
			_, err := queryAzureMonitorMetrics(ctx, args)
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestQueryAzureMonitorMetrics_Errors(t *testing.T) {
	t.Run("wrong datasource type", func(t *testing.T) {
		ctx := newAzureMonitorMockGrafana(t, "loki", nil)
		_, err := queryAzureMonitorMetrics(ctx, azureMetricsTestParams)
		require.ErrorContains(t, err, "is of type loki, not "+AzureMonitorDatasourceType)
	})
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{http.StatusBadRequest, `{"results":{"A":{"error":"The metric does not support Average","status":400,"refId":"A"}}}`, "query returned status 400"},
		{http.StatusOK, `{"results":{"A":{"error":"The metric does not support Average","status":400}}}`, "query error (refId=A)"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			ctx := newAzureMonitorMockGrafana(t, AzureMonitorDatasourceType, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			_, err := queryAzureMonitorMetrics(ctx, azureMetricsTestParams)
			require.ErrorContains(t, err, "The metric does not support Average")
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestQueryAzureMonitorMetrics_EmptyResult(t *testing.T) {
	ctx := newAzureMonitorMockGrafana(t, AzureMonitorDatasourceType, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":{"A":{"frames":[]}}}`))
	})
	result, err := queryAzureMonitorMetrics(ctx, azureMetricsTestParams)
	require.NoError(t, err)
	require.NotNil(t, result.Series)
	assert.Empty(t, result.Series)
	assert.False(t, result.Truncated)
	require.NotNil(t, result.Hints)
	require.NotNil(t, result.Hints.Debug)
	assert.Equal(t, "2026-02-02T19:00:00Z to 2026-02-02T20:00:00Z", result.Hints.Debug.TimeRange)
}

func TestAzureMonitorMetricsFromFrames_SampleCap(t *testing.T) {
	makeFrame := func(label string, count, offset int) *data.Frame {
		timestamps := make([]time.Time, count)
		values := make([]*float64, count)
		for row := range timestamps {
			// Reverse row order and duplicate timestamps to exercise both tie breakers.
			timestamps[row] = time.UnixMilli(int64(offset + (count-1-row)/2))
			if row%2 == 0 {
				value := float64(row)
				values[row] = &value
			}
		}
		return data.NewFrame("", data.NewField("Time", nil, timestamps), data.NewField("Value", data.Labels{"region": label}, values))
	}

	t.Run("exact boundary", func(t *testing.T) {
		frames := data.Frames{makeFrame("west", 500, 0), makeFrame("east", 500, 0)}
		result, err := azureMonitorMetricsFromFrames(frames, "Percentage CPU")
		require.NoError(t, err)
		require.Len(t, result.Series, 2)
		assert.Len(t, result.Series[0].Samples, 500)
		assert.Len(t, result.Series[1].Samples, 500)
		assert.False(t, result.Truncated)
	})

	t.Run("newest samples across frames", func(t *testing.T) {
		frames := data.Frames{makeFrame("west", 600, 0), makeFrame("east", 600, 1)}
		result, err := azureMonitorMetricsFromFrames(frames, "Percentage CPU")
		require.NoError(t, err)
		require.Len(t, result.Series, 2)
		assert.True(t, result.Truncated)
		west, east := result.Series[0], result.Series[1]
		assert.Equal(t, map[string]string{"region": "west"}, west.Labels)
		assert.Equal(t, map[string]string{"region": "east"}, east.Labels)
		// Timestamp 50 straddles the cap. Both earlier-frame samples win the tie.
		require.Len(t, west.Samples, 500)
		require.Len(t, east.Samples, 500)
		for i, series := range result.Series {
			nulls := 0
			for row, sample := range series.Samples {
				assert.Equal(t, int64(50+i+row/2), sample.TimestampMs)
				if sample.Value == nil {
					nulls++
				}
			}
			assert.Equal(t, 250, nulls)
			require.NotNil(t, series.Samples[0].Value)
			assert.Equal(t, float64(498), *series.Samples[0].Value)
			assert.Nil(t, series.Samples[1].Value)
		}
	})

	t.Run("boundary within a frame", func(t *testing.T) {
		frames := data.Frames{makeFrame("west", 1002, 0), makeFrame("east", 1, 502)}
		result, err := azureMonitorMetricsFromFrames(frames, "Percentage CPU")
		require.NoError(t, err)
		require.Len(t, result.Series, 2)
		require.Len(t, result.Series[0].Samples, 999)
		cutoff := result.Series[0].Samples[0]
		assert.Equal(t, int64(1), cutoff.TimestampMs)
		require.NotNil(t, cutoff.Value)
		assert.Equal(t, float64(998), *cutoff.Value)
	})
}
