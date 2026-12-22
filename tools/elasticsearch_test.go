//go:build integration

package tools

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestElasticsearchTools(t *testing.T) {
	t.Run("query elasticsearch with match all", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should return at least one document from seeded data")

		// Verify document structure from seeded data
		for _, doc := range result {
			assert.NotEmpty(t, doc.Index, "Document should have an index")
			assert.NotEmpty(t, doc.ID, "Document should have an ID")
			assert.NotNil(t, doc.Source, "Document should have source fields")

			// Seeded documents should have these fields
			assert.Contains(t, doc.Source, "message", "Document should have a message field")
			assert.Contains(t, doc.Source, "level", "Document should have a level field")
			assert.Contains(t, doc.Source, "service", "Document should have a service field")
		}
	})

	t.Run("query elasticsearch with time range", func(t *testing.T) {
		ctx := newTestContext()
		now := time.Now().UTC()
		startTime := now.Add(-24 * time.Hour).Format(time.RFC3339)
		endTime := now.Add(24 * time.Hour).Format(time.RFC3339)

		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "*",
			StartTime:     startTime,
			EndTime:       endTime,
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should return documents within the time range")
	})

	t.Run("query elasticsearch with relative time range", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "*",
			StartTime:     "now-24h",
			EndTime:       "now",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should return documents within the relative time range")
	})

	t.Run("query elasticsearch with time range no results", func(t *testing.T) {
		ctx := newTestContext()
		// Use a time range far in the past that won't match any seeded data
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "*",
			StartTime:     "2020-01-01T00:00:00Z",
			EndTime:       "2020-01-02T00:00:00Z",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Empty results should be an empty slice, not nil")
		assert.Empty(t, result, "Should return no documents for old time range")
	})

	t.Run("query elasticsearch with lucene query", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "level:error",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should find error-level log entries")

		for _, doc := range result {
			level, ok := doc.Source["level"].(string)
			assert.True(t, ok, "level field should be a string")
			assert.Equal(t, "error", level, "All results should have level=error")
		}
	})

	t.Run("query elasticsearch with service filter", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "service:api-gateway",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should find api-gateway log entries")

		for _, doc := range result {
			service, ok := doc.Source["service"].(string)
			assert.True(t, ok, "service field should be a string")
			assert.Equal(t, "api-gateway", service, "All results should have service=api-gateway")
		}
	})

	t.Run("query elasticsearch with no results", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "nonexistent_field:nonexistent_value_123456789",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Empty results should be an empty slice, not nil")
		assert.Empty(t, result, "Should return no documents")
	})

	t.Run("query elasticsearch with nonexistent index", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "nonexistent-index-*",
			Query:         "*",
			Limit:         10,
		})
		// Querying a nonexistent index may return an error or empty results
		// depending on ES configuration; either is acceptable
		if err == nil {
			assert.NotNil(t, result)
			assert.Empty(t, result)
		}
	})

	t.Run("query elasticsearch with invalid datasource", func(t *testing.T) {
		ctx := newTestContext()
		_, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "non-existent-datasource",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         10,
		})
		require.Error(t, err, "Should return error for invalid datasource")
	})

	t.Run("query elasticsearch with wrong datasource type", func(t *testing.T) {
		ctx := newTestContext()
		// Use the Prometheus datasource UID which exists but is not Elasticsearch or OpenSearch
		_, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "prometheus",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         10,
		})
		require.Error(t, err, "Should return error for wrong datasource type")
		assert.Contains(t, err.Error(), "not elasticsearch or opensearch", "Error should mention wrong type")
	})

	t.Run("query elasticsearch respects limit", func(t *testing.T) {
		ctx := newTestContext()
		limit := 3
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         limit,
		})
		require.NoError(t, err)
		assert.NotNil(t, result)
		assert.LessOrEqual(t, len(result), limit, "Should not exceed requested limit")
	})

	t.Run("query elasticsearch with query dsl json", func(t *testing.T) {
		ctx := newTestContext()
		// Use Query DSL JSON to search for error-level logs
		queryDSL := `{"bool":{"must":[{"term":{"level":"error"}}]}}`
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         queryDSL,
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should find error-level documents via Query DSL")

		for _, doc := range result {
			level, ok := doc.Source["level"].(string)
			assert.True(t, ok, "level field should be a string")
			assert.Equal(t, "error", level, "All results should have level=error")
		}
	})

	t.Run("query elasticsearch documents have timestamps", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         5,
		})
		require.NoError(t, err)
		assert.NotEmpty(t, result, "Should return documents")

		for _, doc := range result {
			assert.NotEmpty(t, doc.Timestamp, "Documents with @timestamp should have Timestamp set")
		}
	})

	t.Run("query elasticsearch with custom timeField", func(t *testing.T) {
		ctx := newTestContext()
		now := time.Now().UTC()
		startTime := now.Add(-24 * time.Hour).Format(time.RFC3339)
		endTime := now.Add(24 * time.Hour).Format(time.RFC3339)

		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "elasticsearch-custom-time",
			Index:         "custom-time-logs-*",
			Query:         "*",
			StartTime:     startTime,
			EndTime:       endTime,
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotEmpty(t, result, "Should return documents filtered by custom timestamp field")

		for _, doc := range result {
			assert.NotEmpty(t, doc.Timestamp, "Documents with timestamp field should have Timestamp set")
			assert.Contains(t, doc.Source, "message")
		}
	})
}

