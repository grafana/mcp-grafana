package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

const (
	// DefaultSearchLimit is the default number of documents to return if not specified
	DefaultSearchLimit = 10

	// MaxSearchLimit is the maximum number of documents that can be requested
	MaxSearchLimit = 100

	// Default time field to use when not configured explicitly in a datasource
	defaultTimeField = "@timestamp"

	// Default log message field to use when not configured explicitly in a datasource
	defaultLogMessageField = "message"

	elasticsearchDatasourceType = "elasticsearch"
	openSearchDatasourceType    = "grafana-opensearch-datasource"
)

// ElasticsearchDocument represents a single document from search results.
// Index and ID are empty in compact results.
type ElasticsearchDocument struct {
	Index     string                 `json:"_index,omitempty"`
	ID        string                 `json:"_id,omitempty"`
	Score     *float64               `json:"_score,omitempty"`
	Source    map[string]interface{} `json:"_source"`
	Fields    map[string]interface{} `json:"fields,omitempty"`
	Timestamp string                 `json:"timestamp,omitempty"`
}

// ElasticsearchAggregationResult is the result of a search with aggregations.
type ElasticsearchAggregationResult struct {
	// Aggregations is the aggregations object of the search response, unchanged.
	Aggregations json.RawMessage `json:"aggregations"`
	// Documents holds matching documents, if any were asked for.
	Documents []ElasticsearchDocument `json:"documents,omitempty"`
	// Warnings says why the aggregations may not cover all matching documents.
	Warnings []string `json:"warnings,omitempty"`
}

// esBackend abstracts the differences between Elasticsearch and OpenSearch
// datasource types, which both support Lucene query syntax.
type esBackend interface {
	// Search executes a search query and returns matching documents.
	Search(ctx context.Context, index, query string, startTime, endTime time.Time, limit int) ([]ElasticsearchDocument, error)
	// Aggregate runs aggregations over the documents matching a search query,
	// and returns up to limit of those documents too.
	Aggregate(ctx context.Context, index, query string, aggs map[string]any, startTime, endTime time.Time, limit int) (*ElasticsearchAggregationResult, error)
	// logFields returns the log message and level fields configured on the datasource.
	logFields() esLogFields
}

// esLogFields names the source fields that hold a log line's message and
// level, as configured on the datasource for the logs view in Explore.
type esLogFields struct {
	message string
	level   string
}

