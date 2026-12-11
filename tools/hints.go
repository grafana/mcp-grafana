package tools

import (
	"fmt"
	"strings"
	"time"
)

// HintContext provides context for generating helpful hints
type HintContext struct {
	DatasourceType string      // "prometheus", "loki", "clickhouse", "cloudwatch"
	Query          string      // The original query
	ProcessedQuery string      // The query after macro/variable substitution (if different)
	StartTime      time.Time   // Parsed start time
	EndTime        time.Time   // Parsed end time
	Error          error       // Any error that occurred (optional)
	Cause          *EmptyCause // Detected cause; replaces the generic lists (optional)
}

// Values of EmptyResultHints.Reason. Scripts branch on these, so keep them stable.
const (
	ReasonMetricNotFound    = "metric_not_found"
	ReasonNativeHistogram   = "native_histogram"
	ReasonLabelNotFound     = "label_not_found"
	ReasonNoMatchingSeries  = "no_matching_series"
	ReasonNoMatchingStreams = "no_matching_streams"
	ReasonLinesFiltered     = "lines_filtered"
	ReasonNoDataInRange     = "no_data_in_range"
	ReasonShifted           = "shifted"
)

// EmptyCause is a detected reason for an empty result, with one fix.
type EmptyCause struct {
	Reason  string
	Summary string
	Action  string
}

// EmptyResultHints contains hints for debugging empty results
type EmptyResultHints struct {
	Reason           string     `json:"reason,omitempty"` // set only when the cause was detected
	Summary          string     `json:"summary"`
	PossibleCauses   []string   `json:"possibleCauses"`
	SuggestedActions []string   `json:"suggestedActions"`
	Debug            *DebugInfo `json:"debug,omitempty"`
}

// DebugInfo contains debugging information about the query
type DebugInfo struct {
	ProcessedQuery string `json:"processedQuery,omitempty"`
	TimeRange      string `json:"timeRange,omitempty"` // e.g., "2026-02-02T19:00:00Z to 2026-02-02T20:00:00Z"
}

// GenerateEmptyResultHints creates helpful hints when a query returns no data
func GenerateEmptyResultHints(ctx HintContext) *EmptyResultHints {
	hints := &EmptyResultHints{
		PossibleCauses:   []string{},
		SuggestedActions: []string{},
	}

	// Build debug info
	debug := &DebugInfo{}
	if ctx.ProcessedQuery != "" && ctx.ProcessedQuery != ctx.Query {
		debug.ProcessedQuery = ctx.ProcessedQuery
	}
	if !ctx.StartTime.IsZero() && !ctx.EndTime.IsZero() {
		debug.TimeRange = fmt.Sprintf("%s to %s",
			ctx.StartTime.Format(time.RFC3339),
			ctx.EndTime.Format(time.RFC3339))
	}
	if debug.ProcessedQuery != "" || debug.TimeRange != "" {
		hints.Debug = debug
	}

	if c := ctx.Cause; c != nil {
		hints.Reason = c.Reason
		hints.Summary = c.Summary
		hints.SuggestedActions = []string{c.Action}
		return hints
	}

	// Generate datasource-specific hints
	switch strings.ToLower(ctx.DatasourceType) {
	case "prometheus":
		hints.Summary = "The Prometheus query returned no data for the specified time range."
		hints.PossibleCauses = getPrometheusCauses(ctx)
		hints.SuggestedActions = getPrometheusActions(ctx)

	case "loki":
		hints.Summary = "The Loki query returned no log entries for the specified time range."
		hints.PossibleCauses = getLokiCauses(ctx)
		hints.SuggestedActions = getLokiActions(ctx)

	case "clickhouse":
		hints.Summary = "The ClickHouse query returned no rows for the specified parameters."
		hints.PossibleCauses = getClickHouseCauses(ctx)
		hints.SuggestedActions = getClickHouseActions(ctx)

	case "cloudwatch":
		hints.Summary = "The CloudWatch query returned no data for the specified time range."
		hints.PossibleCauses = getCloudWatchCauses(ctx)
		hints.SuggestedActions = getCloudWatchActions(ctx)

	case "athena":
		hints.Summary = "The Athena query returned no rows for the specified parameters."
		hints.PossibleCauses = getAthenaCauses(ctx)
		hints.SuggestedActions = getAthenaActions(ctx)

	case "influxdb":
		hints.Summary = "The InfluxDB query returned no points for the specified time range."
		hints.PossibleCauses = getInfluxDBCauses(ctx)
		hints.SuggestedActions = getInfluxDBActions(ctx)

	case "graphite":
		hints.Summary = "The Graphite query returned no metric series for the specified target and time range."
		hints.PossibleCauses = getGraphiteCauses(ctx)
		hints.SuggestedActions = getGraphiteActions(ctx)

	case "snowflake":
		hints.Summary = "The Snowflake query returned no rows for the specified parameters."
		hints.PossibleCauses = getSnowflakeCauses(ctx)
		hints.SuggestedActions = getSnowflakeActions(ctx)

	case "cloudlogging":
		hints.Summary = "The Google Cloud Logging query returned no log entries for the specified time range."
		hints.PossibleCauses = getCloudLoggingCauses(ctx)
		hints.SuggestedActions = getCloudLoggingActions(ctx)

	case "azureloganalytics":
		hints.Summary = "The Azure Log Analytics query returned no rows for the specified time range."
		hints.PossibleCauses = getAzureLogAnalyticsCauses(ctx)
		hints.SuggestedActions = getAzureLogAnalyticsActions()

	case "azuremonitormetrics":
		hints.Summary = "The Azure Monitor Metrics query returned no samples."
		hints.PossibleCauses = []string{
			"The metric API name may be incorrect for the resource type used as the metric namespace.",
			"The resource may have no samples in the specified time range.",
			"The metric may not support the chosen aggregation or time grain.",
		}
		hints.SuggestedActions = []string{
			"Confirm the resource ID with query_azure_resource_graph and check the metric API name (name.value) for its resource type.",
			"Try a wider time range or choose an aggregation and time grain supported by the metric in Grafana Explore.",
		}

	default:
		hints.Summary = "The query returned no data for the specified parameters."
		hints.PossibleCauses = getGenericCauses()
		hints.SuggestedActions = getGenericActions()
	}

	return hints
}