func TestOpenSearchViaElasticsearchTools(t *testing.T) {
	t.Run("query opensearch with match all", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should return at least one document from seeded data")

		for _, doc := range result {
			assert.NotNil(t, doc.Source, "Document should have source fields")
			assert.Contains(t, doc.Source, "message", "Document should have a message field")
			assert.Contains(t, doc.Source, "level", "Document should have a level field")
			assert.Contains(t, doc.Source, "service", "Document should have a service field")
		}
	})

	t.Run("query opensearch with time range", func(t *testing.T) {
		ctx := newTestContext()
		now := time.Now().UTC()
		startTime := now.Add(-24 * time.Hour).Format(time.RFC3339)
		endTime := now.Add(24 * time.Hour).Format(time.RFC3339)

		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "*",
			StartTime:     startTime,
			EndTime:       endTime,
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should return documents within the time range")
	})

	t.Run("query opensearch with time range no results", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "*",
			StartTime:     "2020-01-01T00:00:00Z",
			EndTime:       "2020-01-02T00:00:00Z",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Empty results should be an empty slice, not nil")
		assert.Empty(t, result, "Should return no documents for old time range")
	})

	t.Run("query opensearch with lucene query", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "level:error",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should find error-level log entries")

		for _, doc := range result {
			level, ok := doc.Source["level"].(string)
			assert.True(t, ok, "level field should be a string")
			assert.Equal(t, "error", level, "All results should have level=error")
		}
	})

	t.Run("query opensearch with query DSL", func(t *testing.T) {
		ctx := newTestContext()
		// Nested bool filter with a terms set, exists and a range, which
		// Lucene can't express well. Of the seeded documents only the
		// database timeout is an error or warning with status 500 or more.
		dsl := `{"bool":{"filter":[{"terms":{"level":["error","warn"]}},{"exists":{"field":"trace_id"}},{"range":{"status_code":{"gte":500}}}]}}`
		now := time.Now().UTC()
		for name, params := range map[string]QueryElasticsearchParams{
			"without a time range": {},
			"with a time range": {
				StartTime: now.Add(-24 * time.Hour).Format(time.RFC3339),
				EndTime:   now.Add(24 * time.Hour).Format(time.RFC3339),
			},
		} {
			t.Run(name, func(t *testing.T) {
				params.DatasourceUID, params.Index, params.Query = "opensearch", "test-logs-*", dsl
				result, err := queryElasticsearch(ctx, params)
				require.NoError(t, err)
				require.Len(t, result, 1)
				assert.Equal(t, "Database connection timeout after 30s", result[0].Source["message"])
				assert.NotEmpty(t, result[0].Timestamp, "Document should have a timestamp")
			})
		}
	})

	t.Run("query opensearch with query DSL outside the time range", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         `{"match_all":{}}`,
			StartTime:     "2020-01-01T00:00:00Z",
			EndTime:       "2020-01-02T00:00:00Z",
		})
		require.NoError(t, err)
		assert.Empty(t, result)
	})

	t.Run("query opensearch with query DSL stays within the configured index", func(t *testing.T) {
		ctx := newTestContext()
		// The _msearch resource handler forwards the index it is given, so a
		// list that indexMatchesPattern accepts must not reach the other
		// seeded index, custom-time-logs-*.
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*,custom-time-logs-*",
			Query:         `{"match_all":{}}`,
			Limit:         MaxSearchLimit,
		})
		require.NoError(t, err)
		require.NotEmpty(t, result)
		for _, doc := range result {
			assert.True(t, strings.HasPrefix(doc.Index, "test-logs-"), "unexpected index %q", doc.Index)
		}
	})

	t.Run("query opensearch with service filter", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "service:api-gateway",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Should return a result")
		assert.NotEmpty(t, result, "Should find api-gateway log entries")

		for _, doc := range result {
			service, ok := doc.Source["service"].(string)
			assert.True(t, ok, "service field should be a string")
			assert.Equal(t, "api-gateway", service, "All results should have service=api-gateway")
		}
	})

	t.Run("query opensearch with no results", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "nonexistent_field:nonexistent_value_123456789",
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotNil(t, result, "Empty results should be an empty slice, not nil")
		assert.Empty(t, result, "Should return no documents")
	})

	t.Run("query opensearch with nonexistent index", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "nonexistent-index-*",
			Query:         "*",
			Limit:         10,
		})
		if err == nil {
			assert.NotNil(t, result)
			assert.Empty(t, result)
		}
	})

	t.Run("query opensearch respects limit", func(t *testing.T) {
		ctx := newTestContext()
		limit := 3
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         limit,
		})
		require.NoError(t, err)
		assert.NotNil(t, result)
		assert.LessOrEqual(t, len(result), limit, "Should not exceed requested limit")
	})

	t.Run("query opensearch documents have timestamps", func(t *testing.T) {
		ctx := newTestContext()
		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch",
			Index:         "test-logs-*",
			Query:         "*",
			Limit:         5,
		})
		require.NoError(t, err)
		assert.NotEmpty(t, result, "Should return documents")

		for _, doc := range result {
			assert.NotEmpty(t, doc.Timestamp, "Documents with @timestamp should have Timestamp set")
		}
	})

	t.Run("query opensearch with custom timeField", func(t *testing.T) {
		ctx := newTestContext()
		now := time.Now().UTC()
		startTime := now.Add(-24 * time.Hour).Format(time.RFC3339)
		endTime := now.Add(24 * time.Hour).Format(time.RFC3339)

		result, err := queryElasticsearch(ctx, QueryElasticsearchParams{
			DatasourceUID: "opensearch-custom-time",
			Index:         "custom-time-logs-*",
			Query:         "*",
			StartTime:     startTime,
			EndTime:       endTime,
			Limit:         10,
		})
		require.NoError(t, err)
		assert.NotEmpty(t, result, "Should return documents filtered by custom timestamp field")

		for _, doc := range result {
			assert.NotEmpty(t, doc.Timestamp, "Documents with timestamp field should have Timestamp set")
			assert.Contains(t, doc.Source, "message")
		}
	})
}