// names returns the configured field names, skipping unset ones.
func (f esLogFields) names() []string {
	var names []string
	for _, name := range []string{f.message, f.level} {
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// esBackendForDatasource looks up the datasource type and returns the appropriate backend.
func esBackendForDatasource(ctx context.Context, uid string) (esBackend, error) {
	ds, err := datasource.ByUID(ctx, uid)
	if err != nil {
		return nil, err
	}

	switch ds.Type {
	case elasticsearchDatasourceType:
		return newElasticsearchBackend(ctx, ds)
	case openSearchDatasourceType:
		return newOpenSearchBackend(ctx, ds)
	default:
		return nil, fmt.Errorf("datasource %s is of type %s, not elasticsearch or opensearch", uid, ds.Type)
	}
}

// timeFieldFromDataSource reads the configured time field from datasource jsonData.
func timeFieldFromDataSource(ds *models.DataSource) string {
	if ds == nil {
		return defaultTimeField
	}
	jsonData, ok := ds.JSONData.(map[string]interface{})
	if !ok {
		return defaultTimeField
	}
	if tf, ok := jsonData["timeField"].(string); ok && tf != "" {
		return tf
	}
	return defaultTimeField
}

// logFieldsFromDataSource reads the configured log message and level fields
// from datasource jsonData. The message field defaults to "message"; the
// level field has no default.
func logFieldsFromDataSource(ds *models.DataSource) esLogFields {
	fields := esLogFields{message: defaultLogMessageField}
	if ds == nil {
		return fields
	}
	jsonData, ok := ds.JSONData.(map[string]interface{})
	if !ok {
		return fields
	}
	if f, ok := jsonData["logMessageField"].(string); ok && f != "" {
		fields.message = f
	}
	if f, ok := jsonData["logLevelField"].(string); ok {
		fields.level = f
	}
	return fields
}

// selectSourceFields returns the given fields of a document's source, keyed
// by the requested name. A name with dots matches a key of that name or a
// path through nested objects, so "kubernetes.pod_name" finds both
// {"kubernetes.pod_name": ...} and {"kubernetes": {"pod_name": ...}}. Values
// found in the objects of an array are collected into one array, as
// Elasticsearch's fields API returns them. Fields the document doesn't have
// are left out.
func selectSourceFields(source map[string]interface{}, fields []string) map[string]interface{} {
	selected := make(map[string]interface{}, len(fields))
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		if v, ok := lookupSourceField(source, field); ok {
			selected[field] = v
		}
	}
	return selected
}

func lookupSourceField(source map[string]interface{}, field string) (interface{}, bool) {
	if v, ok := source[field]; ok {
		return v, true
	}
	for i := strings.IndexByte(field, '.'); i >= 0; {
		if v, ok := lookupNestedField(source[field[:i]], field[i+1:]); ok {
			return v, true
		}
		next := strings.IndexByte(field[i+1:], '.')
		if next < 0 {
			break
		}
		i += next + 1
	}
	return nil, false
}

// lookupNestedField looks a field up in a nested object, or in every object
// of an array, flattening the values found there into one array.
func lookupNestedField(value interface{}, field string) (interface{}, bool) {
	switch v := value.(type) {
	case map[string]interface{}:
		return lookupSourceField(v, field)
	case []interface{}:
		var values []interface{}
		for _, item := range v {
			found, ok := lookupNestedField(item, field)
			if !ok {
				continue
			}
			if arr, isArr := found.([]interface{}); isArr {
				values = append(values, arr...)
			} else {
				values = append(values, found)
			}
		}
		return values, len(values) > 0
	}
	return nil, false
}

// elasticsearchBackend handles queries to an Elasticsearch datasource. Queries
// go through Grafana's /api/ds/query endpoint, and so through its query
// service, when the installed plugin supports them there; otherwise they go
// through the datasource proxy.
type elasticsearchBackend struct {
	httpClient *http.Client
	baseURL    string
	grafanaURL string
	dsUID      string
	timeField  string
	logs       esLogFields
	// luceneViaDSQuery and dslViaDSQuery record whether the plugin honours
	// the per-query index (12.6.0) and accepts raw DSL queries without a
	// feature toggle (12.7.0) on /api/ds/query.
	luceneViaDSQuery bool
	dslViaDSQuery    bool
}

func newElasticsearchBackend(ctx context.Context, ds *models.DataSource) (*elasticsearchBackend, error) {
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	grafanaURL := strings.TrimRight(cfg.URL, "/")
	proxyURL := fmt.Sprintf("%s/api/datasources/proxy/uid/%s", grafanaURL, ds.UID)

	transport, err := mcpgrafana.BuildTransport(&cfg, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create custom transport: %w", err)
	}

	client := &http.Client{
		Transport:     transport,
		CheckRedirect: refuseRedirect,
	}

	major, minor := elasticsearchPluginVersion(ctx, client, grafanaURL)
	return &elasticsearchBackend{
		httpClient:       client,
		baseURL:          proxyURL,
		grafanaURL:       grafanaURL,
		dsUID:            ds.UID,
		timeField:        timeFieldFromDataSource(ds),
		logs:             logFieldsFromDataSource(ds),
		luceneViaDSQuery: major > 12 || major == 12 && minor >= 6,
		dslViaDSQuery:    major > 12 || major == 12 && minor >= 7,
	}, nil
}

func (b *elasticsearchBackend) logFields() esLogFields {
	return b.logs
}

// esPluginVersions caches elasticsearchPluginVersion results per Grafana
// instance and credential (see datasource.ScopedKey). Lookups that fail are
// cached briefly so they don't add a round trip to every call.
var esPluginVersions sync.Map

type esPluginVersion struct {
	major, minor int
	expires      time.Time
}

const (
	esPluginVersionTTL       = time.Hour
	esPluginVersionFailedTTL = time.Minute
	esPluginVersionTimeout   = 10 * time.Second
)

// elasticsearchPluginVersion returns the major and minor version of the
// installed Elasticsearch plugin. Grafana up to 12.4 bundles the plugin with
// the Grafana version, so those report versions below 12.6 too. If the
// version can't be read, the plugin is assumed to be new enough, so a token
// without access to the settings gets Grafana's error from /api/ds/query
// rather than a silent fallback to the proxy.
func elasticsearchPluginVersion(ctx context.Context, client *http.Client, grafanaURL string) (major, minor int) {
	key := datasource.ScopedKey(ctx, "es-plugin-version", "")
	if v, ok := esPluginVersions.Load(key); ok && time.Now().Before(v.(esPluginVersion).expires) {
		return v.(esPluginVersion).major, v.(esPluginVersion).minor
	}
	lookupCtx, cancel := context.WithTimeout(ctx, esPluginVersionTimeout)
	defer cancel()
	major, minor, ok := fetchElasticsearchPluginVersion(lookupCtx, client, grafanaURL)
	if !ok {
		major, minor = math.MaxInt, 0
	}
	if ctx.Err() != nil {
		// The caller gave up, which says nothing about the lookup for others.
		return major, minor
	}
	ttl := esPluginVersionTTL
	if !ok {
		ttl = esPluginVersionFailedTTL
	}
	esPluginVersions.Store(key, esPluginVersion{major: major, minor: minor, expires: time.Now().Add(ttl)})
	return major, minor
}

// fetchElasticsearchPluginVersion reads the plugin version from Grafana.
// ok is false when the settings can't be read; a version that doesn't parse,
// such as the empty one Grafana 8 reports, is a successful zero result.
func fetchElasticsearchPluginVersion(ctx context.Context, client *http.Client, grafanaURL string) (major, minor int, ok bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, grafanaURL+"/api/plugins/"+elasticsearchDatasourceType+"/settings", nil)
	if err != nil {
		return 0, 0, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	var settings struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&settings) != nil {
		return 0, 0, false
	}
	if _, err := fmt.Sscanf(settings.Info.Version, "%d.%d", &major, &minor); err != nil {
		return 0, 0, true
	}
	return major, minor, true
}