// getPrometheusCauses returns possible causes for empty Prometheus results
func getPrometheusCauses(ctx HintContext) []string {
	causes := []string{
		"The metric, labels, time range or scrape target may have no data.",
	}

	// Add query-specific causes
	if strings.Contains(ctx.Query, "rate(") || strings.Contains(ctx.Query, "irate(") {
		causes = append(causes, "Rate functions require at least two data points within the range vector window")
	}
	if strings.Contains(ctx.Query, "histogram_quantile") {
		causes = append(causes, "Histogram quantile requires histogram buckets (le labels) to be present")
	}

	return causes
}

// getPrometheusActions returns suggested actions for empty Prometheus results
func getPrometheusActions(ctx HintContext) []string {
	actions := []string{
		"Check metrics/labels with list_prometheus_metric_names and list_prometheus_label_values.",
		"Expand the time range to the last 6h or 24h.",
		"Check scrape target health with up{job=\"...\"}.",
	}

	// Add query-specific actions
	if strings.Contains(ctx.Query, "{") && strings.Contains(ctx.Query, "}") {
		actions = append(actions, "Try removing or simplifying label matchers to broaden the search")
	}

	return actions
}

// getLokiCauses returns possible causes for empty Loki results
func getLokiCauses(ctx HintContext) []string {
	causes := []string{
		"The stream selector, time range or filters may not match available logs.",
	}

	// Add query-specific causes
	if strings.Contains(ctx.Query, "|=") || strings.Contains(ctx.Query, "!=") ||
		strings.Contains(ctx.Query, "|~") || strings.Contains(ctx.Query, "!~") {
		causes = append(causes, "Line filter expressions may be filtering out all matching logs")
	}
	if strings.Contains(ctx.Query, "| json") || strings.Contains(ctx.Query, "| logfmt") {
		causes = append(causes, "Log parsing may fail if logs are not in the expected format")
	}

	return causes
}

// getLokiActions returns suggested actions for empty Loki results
func getLokiActions(ctx HintContext) []string {
	actions := []string{
		"Check labels with list_loki_label_names and list_loki_label_values.",
		"Check the stream selector with query_loki_stats.",
		"Expand the time range to the last 6h or 24h.",
	}

	// Add query-specific actions
	if strings.Contains(ctx.Query, "|") {
		actions = append(actions, "Try removing pipeline stages to see if the base stream selector matches any logs")
	}
	if strings.Contains(ctx.Query, "=~") {
		actions = append(actions, "Verify regex patterns against the available label values.")
	}

	return actions
}

