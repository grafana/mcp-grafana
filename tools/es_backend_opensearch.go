package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// openSearchBackend handles queries to an OpenSearch datasource via the
// Grafana /api/ds/query endpoint, which routes through the OpenSearch
// plugin backend. This ensures proper authentication (including AWS SigV4).
// Query DSL, which that query model can't express, goes through the plugin's
// _msearch resource handler instead; see searchViaResource.
type openSearchBackend struct {
	httpClient      *http.Client
	baseURL         string
	datasourceUID   string
	configuredIndex string
	// interval is the datasource's index interval, set when its index
	// pattern is time-based, e.g. "Daily" for [logstash-]YYYY.MM.DD.
	interval  string
	timeField string
	logs      esLogFields
}

func newOpenSearchBackend(ctx context.Context, ds *models.DataSource) (*openSearchBackend, error) {
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	baseURL := strings.TrimRight(cfg.URL, "/")

	transport, err := mcpgrafana.BuildTransport(&cfg, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create transport: %w", err)
	}

	client := &http.Client{
		Transport:     transport,
		Timeout:       cfg.TimeoutOr(mcpgrafana.DefaultGrafanaClientTimeout),
		CheckRedirect: refuseRedirect,
	}

	// The OpenSearch plugin stores the index pattern in jsonData.database,
	// not in the top-level database field.
	configuredIndex, interval := "", ""
	if jsonData, ok := ds.JSONData.(map[string]interface{}); ok {
		if db, ok := jsonData["database"].(string); ok {
			configuredIndex = db
		}
		if iv, ok := jsonData["interval"].(string); ok {
			interval = iv
		}
	}

	return &openSearchBackend{
		httpClient:      client,
		baseURL:         baseURL,
		datasourceUID:   ds.UID,
		configuredIndex: configuredIndex,
		interval:        interval,
		timeField:       timeFieldFromDataSource(ds),
		logs:            logFieldsFromDataSource(ds),
	}, nil
}

func (b *openSearchBackend) logFields() esLogFields {
	return b.logs
}

// indexMatchesPattern reports whether the given index is compatible with the
// datasource's configured index pattern. It handles simple wildcard patterns
// (e.g., "logs-*") using path.Match semantics.
func indexMatchesPattern(pattern, index string) bool {
	if pattern == "" || pattern == index {
		return true
	}
	matched, err := path.Match(pattern, index)
	if err == nil && matched {
		return true
	}
	// If the user's index is itself a pattern (contains wildcards), check
	// whether the non-wildcard prefix matches the configured pattern's prefix.
	// e.g., configured="logs-*", user="logs-2024*" -> compatible.
	patternPrefix := strings.TrimRight(pattern, "*?")
	indexPrefix := strings.TrimRight(index, "*?")
	return strings.HasPrefix(indexPrefix, patternPrefix)
}

// acceptsIndex reports whether index is compatible with the configured index.
// A time-based pattern is matched as the glob of the indices it expands to.
func (b *openSearchBackend) acceptsIndex(index string) bool {
	if b.configuredIndex == "" || index == b.configuredIndex {
		return true
	}
	pattern := b.configuredIndex
	if b.interval != "" {
		pattern = timeIndexGlob(pattern)
	}
	return indexMatchesPattern(pattern, index)
}

// checkIndex validates the requested index against the datasource's configured
// index pattern. Searches always run on the configured index, so requests for
// incompatible indices would silently return no results.
func (b *openSearchBackend) checkIndex(index string) error {
	if !b.acceptsIndex(index) {
		return fmt.Errorf("the requested index %q is not compatible with this datasource's configured index pattern %q; use an index that matches the pattern or choose a different datasource", index, b.configuredIndex)
	}
	return nil
}

// timeIndexGlob turns a time-based index pattern into a glob, as the plugin's
// GetPPLIndex does: "[logstash-]YYYY.MM.DD" -> "logstash-*", "YYYY.MM[-app]" -> "*-app".
// Bracketed parts are literal; each run of date tokens becomes "*".
func timeIndexGlob(pattern string) string {
	var glob strings.Builder
	for pattern != "" {
		if pattern[0] == '[' {
			end := strings.IndexByte(pattern, ']')
			if end < 0 {
				end = len(pattern)
			}
			glob.WriteString(pattern[1:end])
			pattern = pattern[min(end+1, len(pattern)):]
			continue
		}
		glob.WriteByte('*')
		next := strings.IndexByte(pattern, '[')
		if next < 0 {
			break
		}
		pattern = pattern[next:]
	}
	return glob.String()
}