// elasticsearchResponse represents a generic Elasticsearch search response
type elasticsearchResponse struct {
	Took     int                    `json:"took"`
	TimedOut bool                   `json:"timed_out"`
	Status   int                    `json:"status"`
	Error    interface{}            `json:"error,omitempty"`
	Shards   map[string]interface{} `json:"_shards"`
	Hits     struct {
		Total struct {
			Value    int    `json:"value"`
			Relation string `json:"relation"`
		} `json:"total"`
		MaxScore *float64                 `json:"max_score"`
		Hits     []map[string]interface{} `json:"hits"`
	} `json:"hits"`
	Aggregations json.RawMessage `json:"aggregations,omitempty"`
}

// msearchResponse represents the response from Elasticsearch _msearch API
type msearchResponse struct {
	Took      int                     `json:"took"`
	Responses []elasticsearchResponse `json:"responses"`
}

// Search performs a search query against Elasticsearch using the _msearch API.
// Grafana's datasource proxy only allows POST requests to /_msearch for Elasticsearch.
func (b *elasticsearchBackend) Search(ctx context.Context, index, query string, startTime, endTime time.Time, limit int) ([]ElasticsearchDocument, error) {
	sq := esSearchQuery{
		query:     query,
		startTime: startTime,
		endTime:   endTime,
		size:      limit,
		timeField: b.timeField,
	}
	isDSL := json.Unmarshal([]byte(query), &map[string]interface{}{}) == nil
	if isDSL && b.dslViaDSQuery || !isDSL && b.luceneViaDSQuery {
		return b.searchViaDSQuery(ctx, index, sq, isDSL)
	}
	docs, err := executeMSearch(ctx, b.httpClient, buildURL(b.baseURL, "/_msearch"), index, sq.build(), b.timeField)
	if err != nil {
		return nil, err
	}
	fillTimestamps(docs, b.timeField)
	return docs, nil
}

// fillTimestamps sets the timestamp of documents whose time field is a nested
// path or holds an array of values.
func fillTimestamps(docs []ElasticsearchDocument, timeField string) {
	for i := range docs {
		if docs[i].Timestamp == "" {
			docs[i].Timestamp = sourceTimestamp(docs[i].Source, timeField)
		}
	}
}

