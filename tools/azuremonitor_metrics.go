package tools

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const maxAzureMonitorMetricSamples = 1000

var azureMonitorTimeGrain = regexp.MustCompile(`^P([0-9]+W|([0-9]+Y)?([0-9]+M)?([0-9]+D)?(T([0-9]+H)?([0-9]+M)?([0-9]+([.,][0-9]+)?S)?)?)$`)

type AzureMonitorMetricsQueryParams struct {
	DatasourceUID string `json:"datasourceUid" jsonschema:"required,description=UID of the Grafana Azure Monitor datasource (grafana-azure-monitor-datasource)."`
	ResourceID    string `json:"resourceId" jsonschema:"required,description=Full ARM ID of one resource under a resource group with one provider block. Azure Resource Graph returns this as id."`
	MetricName    string `json:"metricName" jsonschema:"required,description=One Azure metric API name (name.value) such as Percentage CPU or Http5xx."`
	Aggregation   string `json:"aggregation" jsonschema:"required,enum=Average,enum=Total,enum=Minimum,enum=Maximum,enum=Count,description=Case-sensitive aggregation supported by the metric."`
	TimeGrain     string `json:"timeGrain" jsonschema:"required,description=ISO 8601 duration supported by the metric such as PT1M or PT1H."`
	Start         string `json:"start,omitempty" jsonschema:"description=Start time as relative time (now-1h)\\, RFC3339\\, or Unix milliseconds. Defaults to one hour before end."`
	End           string `json:"end,omitempty" jsonschema:"description=End time in the same formats as start. Defaults to now."`
}

type AzureMonitorMetricsResult struct {
	Series    []AzureMonitorMetricSeries `json:"series"`
	Truncated bool                       `json:"truncated"`
	Hints     *EmptyResultHints          `json:"hints,omitempty"`
}

type AzureMonitorMetricSeries struct {
	MetricName string                     `json:"metricName"`
	Labels     map[string]string          `json:"labels"`
	Unit       string                     `json:"unit,omitempty"`
	Samples    []AzureMonitorMetricSample `json:"samples"`
}

type AzureMonitorMetricSample struct {
	TimestampMs int64    `json:"timestampMs"`
	Value       *float64 `json:"value"`
}

func buildAzureMonitorMetricsQuery(args AzureMonitorMetricsQueryParams) (map[string]interface{}, error) {
	parts := strings.Split(args.ResourceID, "/")
	if len(parts) < 9 || len(parts)%2 == 0 || parts[0] != "" ||
		!strings.EqualFold(parts[1], "subscriptions") || !strings.EqualFold(parts[3], "resourceGroups") ||
		!strings.EqualFold(parts[5], "providers") {
		return nil, fmt.Errorf("resourceId must be a full ARM resource ID under a subscription and resource group")
	}
	for _, part := range parts[1:] {
		if part == "" || strings.TrimSpace(part) != part || part == "." || part == ".." ||
			strings.ContainsAny(part, `\%?#`) || strings.ContainsFunc(part, unicode.IsControl) {
			return nil, fmt.Errorf("resourceId contains an invalid path segment")
		}
	}
	namespace := []string{parts[6]}
	var names []string
	for i := 7; i < len(parts); i += 2 {
		if strings.EqualFold(parts[i], "providers") {
			return nil, fmt.Errorf("resourceId must contain one provider block; extension resources are unsupported")
		}
		namespace = append(namespace, parts[i])
		names = append(names, parts[i+1])
	}

	return map[string]interface{}{
		"refId": "A",
		"datasource": map[string]string{
			"uid":  args.DatasourceUID,
			"type": AzureMonitorDatasourceType,
		},
		"queryType":    "Azure Monitor",
		"subscription": parts[2],
		"azureMonitor": map[string]interface{}{
			"resources": []map[string]string{{
				"subscription":    parts[2],
				"resourceGroup":   parts[4],
				"resourceName":    strings.Join(names, "/"),
				"metricNamespace": strings.Join(namespace, "/"),
			}},
			"metricNamespace": strings.Join(namespace, "/"),
			"metricName":      args.MetricName,
			"aggregation":     args.Aggregation,
			"timeGrain":       args.TimeGrain,
		},
	}, nil
}