func TestElasticsearchAggregations(t *testing.T) {
	for _, uid := range []string{"elasticsearch", "opensearch"} {
		for name, query := range map[string]string{
			"lucene": "level:(info OR error)",
			"dsl":    `{"terms":{"level":["info","error"]}}`,
		} {
			t.Run(uid+" "+name, func(t *testing.T) {
				result, err := aggregateElasticsearch(newTestContext(), QueryElasticsearchParams{
					DatasourceUID: uid,
					Index:         "test-logs-*",
					Query:         query,
					StartTime:     "now-24h",
					EndTime:       "now+24h",
					Limit:         1,
					// Sibling aggregations, one of which (range) the plugin's
					// own query model doesn't know.
					Aggs: map[string]any{
						"by_level": map[string]any{
							"terms": map[string]any{"field": "level"},
							"aggs":  map[string]any{"slowest": map[string]any{"max": map[string]any{"field": "duration_ms"}}},
						},
						"by_status": map[string]any{
							"range": map[string]any{"field": "status_code", "ranges": []any{map[string]any{"to": 400}, map[string]any{"from": 400}}},
						},
					},
				})
				require.NoError(t, err)
				assert.Empty(t, result.Warnings)
				assert.Len(t, result.Documents, 1)

				type buckets struct {
					Buckets []struct {
						Key      string `json:"key"`
						DocCount int    `json:"doc_count"`
						Slowest  struct {
							Value float64 `json:"value"`
						} `json:"slowest"`
					} `json:"buckets"`
				}
				var aggs struct {
					ByLevel  buckets `json:"by_level"`
					ByStatus buckets `json:"by_status"`
				}
				require.NoError(t, json.Unmarshal(result.Aggregations, &aggs))
				require.Len(t, aggs.ByLevel.Buckets, 2)
				assert.Equal(t, "info", aggs.ByLevel.Buckets[0].Key)
				assert.Equal(t, 5, aggs.ByLevel.Buckets[0].DocCount)
				assert.Equal(t, "error", aggs.ByLevel.Buckets[1].Key)
				assert.Equal(t, 2, aggs.ByLevel.Buckets[1].DocCount)
				assert.InDelta(t, 30000, aggs.ByLevel.Buckets[1].Slowest.Value, 0.1)
				require.Len(t, aggs.ByStatus.Buckets, 2)
				assert.Equal(t, 7, aggs.ByStatus.Buckets[0].DocCount+aggs.ByStatus.Buckets[1].DocCount)
			})
		}
	}
}