// Aggregate runs aggregations through the plugin's _msearch resource handler.
// On /api/ds/query the plugin rebuilds the aggregations from the types it
// knows and returns them as metric frames, which drops the others.
func (b *elasticsearchBackend) Aggregate(ctx context.Context, index, query string, aggs map[string]any, startTime, endTime time.Time, limit int) (*ElasticsearchAggregationResult, error) {
	result, err := aggregateViaResource(ctx, b.httpClient, msearchResourceURL(b.grafanaURL, b.dsUID), index, esSearchQuery{
		query:     query,
		aggs:      aggs,
		startTime: startTime,
		endTime:   endTime,
		size:      limit,
		timeField: b.timeField,
	})
	if err != nil {
		return nil, fmt.Errorf("querying Elasticsearch: %w", err)
	}
	return result, nil
}

// msearchResourceURL returns the URL of a datasource plugin's _msearch
// resource handler, which forwards the request with the datasource's own
// authentication.
func msearchResourceURL(grafanaURL, dsUID string) string {
	return grafanaURL + "/api/datasources/uid/" + url.PathEscape(dsUID) + "/resources/_msearch"
}

// aggregateViaResource runs a search with aggregations through a plugin's
// _msearch resource handler.
func aggregateViaResource(ctx context.Context, client *http.Client, msearchURL, index string, sq esSearchQuery) (*ElasticsearchAggregationResult, error) {
	// An index of the pattern may lack the time field, or map it with a
	// format that doesn't accept RFC3339.
	sq.sortUnmappedType = "boolean"
	sq.rangeEpochMillis = true
	resp, err := doMSearch(ctx, client, msearchURL, index, sq.build(), rawDocumentResponseLimit)
	if err != nil {
		return nil, err
	}

	result := &ElasticsearchAggregationResult{
		Aggregations: resp.Aggregations,
		Documents:    hitsToDocuments(resp.Hits.Hits, sq.timeField),
		Warnings:     resp.warnings(),
	}
	fillTimestamps(result.Documents, sq.timeField)
	return result, nil
}

// warnings lists the reasons why a successful response may not cover all
// matching documents.
func (r *elasticsearchResponse) warnings() []string {
	var warnings []string
	total, hasTotal := r.Shards["total"].(float64)
	if hasTotal && total == 0 {
		warnings = append(warnings, "no index matched the requested index pattern")
	}
	if failed, _ := r.Shards["failed"].(float64); failed > 0 {
		warnings = append(warnings, fmt.Sprintf("%.0f of %.0f shards failed, so the results are partial", failed, total))
	}
	if r.TimedOut {
		warnings = append(warnings, "the search timed out, so the results are partial")
	}
	return warnings
}

// searchViaDSQuery runs a raw_document query through Grafana's /api/ds/query
// endpoint. Query DSL is sent as a raw DSL query holding the same search body
// the proxy path sends; the plugin uses that body verbatim.
func (b *elasticsearchBackend) searchViaDSQuery(ctx context.Context, index string, sq esSearchQuery, isDSL bool) ([]ElasticsearchDocument, error) {
	from, to := sq.startTime, sq.endTime
	if to.IsZero() {
		to = time.Now()
	}
	if from.IsZero() {
		from = to.Add(-10 * 365 * 24 * time.Hour)
	}

	q := map[string]interface{}{
		"refId":      "A",
		"datasource": map[string]string{"uid": b.dsUID, "type": elasticsearchDatasourceType},
		"index":      index,
		"query":      sq.query,
		"metrics": []map[string]interface{}{
			{"id": "1", "type": "raw_document", "settings": map[string]string{"size": strconv.Itoa(sq.size)}},
		},
		"bucketAggs": []interface{}{},
	}
	if isDSL {
		body, err := json.Marshal(sq.build())
		if err != nil {
			return nil, fmt.Errorf("marshalling query: %w", err)
		}
		q["queryType"] = "dsl"
		q["query"] = string(body)
	}

	resp, err := doDSQueryWithLimit(ctx, b.httpClient, b.grafanaURL, dsQueryPayload(from, to, q), rawDocumentResponseLimit)
	if err != nil {
		return nil, fmt.Errorf("querying Elasticsearch: %w", err)
	}
	r, ok := resp.Responses["A"]
	if !ok {
		return nil, fmt.Errorf("no result found for refId A")
	}
	if r.Error != nil {
		return nil, fmt.Errorf("elasticsearch query error: %s", r.Error.Error())
	}
	docs, err := framesToDocuments(r.Frames, b.timeField, true)
	if err != nil {
		return nil, err
	}
	for i := range docs {
		// The plugin adds the hit's sort values (always an array) and
		// highlight (null, as we never ask for highlighting) next to the
		// source fields, and source fields of the same name overwrite them.
		// So only values of that shape can be the plugin's. ponytail: a source
		// field that is an array named sort or null named highlight is
		// dropped too; the frame can't tell them apart.
		if _, ok := docs[i].Source["sort"].([]interface{}); ok {
			delete(docs[i].Source, "sort")
		}
		if v, ok := docs[i].Source["highlight"]; ok && v == nil {
			delete(docs[i].Source, "highlight")
		}
	}
	return docs, nil
}