// getClickHouseCauses returns possible causes for empty ClickHouse results
func getClickHouseCauses(ctx HintContext) []string {
	return []string{
		"The table may not contain data for the specified time range",
		"The WHERE clause filters may not match any rows",
		"The table or column names may be incorrect",
		"The time column filter may use an incorrect format",
	}
}

// getClickHouseActions returns suggested actions for empty ClickHouse results
func getClickHouseActions(ctx HintContext) []string {
	return []string{
		"Use list_sql_tables to verify the table exists",
		"Use describe_sql_table to check column names and types",
		"Try removing WHERE clause filters to see if the table contains data",
		"Verify time parameters are in Unix milliseconds format",
	}
}

// getCloudWatchCauses returns possible causes for empty CloudWatch results
func getCloudWatchCauses(ctx HintContext) []string {
	return []string{
		"The metric may not exist in the specified namespace",
		"The dimension values may not match any metrics",
		"The time range may be outside the data retention period",
		"The metric may not have been published during this time period",
	}
}

// getCloudWatchActions returns suggested actions for empty CloudWatch results
func getCloudWatchActions(ctx HintContext) []string {
	return []string{
		"Use list_cloudwatch_namespaces to verify available namespaces",
		"Use list_cloudwatch_metrics to check metrics in the namespace",
		"Use list_cloudwatch_dimensions to verify dimension values",
		"Try expanding the time range - CloudWatch data may have ingestion delays",
	}
}

// getInfluxDBCauses returns possible causes for empty InfluxDB results
func getInfluxDBCauses(ctx HintContext) []string {
	causes := []string{
		"The bucket (Flux) or database (InfluxQL) named in the query may not exist or may be empty",
		"The measurement or field names may not match what's actually in the bucket",
		"Tag filters may be too restrictive",
		"The bucket's retention policy may have dropped data older than the query's time range",
	}

	q := strings.ToLower(ctx.Query)
	if strings.Contains(q, "aggregatewindow") || strings.Contains(q, "group by time") {
		causes = append(causes, "The aggregation window may be larger than the query's time range, yielding no buckets")
	}
	return causes
}

// getInfluxDBActions returns suggested actions for empty InfluxDB results
func getInfluxDBActions(ctx HintContext) []string {
	return []string{
		"Verify the bucket or database name is correct",
		"Inspect available measurements and tags with a broader query first (Flux: `from(bucket: \"...\") |> range(start: -1h) |> limit(n: 5)`; InfluxQL: `SHOW MEASUREMENTS`)",
		"Try expanding the time range to see if data exists earlier",
		"Remove tag filters one at a time to find the restrictive one",
	}
}

// getCloudLoggingCauses returns possible causes for empty Google Cloud Logging results
func getCloudLoggingCauses(ctx HintContext) []string {
	causes := []string{
		"The project ID may be wrong, or the datasource's service account may lack the Logs Viewer role on it",
		"The filter may be too restrictive (resource.type, resource.labels, logName, or severity may not match any entries)",
		"No logs were written in the time range, or the log bucket's retention period has expired them",
	}
	q := strings.ToLower(ctx.Query)
	if strings.Contains(q, "timestamp") {
		causes = append(causes, "The filter contains a timestamp clause that conflicts with the automatically applied time range")
	}
	if strings.Contains(q, "severity=") && !strings.Contains(q, "severity>=") && !strings.Contains(q, "severity<=") {
		causes = append(causes, "severity= matches one exact level; severity>=ERROR also matches CRITICAL, ALERT, and EMERGENCY")
	}
	return causes
}

// getCloudLoggingActions returns suggested actions for empty Google Cloud Logging results
func getCloudLoggingActions(ctx HintContext) []string {
	return []string{
		"Verify the project ID with list_cloud_logging_projects",
		"Remove timestamp clauses from the filter; the time range comes from start/end",
		"Broaden the filter, e.g. start from resource.type=\"k8s_container\" alone, then add labels one at a time",
		"Expand the time range to check whether data exists earlier",
		"If the project uses custom log buckets or sinks, list them with list_cloud_logging_buckets and pass bucketId",
	}
}