func queryAzureMonitorMetrics(ctx context.Context, args AzureMonitorMetricsQueryParams) (*AzureMonitorMetricsResult, error) {
	if strings.TrimSpace(args.DatasourceUID) == "" {
		return nil, fmt.Errorf("datasourceUid is required")
	}
	args.MetricName = strings.TrimSpace(args.MetricName)
	if args.MetricName == "" || strings.Contains(args.MetricName, ",") {
		return nil, fmt.Errorf("metricName must be one Azure metric API name")
	}
	switch args.Aggregation {
	case "Average", "Total", "Minimum", "Maximum", "Count":
	default:
		return nil, fmt.Errorf("aggregation must be Average, Total, Minimum, Maximum, or Count")
	}
	args.TimeGrain = strings.TrimSpace(args.TimeGrain)
	if !azureMonitorTimeGrain.MatchString(args.TimeGrain) || args.TimeGrain == "P" || strings.HasSuffix(args.TimeGrain, "T") {
		return nil, fmt.Errorf("timeGrain must be an ISO 8601 duration such as PT1M")
	}
	from, to, err := parseAzureLogAnalyticsTimeRange(args.Start, args.End)
	if err != nil {
		return nil, err
	}
	query, err := buildAzureMonitorMetricsQuery(args)
	if err != nil {
		return nil, err
	}
	client, baseURL, err := newAzureMonitorClient(ctx, args.DatasourceUID)
	if err != nil {
		return nil, fmt.Errorf("creating Azure Monitor client: %w", err)
	}
	resp, err := doDSQuery(ctx, client, baseURL, dsQueryPayload(from, to, query))
	if err != nil {
		return nil, err
	}
	reply := resp.Responses["A"]
	if reply.Error != nil {
		return nil, fmt.Errorf("query error (refId=A): %w", reply.Error)
	}
	result, err := azureMonitorMetricsFromFrames(reply.Frames, args.MetricName)
	if err != nil {
		return nil, err
	}
	if len(result.Series) == 0 {
		result.Hints = GenerateEmptyResultHints(HintContext{
			DatasourceType: "azuremonitormetrics",
			StartTime:      from,
			EndTime:        to,
		})
	}
	return result, nil
}

func azureMonitorMetricsFromFrames(frames data.Frames, metricName string) (*AzureMonitorMetricsResult, error) {
	type frameSample struct {
		AzureMonitorMetricSample
		series int
	}
	var samples []frameSample
	result := &AzureMonitorMetricsResult{Series: []AzureMonitorMetricSeries{}}
	for _, frame := range frames {
		timeIdx, valueIdx := findTimeAndValueFields(frame.Fields)
		if timeIdx < 0 || valueIdx < 0 {
			continue
		}
		timeField, valueField := frame.Fields[timeIdx], frame.Fields[valueIdx]
		series := AzureMonitorMetricSeries{MetricName: metricName, Labels: valueField.Labels}
		if series.Labels == nil {
			series.Labels = map[string]string{}
		}
		if valueField.Config != nil {
			series.Unit = valueField.Config.Unit
		}
		for row := 0; row < min(timeField.Len(), valueField.Len()); row++ {
			timestamp, ok := toMillis(timeField.At(row))
			if !ok {
				continue
			}
			value, err := valueField.NullableFloatAt(row)
			if err != nil {
				return nil, err
			}
			if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0)) {
				value = nil
			}
			samples = append(samples, frameSample{
				AzureMonitorMetricSample: AzureMonitorMetricSample{TimestampMs: timestamp, Value: value},
				series:                   len(result.Series),
			})
		}
		result.Series = append(result.Series, series)
	}

	if len(samples) > maxAzureMonitorMetricSamples {
		// Stable sorting keeps the earliest frame and row first when timestamps tie.
		slices.SortStableFunc(samples, func(a, b frameSample) int { return cmp.Compare(b.TimestampMs, a.TimestampMs) })
		samples = samples[:maxAzureMonitorMetricSamples]
		result.Truncated = true
	}
	slices.SortStableFunc(samples, func(a, b frameSample) int { return cmp.Compare(a.TimestampMs, b.TimestampMs) })
	for _, sample := range samples {
		series := &result.Series[sample.series]
		series.Samples = append(series.Samples, sample.AzureMonitorMetricSample)
	}
	result.Series = slices.DeleteFunc(result.Series, func(series AzureMonitorMetricSeries) bool {
		return len(series.Samples) == 0
	})
	return result, nil
}

var QueryAzureMonitorMetrics = mcpgrafana.MustTool(
	"query_azure_monitor_metrics",
	"Query one metric for one Azure resource through a Grafana Azure Monitor datasource. Requires the ARM Metrics endpoint. Returns the newest 1000 samples across labeled series, including null gaps. If truncated or the response is too large, narrow the range or use a coarser supported timeGrain.",
	queryAzureMonitorMetrics,
	mcpgrafana.WithTitleAnnotation("Query Azure Monitor Metrics"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)