// sourceTimestamp formats the value of a document's time field, which may be
// a nested path such as "event.created" and may hold an array of values, of
// which the first is used.
func sourceTimestamp(source map[string]interface{}, timeField string) string {
	v, _ := lookupSourceField(source, timeField)
	if arr, ok := v.([]interface{}); ok {
		if len(arr) == 0 {
			return ""
		}
		v = arr[0]
	}
	return esTimestamp(v)
}

// esTimestamp formats a document's time field value: strings are kept as
// they are, and epoch milliseconds become RFC3339.
func esTimestamp(v interface{}) string {
	switch ts := v.(type) {
	case string:
		return ts
	case float64:
		return time.UnixMilli(int64(ts)).UTC().Format(time.RFC3339Nano)
	}
	return ""
}

// executeMSearch runs an Elasticsearch-compatible _msearch request and converts hits to documents.
func executeMSearch(ctx context.Context, client *http.Client, url string, index string,
	searchQuery map[string]interface{}, timeField string) ([]ElasticsearchDocument, error) {
	return executeMSearchWithLimit(ctx, client, url, index, searchQuery, timeField, defaultResponseLimitBytes)
}

// executeMSearchWithLimit is like executeMSearch but allows overriding the response size limit.
func executeMSearchWithLimit(ctx context.Context, client *http.Client, url string, index string,
	searchQuery map[string]interface{}, timeField string, responseLimit int64) ([]ElasticsearchDocument, error) {
	resp, err := doMSearch(ctx, client, url, index, searchQuery, responseLimit)
	if err != nil {
		return nil, err
	}
	return hitsToDocuments(resp.Hits.Hits, timeField), nil
}

// doMSearch runs a single search through an Elasticsearch-compatible _msearch endpoint.
func doMSearch(ctx context.Context, client *http.Client, url string, index string,
	searchQuery map[string]interface{}, responseLimit int64) (*elasticsearchResponse, error) {
	header := map[string]interface{}{
		"index":              index,
		"ignore_unavailable": true,
	}
	headerBytes, err := json.Marshal(header)
	if err != nil {
		return nil, fmt.Errorf("marshalling header: %w", err)
	}

	queryBytes, err := json.Marshal(searchQuery)
	if err != nil {
		return nil, fmt.Errorf("marshalling query: %w", err)
	}

	// NDJSON format: each JSON object on its own line, ending with newline
	var payload bytes.Buffer
	payload.Write(headerBytes)
	payload.WriteByte('\n')
	payload.Write(queryBytes)
	payload.WriteByte('\n')

	req, err := http.NewRequestWithContext(ctx, "POST", url, &payload)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-ndjson")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("elasticsearch API returned status code %d: %s", resp.StatusCode, string(bodyBytes))
	}

	bodyBytes, err := readResponseBody(resp.Body, responseLimit)
	if err != nil {
		return nil, fmt.Errorf("reading response body: %w", err)
	}

	var msearchResp msearchResponse
	if err := json.Unmarshal(bodyBytes, &msearchResp); err != nil {
		return nil, fmt.Errorf("unmarshaling response: %w", err)
	}

	if len(msearchResp.Responses) == 0 {
		return nil, fmt.Errorf("no responses returned from _msearch")
	}

	esResp := &msearchResp.Responses[0]
	if esResp.Error != nil {
		return nil, fmt.Errorf("elasticsearch query error: %v", esResp.Error)
	}

	return esResp, nil
}

