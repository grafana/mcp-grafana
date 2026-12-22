package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// QueryElasticsearchParams defines the parameters for querying Elasticsearch or OpenSearch
type QueryElasticsearchParams struct {
	DatasourceUID string         `json:"datasourceUid" jsonschema:"required,description=The UID of the Elasticsearch or OpenSearch datasource to query"`
	Index         string         `json:"index" jsonschema:"required,description=The index pattern to search (e.g.\\, 'logs-*'\\, 'filebeat-*'\\, or a specific index name)"`
	Query         string         `json:"query" jsonschema:"required,description=The search query. Either Lucene query syntax (e.g.\\, 'status:200 AND host:server1') or Query DSL JSON holding a single query clause (e.g.\\, a bool or term query). For aggregations use aggs."`
	StartTime     string         `json:"startTime,omitempty" jsonschema:"description=Optionally\\, the start time. Filters results to documents with the configured time field (default @timestamp) >= this value. Supports RFC3339 (e.g. '2024-01-01T00:00:00Z')\\, relative to now (e.g. 'now'\\, 'now-1h'\\, 'now-30m')\\, or Unix ms (e.g. '1738519200000')"`
	EndTime       string         `json:"endTime,omitempty" jsonschema:"description=Optionally\\, the end time. Filters results to documents with the configured time field (default @timestamp) <= this value. Supports RFC3339 (e.g. '2024-01-01T23:59:59Z')\\, relative to now (e.g. 'now'\\, 'now-1h')\\, or Unix ms (e.g. '1738522800000')"`
	Aggs          map[string]any `json:"aggs,omitempty" jsonschema:"description=Optionally\\, an Elasticsearch aggregations object to run over all documents matching the query and time range\\, e.g. {\"by_host\": {\"terms\": {\"field\": \"host.keyword\"\\, \"size\": 10}}}"`
	Limit         int            `json:"limit,omitempty" jsonschema:"description=Optionally\\, the maximum number of documents to return (max: 100\\, default: 10\\, or 0 with aggs)"`
	Format        string         `json:"format,omitempty" jsonschema:"enum=full,enum=compact,description=Output format: 'full' (default) returns whole documents; 'compact' returns only the timestamp and the log message and level fields configured on the datasource (message defaults to 'message')"`
	Fields        []string       `json:"fields,omitempty" jsonschema:"description=Optionally\\, the source fields to return\\, dotted for nested ones (e.g. 'kubernetes.pod_name'). 'full' keeps only these; 'compact' adds them"`
}

// handleQueryElasticsearch returns a list of documents, or an
// ElasticsearchAggregationResult when the call has aggregations.
func handleQueryElasticsearch(ctx context.Context, args QueryElasticsearchParams) (any, error) {
	if len(args.Aggs) > 0 {
		return aggregateElasticsearch(ctx, args)
	}
	return queryElasticsearch(ctx, args)
}

// queryElasticsearch executes a search query against an Elasticsearch or OpenSearch datasource
func queryElasticsearch(ctx context.Context, args QueryElasticsearchParams) ([]ElasticsearchDocument, error) {
	backend, startTime, endTime, err := prepareElasticsearchQuery(ctx, args)
	if err != nil {
		return nil, err
	}

	// Apply limit constraints
	limit := args.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}

	docs, err := backend.Search(ctx, args.Index, args.Query, startTime, endTime, min(limit, MaxSearchLimit))
	if err != nil {
		return nil, err
	}
	return formatElasticsearchDocuments(docs, backend.logFields(), args), nil
}

// aggregateElasticsearch runs aggregations against an Elasticsearch or
// OpenSearch datasource. It returns documents only when a limit is given.
func aggregateElasticsearch(ctx context.Context, args QueryElasticsearchParams) (*ElasticsearchAggregationResult, error) {
	backend, startTime, endTime, err := prepareElasticsearchQuery(ctx, args)
	if err != nil {
		return nil, err
	}

	limit := min(max(args.Limit, 0), MaxSearchLimit)
	result, err := backend.Aggregate(ctx, args.Index, args.Query, args.Aggs, startTime, endTime, limit)
	if err != nil {
		return nil, err
	}
	result.Documents = formatElasticsearchDocuments(result.Documents, backend.logFields(), args)
	return result, nil
}

// prepareElasticsearchQuery validates the arguments and resolves the
// datasource's backend and the time range.
func prepareElasticsearchQuery(ctx context.Context, args QueryElasticsearchParams) (backend esBackend, startTime, endTime time.Time, err error) {
	switch elasticsearchFormat(args) {
	case "", "full", "compact":
	default:
		return nil, startTime, endTime, fmt.Errorf("invalid format %q: must be 'full' or 'compact'", args.Format)
	}

	backend, err = esBackendForDatasource(ctx, args.DatasourceUID)
	if err != nil {
		return nil, startTime, endTime, fmt.Errorf("getting backend: %w", err)
	}

	startTime, err = parseStartTime(args.StartTime)
	if err != nil {
		return nil, startTime, endTime, fmt.Errorf("parsing start time: %w", err)
	}

	endTime, err = parseEndTime(args.EndTime)
	if err != nil {
		return nil, startTime, endTime, fmt.Errorf("parsing end time: %w", err)
	}
	return backend, startTime, endTime, nil
}

func elasticsearchFormat(args QueryElasticsearchParams) string {
	return strings.ToLower(strings.TrimSpace(args.Format))
}

// formatElasticsearchDocuments reduces documents to the requested format and fields.
func formatElasticsearchDocuments(docs []ElasticsearchDocument, logs esLogFields, args QueryElasticsearchParams) []ElasticsearchDocument {
	compact := elasticsearchFormat(args) == "compact"
	fields := args.Fields
	if compact {
		fields = append(logs.names(), fields...)
	} else if len(fields) == 0 {
		return docs
	}
	for i := range docs {
		docs[i].Source = selectSourceFields(docs[i].Source, fields)
		if compact {
			// Compact results hold the timestamp and the selected source fields.
			docs[i].Index, docs[i].ID, docs[i].Score, docs[i].Fields = "", "", nil, nil
		}
	}
	return docs
}

// QueryElasticsearch is a tool for querying Elasticsearch and OpenSearch datasources
var QueryElasticsearch = mcpgrafana.MustTool(
	"query_elasticsearch",
	"Executes a search query against an Elasticsearch or OpenSearch datasource and retrieves matching documents. Supports Lucene query syntax (e.g., 'status:200 AND host:server1') and Query DSL JSON for both Elasticsearch and OpenSearch. Returns a list of documents with their index, ID, source fields, and optional score. For counts, top values or histograms, pass `aggs`, which returns an object with the raw `aggregations` response, any `documents` asked for with `limit`, and `warnings` if the results may be incomplete. Use this to search logs, metrics, or any indexed data stored in Elasticsearch or OpenSearch. Defaults to 10 results and sorts by @timestamp in descending order (newest first). For log searches, use `format` 'compact' or `fields` to shrink the response.",
	handleQueryElasticsearch,
	mcpgrafana.WithTitleAnnotation("Query Elasticsearch"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)