// Search executes a search query against an OpenSearch datasource using
// the Grafana /api/ds/query endpoint with the OpenSearch plugin's query model.
func (b *openSearchBackend) Search(ctx context.Context, index, query string, startTime, endTime time.Time, limit int) ([]ElasticsearchDocument, error) {
	if err := b.checkIndex(index); err != nil {
		return nil, err
	}

	if isQueryDSL(query) {
		return b.searchViaResource(ctx, query, startTime, endTime, limit)
	}

	// Determine time range
	from := time.Now().Add(-10 * 365 * 24 * time.Hour) // Default: 10 years ago
	if !startTime.IsZero() {
		from = startTime
	}
	to := time.Now()
	if !endTime.IsZero() {
		to = endTime
	}

	// Use the user's query as-is. The OpenSearch plugin searches within the
	// datasource's configured index pattern, which we've already validated above.
	luceneQuery := query
	if luceneQuery == "" {
		luceneQuery = "*"
	}

	// Build the /api/ds/query payload using the OpenSearch plugin's query model
	payload := dsQueryPayload(from, to, map[string]interface{}{
		"refId": "A",
		"datasource": map[string]interface{}{
			"uid":  b.datasourceUID,
			"type": openSearchDatasourceType,
		},
		"query":           luceneQuery,
		"queryType":       "lucene",
		"luceneQueryType": "RawDocument",
		"timeField":       b.timeField,
		"metrics": []map[string]interface{}{
			{
				"id":   "1",
				"type": "raw_document",
				"settings": map[string]interface{}{
					"size": strconv.Itoa(limit),
				},
			},
		},
		"bucketAggs": []interface{}{},
		"format":     "table",
	})

	result, err := doDSQueryWithLimit(ctx, b.httpClient, b.baseURL, payload, rawDocumentResponseLimit)
	if err != nil {
		return nil, err
	}

	queryResult, ok := result.Responses["A"]
	if !ok {
		return nil, fmt.Errorf("no result found for refId A")
	}
	if queryResult.Error != nil {
		return nil, fmt.Errorf("opensearch query error: %s", queryResult.Error.Error())
	}

	return framesToDocuments(queryResult.Frames, b.timeField, false)
}

// searchViaResource runs Query DSL through the plugin's _msearch resource
// handler, which forwards the request to OpenSearch with the datasource's
// own authentication. The plugin's /api/ds/query query model has no raw DSL
// mode, so this is the one OpenSearch path that doesn't go through Grafana's
// query service.
//
// /api/ds/query always searches the configured index, whatever index was
// requested. The handler instead forwards the index it is given, and
// indexMatchesPattern only checks that the requested index is compatible with
// the configured one: it accepts a comma-separated list, a cross-cluster
// expression such as logs-*:*, and a wider pattern than an exact name. So the
// search is pinned to the configured index, as on /api/ds/query. The time
// range and sort follow the plugin's own requests.
func (b *openSearchBackend) searchViaResource(ctx context.Context, query string, startTime, endTime time.Time, limit int) ([]ElasticsearchDocument, error) {
	if err := b.checkResourceSearch(); err != nil {
		return nil, fmt.Errorf("query DSL is not supported for %w; use Lucene query syntax", err)
	}

	body := esSearchQuery{
		query:            query,
		startTime:        startTime,
		endTime:          endTime,
		size:             limit,
		timeField:        b.timeField,
		sortUnmappedType: "boolean",
		rangeEpochMillis: true,
	}.build()
	// Results hold whole documents, so the limit is that of /api/ds/query.
	docs, err := executeMSearchWithLimit(ctx, b.httpClient, msearchResourceURL(b.baseURL, b.datasourceUID), b.configuredIndex, body, b.timeField, rawDocumentResponseLimit)
	if err != nil {
		return nil, fmt.Errorf("querying OpenSearch: %w", err)
	}
	fillTimestamps(docs, b.timeField)
	return docs, nil
}

// checkResourceSearch returns an error naming the kind of datasource whose
// configured index the _msearch resource handler can't be pinned to.
func (b *openSearchBackend) checkResourceSearch() error {
	// The plugin expands a time-based pattern such as [logstash-]YYYY.MM.DD
	// into the indices of the time range, which _msearch can't do.
	if b.interval != "" {
		return fmt.Errorf("a datasource with a time-based index pattern (%s, %q)", b.interval, b.configuredIndex)
	}
	// With no configured index there is nothing to pin the search to, and the
	// caller's index would reach whatever the datasource credentials can read.
	if b.configuredIndex == "" {
		return errors.New("a datasource with no configured index")
	}
	return nil
}