// hitsToDocuments converts the hits of a search response to documents.
func hitsToDocuments(hits []map[string]interface{}, timeField string) []ElasticsearchDocument {
	documents := make([]ElasticsearchDocument, 0, len(hits))
	for _, hit := range hits {
		doc := ElasticsearchDocument{
			Source: make(map[string]interface{}),
		}

		if index, ok := hit["_index"].(string); ok {
			doc.Index = index
		}
		if id, ok := hit["_id"].(string); ok {
			doc.ID = id
		}
		if score, ok := hit["_score"].(float64); ok {
			doc.Score = &score
		}
		if source, ok := hit["_source"].(map[string]interface{}); ok {
			doc.Source = source
			doc.Timestamp = esTimestamp(source[timeField])
		}
		if fields, ok := hit["fields"].(map[string]interface{}); ok {
			doc.Fields = fields
		}

		documents = append(documents, doc)
	}

	return documents
}

// esSearchQuery collects fields to build an Elasticsearch query DSL JSON
type esSearchQuery struct {
	query     string
	aggs      map[string]any
	startTime time.Time
	endTime   time.Time
	size      int
	timeField string
	// sortFormat optionally sets the "format" on the time field sort clause,
	// e.g. "epoch_nanos_int" for Quickwit nanosecond timestamps.
	sortFormat string
	// sortUnmappedType optionally sets the "unmapped_type" on the time field
	// sort clause, so an index of the pattern without the time field doesn't
	// fail its shard, e.g. "boolean" as the OpenSearch plugin does.
	sortUnmappedType string
	// rangeEpochMillis sends the time range as epoch milliseconds with
	// "format": "epoch_millis", whatever format the time field is mapped with.
	rangeEpochMillis bool
}

// build constructs the Elasticsearch query DSL JSON
func (q esSearchQuery) build() map[string]interface{} {
	esQuery := map[string]interface{}{
		"size": q.size,
		"sort": []map[string]interface{}{
			{
				q.timeField: q.buildSortField(),
			},
		},
		"query": q.buildQueryClause(),
	}
	if len(q.aggs) > 0 {
		esQuery["aggs"] = q.aggs
	}

	return esQuery
}

func (q esSearchQuery) buildSortField() map[string]string {
	sortField := map[string]string{
		"order": "desc",
	}
	if q.sortFormat != "" {
		sortField["format"] = q.sortFormat
	}
	if q.sortUnmappedType != "" {
		sortField["unmapped_type"] = q.sortUnmappedType
	}
	return sortField
}

func (q esSearchQuery) buildQueryClause() map[string]interface{} {
	if q.startTime.IsZero() && q.endTime.IsZero() && q.query == "" {
		return map[string]interface{}{
			"match_all": map[string]interface{}{},
		}
	}

	mustClauses := []map[string]interface{}{}

	if rangeClause := q.buildRangeClause(); rangeClause != nil {
		mustClauses = append(mustClauses, rangeClause)
	}

	if q.query != "" {
		var parsedQuery map[string]interface{}
		var textClause map[string]interface{}
		if err := json.Unmarshal([]byte(q.query), &parsedQuery); err == nil {
			textClause = parsedQuery
		} else {
			textClause = map[string]interface{}{
				"query_string": map[string]interface{}{
					"query": q.query,
				},
			}
		}
		if len(mustClauses) == 0 {
			return textClause
		}
		mustClauses = append(mustClauses, textClause)
	}

	return map[string]interface{}{
		"bool": map[string]interface{}{
			"must": mustClauses,
		},
	}
}

func (q esSearchQuery) buildRangeClause() map[string]interface{} {
	if q.startTime.IsZero() && q.endTime.IsZero() {
		return nil
	}
	bound := func(t time.Time) interface{} { return t.Format(time.RFC3339) }
	if q.rangeEpochMillis {
		bound = func(t time.Time) interface{} { return t.UnixMilli() }
	}
	rangeQuery := map[string]interface{}{}
	if !q.startTime.IsZero() {
		rangeQuery["gte"] = bound(q.startTime)
	}
	if !q.endTime.IsZero() {
		rangeQuery["lte"] = bound(q.endTime)
	}
	if q.rangeEpochMillis {
		rangeQuery["format"] = "epoch_millis"
	}
	return map[string]interface{}{
		"range": map[string]interface{}{
			q.timeField: rangeQuery,
		},
	}
}
