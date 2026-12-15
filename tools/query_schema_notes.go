package tools

// The query objects of datasource types whose plugin bundle does not carry its
// query model, or carries only part of it: generated query types are
// declaration-only files, which TypeScript leaves out of the bundle. Loki's
// LokiQuery is in the bundle, but its fields, expr among them, are in the
// generated LokiQueryFromSchema that it extends. Each note
// ends with an example line that the cloud tests send to /api/ds/query.

const prometheusNotes = `Query object fields:
  expr: the PromQL expression.
  range, instant: true for a query over the whole time range, or for one value at its end. Set one.
  legendFormat: series name template, e.g. "{{job}}". Optional.
  format: "time_series" (default), "table" or "heatmap". Optional.
  interval: the smallest step, e.g. "1m". Optional.
  exemplar: true to also return exemplars. Optional.
Example: {"refId":"A","expr":"sum by (job) (up)","range":false,"instant":true}
Example: {"refId":"B","expr":"sum by (job) (up)","range":true,"instant":false,"legendFormat":"{{job}}"}`

const lokiNotes = `Query object fields:
  expr: the LogQL expression: a log query such as {job="api"} |= "error", or a metric query such as sum(rate({job="api"}[5m])).
  queryType: "range" for a query over the whole time range, or "instant" for a metric query's value at its end.
  maxLines: the most log lines to return. Optional.
  direction: "backward" (newest first, default) or "forward". Optional.
  legendFormat: series name template for metric queries, e.g. "{{job}}". Optional.
  step: the step of a metric query, e.g. "1m". Optional.
Example: {"refId":"A","expr":"sum(count_over_time({job=~\".+\"}[5m]))","queryType":"range"}`

// sqlCoreNotes covers the SQL datasources built into Grafana.
const sqlCoreNotes = `Query object fields:
  rawSql: the SQL. Macros: $__timeFilter(column) keeps rows in the time range, $__timeGroupAlias(column, '1m') buckets time, $__interval is the step.
  format: "table", or "time_series" for rows of a time column and numeric columns.
Example: {"refId":"A","rawSql":"SELECT 1 AS value","format":"table"}`

// sharedSQLNotes covers plugins whose query is SQLQuery from @grafana/plugin-ui.
const sharedSQLNotes = `The query is SQLQuery from @grafana/plugin-ui. Query object fields:
  rawSql: the SQL, run as written.
  format: "table" or "time_series"; some plugins take 1 for table and 0 for time series.
  dataset, table: optional, for the query builder; rawSql is what runs.
Example: {"refId":"A","rawSql":"SELECT 1 AS value","format":"table","rawQuery":true}`

const elasticsearchNotes = `Query object fields:
  query: a Lucene query string; "" matches every document.
  timeField: the date field; the datasource's when left out.
  metrics: aggregations, each {"id":"1","type":...}: count, avg, sum, min, max, cardinality, percentiles (avg to percentiles take "field"). For documents, one {"id":"1","type":"logs"} or {"id":"1","type":"raw_data"}.
  bucketAggs: [{"id":"2","type":"date_histogram","field":"<time field>","settings":{"interval":"auto"}}] for time series, with terms ({"type":"terms","field":...,"settings":{"size":"10"}}) to split by a field; [] for logs and raw_data.
Example: {"refId":"A","query":"","metrics":[{"id":"1","type":"count"}],"bucketAggs":[{"id":"2","type":"date_histogram","field":"@timestamp","settings":{"interval":"auto"}}]}`

const jaegerNotes = `Query object fields:
  queryType: "search" to find traces, "dependencyGraph" for the service graph, or left out to fetch the trace whose ID is query.
  query: a trace ID.
  service: required for search; the services are at /api/datasources/uid/<uid>/resources/services.
  operation, tags (logfmt, e.g. "error=true"), minDuration, maxDuration (e.g. "100ms"), limit: optional for search.
Example: {"refId":"A","queryType":"dependencyGraph"}`

const zipkinNotes = `Query object fields:
  query: a trace ID; the query fetches that trace. The services are at /api/datasources/uid/<uid>/resources/services.
  queryType: "traceID".
Example: {"refId":"A","queryType":"traceID","query":"0123456789abcdef"}`

const openTSDBNotes = `Query object fields:
  metric: the metric name.
  aggregator: avg, sum, min, max, ...
  downsampleAggregator, downsampleInterval (e.g. "1m"): optional downsampling.
  tags: {"<tag>":"<value or *>"} to filter and group. Optional.
  shouldComputeRate: true for a rate. Optional.
Example: {"refId":"A","metric":"sys.cpu.user","aggregator":"sum"}`

const redisNotes = `Query object fields:
  type: "command" for one Redis command with its fields, or "cli" for a raw command line in query.
  command: for type "command", e.g. "get", "hgetall", "info", "xrange", "ts.range".
  keyName, field, filter, section: the command's arguments.
  query: for type "cli", e.g. "INFO memory".
Example: {"refId":"A","type":"command","command":"info"}`

// queryNotes maps a datasource type to its notes.
var queryNotes = map[string]string{
	"prometheus":                    prometheusNotes,
	"loki":                          lokiNotes,
	"grafana-postgresql-datasource": sqlCoreNotes,
	"postgres":                      sqlCoreNotes,
	"mysql":                         sqlCoreNotes,
	"mssql":                         sqlCoreNotes,
	"elasticsearch":                 elasticsearchNotes,
	"jaeger":                        jaegerNotes,
	"zipkin":                        zipkinNotes,
	"opentsdb":                      openTSDBNotes,
	"redis-datasource":              redisNotes,
}