// Aggregate runs aggregations through the plugin's _msearch resource handler,
// pinned to the configured index as in searchViaResource.
func (b *openSearchBackend) Aggregate(ctx context.Context, index, query string, aggs map[string]any, startTime, endTime time.Time, limit int) (*ElasticsearchAggregationResult, error) {
	if err := b.checkIndex(index); err != nil {
		return nil, err
	}
	if err := b.checkResourceSearch(); err != nil {
		return nil, fmt.Errorf("aggregations are not supported for %w", err)
	}

	result, err := aggregateViaResource(ctx, b.httpClient, msearchResourceURL(b.baseURL, b.datasourceUID), b.configuredIndex, esSearchQuery{
		query:     query,
		aggs:      aggs,
		startTime: startTime,
		endTime:   endTime,
		size:      limit,
		timeField: b.timeField,
	})
	if err != nil {
		return nil, fmt.Errorf("querying OpenSearch: %w", err)
	}
	return result, nil
}

// rawDocumentResponseLimit caps /api/ds/query responses holding raw_document
// frames, which carry whole documents.
const rawDocumentResponseLimit = 48 * 1024 * 1024

// framesToDocuments converts the OpenSearch plugin's raw_document
// frame response to ElasticsearchDocument objects.
//
// The OpenSearch plugin returns a single frame with one column (named after the refId)
// of type json.RawMessage. Each value in that column is a complete document object
// containing _id, _index, _type, the configured time field (as array), and all source fields.
//
// keepUnderscored keeps unknown `_` prefixed keys as source fields. The
// Elasticsearch plugin adds no metadata keys beyond _id, _index and _type, so
// any other such key is a source field.
func framesToDocuments(frames data.Frames, timeField string, keepUnderscored bool) ([]ElasticsearchDocument, error) {
	if len(frames) == 0 {
		return []ElasticsearchDocument{}, nil
	}

	frame := frames[0]
	if len(frame.Fields) == 0 || frame.Rows() == 0 {
		return []ElasticsearchDocument{}, nil
	}

	rowCount := frame.Rows()
	documents := make([]ElasticsearchDocument, 0, rowCount)

	for i := 0; i < rowCount; i++ {
		rawDoc := frame.At(0, i)

		var docMap map[string]interface{}
		switch v := rawDoc.(type) {
		case json.RawMessage:
			if err := json.Unmarshal(v, &docMap); err != nil {
				continue
			}
		case *json.RawMessage:
			if v == nil {
				continue
			}
			if err := json.Unmarshal(*v, &docMap); err != nil {
				continue
			}
		case map[string]interface{}:
			docMap = v
		default:
			continue
		}

		doc := ElasticsearchDocument{
			Source: make(map[string]interface{}),
		}

		for key, val := range docMap {
			switch key {
			case "_index":
				if s, ok := val.(string); ok {
					doc.Index = s
				}
			case "_id":
				if s, ok := val.(string); ok {
					doc.ID = s
				}
			case "_type":
				// Skip metadata field
			case "_score":
				if f, ok := val.(float64); ok {
					doc.Score = &f
				}
			default:
				if key == timeField {
					// The plugin returns timestamp field as an array like ["2024-01-01T00:00:00Z"]
					if arr, ok := val.([]interface{}); ok && len(arr) > 0 {
						if ts, ok := arr[0].(string); ok {
							doc.Timestamp = ts
							doc.Source[key] = ts
						} else {
							doc.Source[key] = arr[0]
						}
					} else if ts, ok := val.(string); ok {
						doc.Timestamp = ts
						doc.Source[key] = ts
					} else {
						// e.g. epoch milliseconds; keep the value rather than dropping it.
						doc.Source[key] = val
					}
				} else if strings.HasPrefix(key, "_") && !keepUnderscored {
					// Skip unknown `_` prefixed metadata fields
					continue
				} else {
					doc.Source[key] = val
				}
			}
		}
		if doc.Timestamp == "" {
			// The time field holds a number (epoch milliseconds) or is a
			// nested path.
			doc.Timestamp = sourceTimestamp(doc.Source, timeField)
		}

		documents = append(documents, doc)
	}

	return documents, nil
}