// getAzureLogAnalyticsCauses returns possible causes for empty Azure Log Analytics results
func getAzureLogAnalyticsCauses(ctx HintContext) []string {
	causes := []string{
		"The table may not exist in these workspaces, or the resources may send their logs to a different workspace",
		"The where clauses may not match any rows (column names and string comparisons are case-sensitive with ==)",
		"No logs were ingested in the time range; Log Analytics ingestion can lag by several minutes",
	}
	if strings.Contains(strings.ToLower(ctx.Query), "ago(") {
		causes = append(causes, "The query contains an ago() filter that may conflict with the automatically applied time range")
	}
	return causes
}

// getAzureLogAnalyticsActions returns suggested actions for empty Azure Log Analytics results
func getAzureLogAnalyticsActions() []string {
	return []string{
		"Check which tables have data with: search * | summarize count() by $table",
		"Remove ago() filters; the time range comes from start/end",
		"Use =~ or has for case-insensitive matching",
		"Expand the time range to check whether data exists earlier",
		"Find other workspaces with query_azure_resource_graph: resources | where type == \"microsoft.operationalinsights/workspaces\"",
	}
}

// getGraphiteCauses returns possible causes for empty Graphite results
func getGraphiteCauses(ctx HintContext) []string {
	causes := []string{
		"The target expression may not match any metric paths",
		"No data was recorded for the specified time range",
		"The time range may be outside the data retention period for this metric",
		"Wildcard patterns may not expand to any existing metrics",
	}
	if strings.Contains(ctx.Query, "seriesByTag") {
		causes = append(causes, "Tag values in seriesByTag() may not match any tagged series")
	}
	if strings.Contains(ctx.Query, "sumSeries") || strings.Contains(ctx.Query, "averageSeries") {
		causes = append(causes, "Aggregation functions return no data when the inner target matches nothing")
	}
	return causes
}

// getGraphiteActions returns suggested actions for empty Graphite results
func getGraphiteActions(ctx HintContext) []string {
	actions := []string{
		"Use list_graphite_metrics to browse and verify the metric path exists",
		"Try a simpler wildcard pattern (e.g. '*') to confirm the top-level namespace",
		"Expand the time range — the metric may have data in a different period",
	}
	if strings.Contains(ctx.Query, "seriesByTag") {
		actions = append(actions, "Use list_graphite_tags to verify tag names and values")
	}
	return actions
}

// getAthenaCauses returns possible causes for empty Athena results
func getAthenaCauses(ctx HintContext) []string {
	return []string{
		"Database or table does not exist in the specified catalog",
		"Column names in query may not match actual table schema",
		"Time range may not overlap with available data or partitions",
		"Query may lack permissions to access the underlying S3 data",
	}
}

// getAthenaActions returns suggested actions for empty Athena results
func getAthenaActions(ctx HintContext) []string {
	return []string{
		"Use list_sql_tables to verify the table exists",
		"Use describe_sql_table to check column names, or run DESCRIBE db.table via query_sql for column types and partition spec",
		"Widen the time range or check partition column values (run DESCRIBE to see partition structure)",
		"Try a simple SELECT * FROM table LIMIT 10 to verify access",
	}
}

// getSnowflakeCauses returns possible causes for empty Snowflake results
func getSnowflakeCauses(ctx HintContext) []string {
	return []string{
		"The table may not contain data for the specified time range",
		"The WHERE clause filters may not match any rows",
		"The database/schema/table names may be incorrect (Snowflake identifiers are typically uppercase)",
		"The time column filter may use an incorrect format (use TIMESTAMP_NTZ casts or $__timeFilter)",
	}
}

// getSnowflakeActions returns suggested actions for empty Snowflake results
func getSnowflakeActions(ctx HintContext) []string {
	return []string{
		"Use list_sql_tables to verify the table exists",
		"Use describe_sql_table to check column names and types",
		"Try removing WHERE clause filters to see if the table contains data",
		"Verify the datasource's default database/role has access to the table",
	}
}

// getGenericCauses returns generic causes for empty results
func getGenericCauses() []string {
	return []string{
		"No data exists for the specified query parameters",
		"The time range may not contain any data",
		"The query filters may be too restrictive",
	}
}

// getGenericActions returns generic actions for empty results
func getGenericActions() []string {
	return []string{
		"Try expanding the time range",
		"Review and simplify query filters",
		"Verify that the data source is configured correctly",
	}
}
