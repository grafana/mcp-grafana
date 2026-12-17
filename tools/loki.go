package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
)

const (
	// DefaultLokiLogLimit is the default number of log lines to return if not specified
	DefaultLokiLogLimit = 10

	// MaxLokiLogLimit is the maximum number of log lines that can be requested
	MaxLokiLogLimit = 100

	// MaxLokiResponseBytes is the default byte budget for the log entries of one query_loki_logs result.
	MaxLokiResponseBytes = 16 << 10

	// maxLokiLineBytes is the longest log line kept before it is clipped.
	maxLokiLineBytes = 2 << 10
)

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// LabelResponse represents the http json response to a label query
type LabelResponse struct {
	Status string   `json:"status"`
	Data   []string `json:"data,omitempty"`
}

// Stats represents the statistics returned by Loki's index/stats endpoint
type Stats struct {
	Streams int   `json:"streams"`
	Chunks  int   `json:"chunks"`
	Entries int   `json:"entries"`
	Bytes   int64 `json:"bytes"`
}

// patternsAPIResponse represents the raw response from Loki's patterns API
type patternsAPIResponse struct {
	Status string `json:"status"`
	Data   []struct {
		Pattern string     `json:"pattern"`
		Level   string     `json:"level"`
		Samples [][2]int64 `json:"samples"` // [[timestamp, value], ...]
	} `json:"data"`
}

// Pattern represents a detected log pattern with summarized count
type Pattern struct {
	Pattern    string `json:"pattern"`
	TotalCount int64  `json:"totalCount"`
	Level      string `json:"level,omitempty"`
}

// newLokiClient builds the HTTP client used by the native Loki backend.
// Callers are expected to have already resolved the datasource (so the
// existence check happens in lokiBackendForDatasource and isn't repeated
// here); the ds argument is currently unused but kept to mirror the
// prom_backend constructor signature and to leave room for per-datasource
// configuration (e.g. JSONData) without churning the call sites again.
func newLokiClient(ctx context.Context, uid string, _ *models.DataSource) (*Client, error) {
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	grafanaURL := cfg.URL
	resourcesBase, proxyBase := datasourceProxyPaths(uid)
	primaryBase, fallbackBase := proxyBase, resourcesBase
	legacyMode := false
	if numericBase, uidBase, ok := datasource.ProxyBases(ctx, uid); ok {
		// Legacy-compatible routing — see newPrometheusBackend for the full
		// rationale: route through the numeric-id proxy path directly, keeping
		// the uid-based proxy route as the transport-level fallback.
		primaryBase, fallbackBase = numericBase, uidBase
		legacyMode = true
	}
	url := grafanaURL + primaryBase

	transport, err := mcpgrafana.BuildTransport(&cfg, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create custom transport: %w", err)
	}

	// Wrap with fallback transport: try the primary base first, fall back to
	// the alternate for compatibility with different Grafana deployments (see
	// fallback_transport.go for the per-mode retry rules).
	var rt http.RoundTripper
	if legacyMode {
		// Both legacy routes are proxy routes, which expect the full Loki path.
		rt = newLegacyDatasourceFallbackTransport(transport, primaryBase, fallbackBase)
	} else {
		// Grafana's Loki /resources handler prepends /loki/api/v1/ to the path
		// it receives, so the API prefix belongs to the rewritten part:
		// /proxy/uid/{uid}/loki/api/v1/query_range falls back to
		// /resources/query_range, not /resources/loki/api/v1/query_range
		// (which reaches Loki doubled and gets its UI page back).
		rt = newDatasourceFallbackTransport(transport, primaryBase+lokiAPIPathPrefix, fallbackBase)
	}

	client := &http.Client{
		Transport: rt,
	}

	return &Client{
		httpClient: client,
		baseURL:    url,
	}, nil
}

// lokiQuerySource attributes this server's load in Loki's query logs and
// metrics. Proxy requests send it as an X-Query-Tags header; /api/ds/query
// requests send it as the query's supportingQueryType, which Grafana's Loki
// datasource turns into the same header.
const lokiQuerySource = "mcp-grafana"

// lokiQueryTags is sent as the X-Query-Tags header on every Loki proxy request.
const lokiQueryTags = "Source=" + lokiQuerySource

// lokiAPIPathPrefix is the path prefix of every native Loki API route.
const lokiAPIPathPrefix = "/loki/api/v1"

// makeRequest makes an HTTP request to the Loki API and returns the response body
func (c *Client) makeRequest(ctx context.Context, method, urlPath string, params url.Values) ([]byte, error) {
	fullURL := buildURL(c.baseURL, urlPath)

	u, err := url.Parse(fullURL)
	if err != nil {
		return nil, fmt.Errorf("parsing URL: %w", err)
	}

	if params != nil {
		u.RawQuery = params.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	// Tag the request so Loki's query logs and metrics can attribute load to
	// this server (the tags surface as `source` in Loki's query_tags handling).
	req.Header.Set("X-Query-Tags", lokiQueryTags)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request: %w", err)
	}
	defer func() {
		_ = resp.Body.Close() //nolint:errcheck
	}()

	// Check for non-200 status code
	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("loki API returned status code %d: %s", resp.StatusCode, string(bodyBytes))
	}

	// Read the response body with a limit to prevent memory issues
	bodyBytes, err := readResponseBody(resp.Body, defaultResponseLimitBytes)
	if err != nil {
		return nil, fmt.Errorf("reading response body: %w", err)
	}

	// Check if the response is empty
	if len(bodyBytes) == 0 {
		return nil, fmt.Errorf("empty response from Loki API")
	}

	// Trim any whitespace that might cause JSON parsing issues
	return bytes.TrimSpace(bodyBytes), nil
}

// fetchData is a generic method to fetch data from Loki API. matcher, when
// non-empty, is forwarded as the "query" parameter to narrow the label
// search to streams selected by a LogQL stream selector (e.g. `{app="foo"}`),
// per Loki's /labels and /label/<name>/values API. It is also how enforced
// matchers are applied to label enumeration.
func (c *Client) fetchData(ctx context.Context, urlPath, matcher, startRFC3339, endRFC3339 string) ([]string, error) {
	params := url.Values{}
	if matcher != "" {
		params.Add("query", matcher)
	}
	if startRFC3339 != "" {
		params.Add("start", startRFC3339)
	}
	if endRFC3339 != "" {
		params.Add("end", endRFC3339)
	}

	bodyBytes, err := c.makeRequest(ctx, "GET", urlPath, params)
	if err != nil {
		return nil, err
	}

	var labelResponse LabelResponse
	err = json.Unmarshal(bodyBytes, &labelResponse)
	if err != nil {
		return nil, fmt.Errorf("unmarshalling response (content: %s): %w", string(bodyBytes), err)
	}

	if labelResponse.Status != "success" {
		return nil, fmt.Errorf("loki API returned unexpected response format: %s", string(bodyBytes))
	}

	// Check if Data is nil or empty and handle it explicitly
	if labelResponse.Data == nil {
		// Return empty slice instead of nil to avoid potential nil pointer issues
		return []string{}, nil
	}

	if len(labelResponse.Data) == 0 {
		return []string{}, nil
	}

	return labelResponse.Data, nil
}

// ListLokiLabelNamesParams defines the parameters for listing Loki label names
type ListLokiLabelNamesParams struct {
	DatasourceUID string `json:"datasourceUid,omitempty" jsonschema:"description=The UID of the datasource to query. Omit to use the only or default Loki datasource"`
	Matcher       string `json:"matcher,omitempty" jsonschema:"description=Optionally\\, a stream selector to narrow the search to matching streams (Loki: LogQL\\, e.g. '{namespace=\"prod\"}'; VictoriaLogs: LogsQL). Defaults to searching across all streams."`
	StartRFC3339  string `json:"startRfc3339,omitempty" jsonschema:"description=Optionally\\, the start time of the query in RFC3339 format or relative time (e.g. 'now-1h') (defaults to 1 hour ago)"`
	EndRFC3339    string `json:"endRfc3339,omitempty" jsonschema:"description=Optionally\\, the end time of the query in RFC3339 format or relative time (e.g. 'now') (defaults to now)"`
}

// listLokiLabelNames lists all label names in a Loki (or VictoriaLogs) datasource
func listLokiLabelNames(ctx context.Context, args ListLokiLabelNamesParams) ([]string, error) {
	backend, err := lokiBackendForDatasource(ctx, args.DatasourceUID)
	if err != nil {
		return nil, fmt.Errorf("creating Loki backend: %w", err)
	}

	startStr, endStr := getDefaultTimeRange(args.StartRFC3339, args.EndRFC3339)
	start, err := parseStartTime(startStr)
	if err != nil {
		return nil, fmt.Errorf("parsing start time: %w", err)
	}
	end, err := parseEndTime(endStr)
	if err != nil {
		return nil, fmt.Errorf("parsing end time: %w", err)
	}

	result, err := backend.ListLabelNames(ctx, args.Matcher, start, end)
	if err != nil {
		return nil, err
	}

	if len(result) == 0 {
		return []string{}, nil
	}

	return result, nil
}

// ListLokiLabelNames is a tool for listing Loki label names
var ListLokiLabelNames = mcpgrafana.MustTool(
	"list_loki_label_names",
	"Lists all available label/field names (keys) found in logs within a specified Loki or VictoriaLogs datasource and time range. Returns a list of unique label strings (e.g., `[\"app\", \"env\", \"pod\"]`). If the time range is not provided, it defaults to the last hour. Optionally narrow the search to a subset of streams with `matcher` (e.g. `{namespace=\"prod\"}`).",
	withDefaultWindowNote(listLokiLabelNames, "startRfc3339", func(a ListLokiLabelNamesParams) bool { return a.StartRFC3339 == "" }),
	mcpgrafana.WithTitleAnnotation("List Loki label names"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)

// ListLokiLabelValuesParams defines the parameters for listing Loki label values
type ListLokiLabelValuesParams struct {
	DatasourceUID string `json:"datasourceUid,omitempty" jsonschema:"description=The UID of the datasource to query. Omit to use the only or default Loki datasource"`
	LabelName     string `json:"labelName" jsonschema:"required,description=The name of the label to retrieve values for (e.g. 'app'\\, 'env'\\, 'pod')"`
	Matcher       string `json:"matcher,omitempty" jsonschema:"description=Optionally\\, a stream selector to narrow the search to matching streams (Loki: LogQL\\, e.g. '{namespace=\"prod\"}'; VictoriaLogs: LogsQL). Defaults to searching across all streams."`
	StartRFC3339  string `json:"startRfc3339,omitempty" jsonschema:"description=Optionally\\, the start time of the query in RFC3339 format or relative time (e.g. 'now-1h') (defaults to 1 hour ago)"`
	EndRFC3339    string `json:"endRfc3339,omitempty" jsonschema:"description=Optionally\\, the end time of the query in RFC3339 format or relative time (e.g. 'now') (defaults to now)"`
}

// listLokiLabelValues lists all values for a specific label in a Loki (or VictoriaLogs) datasource
func listLokiLabelValues(ctx context.Context, args ListLokiLabelValuesParams) ([]string, error) {
	backend, err := lokiBackendForDatasource(ctx, args.DatasourceUID)
	if err != nil {
		return nil, fmt.Errorf("creating Loki backend: %w", err)
	}

	startStr, endStr := getDefaultTimeRange(args.StartRFC3339, args.EndRFC3339)
	start, err := parseStartTime(startStr)
	if err != nil {
		return nil, fmt.Errorf("parsing start time: %w", err)
	}
	end, err := parseEndTime(endStr)
	if err != nil {
		return nil, fmt.Errorf("parsing end time: %w", err)
	}

	result, err := backend.ListLabelValues(ctx, args.LabelName, args.Matcher, start, end)
	if err != nil {
		return nil, err
	}

	if len(result) == 0 {
		// Return empty slice instead of nil
		return []string{}, nil
	}

	return result, nil
}

// ListLokiLabelValues is a tool for listing Loki label values
var ListLokiLabelValues = mcpgrafana.MustTool(
	"list_loki_label_values",
	"Retrieves all unique values associated with a specific `labelName` within a Loki or VictoriaLogs datasource and time range. Returns a list of string values (e.g., for `labelName=\"env\"`, might return `[\"prod\", \"staging\", \"dev\"]`). Useful for discovering filter options. Defaults to the last hour if the time range is omitted. Optionally narrow the search to a subset of streams with `matcher` (e.g. `{namespace=\"prod\"}`) — for example, to list `service` values seen only within a specific namespace.",
	withDefaultWindowNote(listLokiLabelValues, "startRfc3339", func(a ListLokiLabelValuesParams) bool { return a.StartRFC3339 == "" }),
	mcpgrafana.WithTitleAnnotation("List Loki label values"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)

// MetricValue represents a single metric data point with timestamp and value
type MetricValue struct {
	Timestamp string  `json:"timestamp"`
	Value     float64 `json:"value"`
}

// addTimeRangeParams adds start and end time parameters to the URL values
// It handles conversion from RFC3339 to Unix nanoseconds
func addTimeRangeParams(params url.Values, startRFC3339, endRFC3339 string) error {
	if startRFC3339 != "" {
		startTime, err := time.Parse(time.RFC3339, startRFC3339)
		if err != nil {
			return fmt.Errorf("parsing start time: %w", err)
		}
		params.Add("start", fmt.Sprintf("%d", startTime.UnixNano()))
	}

	if endRFC3339 != "" {
		endTime, err := time.Parse(time.RFC3339, endRFC3339)
		if err != nil {
			return fmt.Errorf("parsing end time: %w", err)
		}
		params.Add("end", fmt.Sprintf("%d", endTime.UnixNano()))
	}

	return nil
}

// lokiDefaultLookback is how far back log queries read when no start is given.
const lokiDefaultLookback = time.Hour

// getDefaultTimeRange returns default start and end times if not provided
// Returns start time (1 hour before end) and end time (now) in RFC3339 format
func getDefaultTimeRange(startRFC3339, endRFC3339 string) (string, string) {
	if startRFC3339 == "" {
		// Count back from end so an end-only range never starts after it.
		anchor := time.Now()
		if end, err := parseEndTime(endRFC3339); err == nil && !end.IsZero() {
			anchor = end
		}
		startRFC3339 = anchor.Add(-lokiDefaultLookback).Format(time.RFC3339)
	}
	if endRFC3339 == "" {
		// Default to now if not specified
		endRFC3339 = time.Now().Format(time.RFC3339)
	}
	return startRFC3339, endRFC3339
}

// QueryLokiLogsParams defines the parameters for querying Loki logs
type QueryLokiLogsParams struct {
	DatasourceUID string `json:"datasourceUid,omitempty" jsonschema:"description=The UID of the datasource to query. Omit to use the only or default Loki datasource"`
	LogQL         string `json:"logql" jsonschema:"required,description=The LogQL query to execute against Loki. This can be a simple label matcher or a complex query with filters\\, parsers\\, and expressions. Supports full LogQL syntax including label matchers\\, filter operators\\, pattern expressions\\, and pipeline operations."`
	StartRFC3339  string `json:"startRfc3339,omitempty" jsonschema:"description=Optionally\\, the start time of the query in RFC3339 format or relative time (e.g. 'now-1h')"`
	EndRFC3339    string `json:"endRfc3339,omitempty" jsonschema:"description=Optionally\\, the end time of the query in RFC3339 format or relative time (e.g. 'now')"`
	Limit         int    `json:"limit,omitempty" jsonschema:"default=10,description=Optionally\\, the maximum number of log lines to return (default max: 100\\, configurable by MCP server)."`
	Direction     string `json:"direction,omitempty" jsonschema:"description=Optionally\\, the direction of the query: 'forward' (oldest first) or 'backward' (newest first\\, default)"`
	QueryType     string `json:"queryType,omitempty" jsonschema:"enum=range,enum=instant,description=Query type: 'range' (default) or 'instant'. Instant queries return a single value at one point in time. Range queries return values over a time window. Use 'instant' for metric queries when you want the current value. On VictoriaLogs\\, 'instant' returns the newest log lines from the hour before endRfc3339 (default now)."`
	StepSeconds   int    `json:"stepSeconds,omitempty" jsonschema:"description=Resolution step in seconds for range metric queries. When running metric queries with queryType='range'\\, this controls the time resolution of the returned data points."`
	Format        string `json:"format,omitempty" jsonschema:"enum=full,enum=compact,enum=loki,description=Output format for log (streams) queries: 'full' (default) returns every entry with its own label metadata; 'compact' groups lines by stream so each label set is emitted only once\\, substantially reducing response size for broad queries. Structured metadata keys that are constant within a stream appear once on the stream header; keys that vary across lines appear per-line. Ignored for metric queries. 'loki' returns Loki's query_range JSON\\, also for metric queries."`

	// step overrides StepSeconds for run_panel_query, whose $__auto can be sub-second.
	step time.Duration
	// byteBudget caps the size of the returned log entries; 0 means no cap.
	byteBudget int
}

// QueryMetadata provides context about the query results for AI agents
type QueryMetadata struct {
	LinesReturned     int    `json:"linesReturned"`
	MaxLinesAllowed   int    `json:"maxLinesAllowed"`
	ResultsTruncated  bool   `json:"resultsTruncated"`
	LinesClipped      int    `json:"linesClipped,omitempty"`
	TotalLinesScanned *int   `json:"totalLinesScanned"` // nil if stats unavailable, 0 if actually zero lines scanned
	StartTime         string `json:"startTime,omitempty"`
	EndTime           string `json:"endTime,omitempty"`
}

// QueryLokiLogsResult wraps the Loki query result with optional hints
type QueryLokiLogsResult struct {
	Data     []LogEntry        `json:"data"`
	Streams  []CompactStream   `json:"streams,omitempty"` // Populated instead of per-entry labels when format=compact
	Hints    *EmptyResultHints `json:"hints,omitempty"`
	Metadata *QueryMetadata    `json:"metadata,omitempty"`

	loki *lokiFormatResult // set when format=loki, returned instead of the fields above
}

// lokiFormatResult is Loki's /loki/api/v1/query_range body (without stats), plus hints and metadata.
type lokiFormatResult struct {
	Status   string            `json:"status"`
	Data     lokiNativeData    `json:"data"`
	Hints    *EmptyResultHints `json:"hints,omitempty"`
	Metadata *QueryMetadata    `json:"metadata,omitempty"`
}

type lokiNativeData struct {
	ResultType string `json:"resultType"`
	Result     []any  `json:"result"`
}

type lokiNativeStream struct {
	Stream map[string]string `json:"stream"`
	Values [][2]string       `json:"values"`
}

type lokiNativeSeries struct {
	Metric map[string]string `json:"metric"`
	Values [][2]any          `json:"values,omitempty"` // matrix
	Value  []any             `json:"value,omitempty"`  // vector
}

// CompactStream groups log lines that share the same label set. The compact
// output format emits one CompactStream per distinct stream so labels aren't
// repeated on every line. Structured metadata and parsed labels that are
// constant across all lines in the stream appear here; keys that vary are
// kept per-line on CompactLine.
type CompactStream struct {
	Labels             map[string]string `json:"labels"`
	StructuredMetadata map[string]string `json:"structuredMetadata,omitempty"`
	Parsed             map[string]string `json:"parsed,omitempty"`
	Lines              []CompactLine     `json:"lines"`
}

// CompactLine is a single log line in a CompactStream. It always carries the
// timestamp and message; structured metadata or parsed labels that vary across
// lines in the stream are included per-line (constant keys are hoisted to the
// enclosing CompactStream instead).
type CompactLine struct {
	Timestamp          string            `json:"timestamp"`
	Line               string            `json:"line"`
	StructuredMetadata map[string]string `json:"structuredMetadata,omitempty"`
	Parsed             map[string]string `json:"parsed,omitempty"`
}

// LogEntry represents a single log entry or metric sample with metadata.
// When the datasource returns label types (the labelTypes frame field),
// Labels contains only stream/index labels, while StructuredMetadata and
// Parsed carry the remaining label categories per entry.
type LogEntry struct {
	Timestamp          string            `json:"timestamp,omitempty"`
	Line               string            `json:"line,omitempty"`               // For log queries
	Value              *float64          `json:"value,omitempty"`              // For instant metric queries
	Values             []MetricValue     `json:"values,omitempty"`             // For range metric queries
	Labels             map[string]string `json:"labels"`                       // Stream / index labels
	StructuredMetadata map[string]string `json:"structuredMetadata,omitempty"` // Structured metadata labels (Loki >= 3.0)
	Parsed             map[string]string `json:"parsed,omitempty"`             // Parser-extracted labels (Loki >= 3.0)
}

// enforceLogLimit ensures a log limit value is within acceptable bounds
func enforceLogLimit(ctx context.Context, requestedLimit int) int {
	config := mcpgrafana.GrafanaConfigFromContext(ctx)
	maxLimit := config.MaxLokiLogLimit
	if maxLimit <= 0 {
		maxLimit = MaxLokiLogLimit // fallback for programmatic usage
	}

	if requestedLimit <= 0 {
		// Cap default to maxLimit in case admin configured a lower max
		if DefaultLokiLogLimit > maxLimit {
			return maxLimit
		}
		return DefaultLokiLogLimit
	}
	if requestedLimit > maxLimit {
		return maxLimit
	}
	return requestedLimit
}

// lokiResponseBudget returns the configured byte budget for query_loki_logs results.
func lokiResponseBudget(ctx context.Context) int {
	if n := mcpgrafana.GrafanaConfigFromContext(ctx).MaxLokiResponseBytes; n > 0 {
		return n
	}
	return MaxLokiResponseBytes
}

// clipLogLine shortens line to at most maxBytes plus a marker, without splitting a rune.
func clipLogLine(line string, maxBytes int) (string, bool) {
	if len(line) <= maxBytes {
		return line, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return fmt.Sprintf("%s...[clipped %d bytes]", line[:cut], len(line)-cut), true
}

// applyLogByteBudget clips long lines and keeps entries until their size in format reaches
// budget. The first entry is always kept. It returns the kept entries, the clipped line
// count and whether entries were dropped.
func applyLogByteBudget(entries []LogEntry, budget int, format string) ([]LogEntry, int, bool) {
	clipped, used := 0, 0
	streams := map[string]bool{}
	for i := range entries {
		e := entries[i]
		var cut bool
		e.Line, cut = clipLogLine(e.Line, maxLokiLineBytes)
		size := logEntrySize(e, format, streams)
		if i > 0 && used+size > budget {
			return entries[:i], clipped, true
		}
		if cut {
			entries[i].Line = e.Line
			clipped++
		}
		used += size
	}
	return entries, clipped, false
}

// logEntrySize is e's share of the JSON output in format. compact and loki write a stream's
// labels once, so only the first entry of each stream pays for them.
func logEntrySize(e LogEntry, format string, streams map[string]bool) int {
	var entry, stream any
	switch format {
	case "compact":
		entry = CompactLine{Timestamp: e.Timestamp, Line: e.Line, StructuredMetadata: e.StructuredMetadata, Parsed: e.Parsed}
		if key := labelsKey(e.Labels); !streams[key] {
			streams[key] = true
			stream = CompactStream{Labels: e.Labels}
		}
	case "loki":
		labels := maps.Clone(e.Labels)
		if labels == nil {
			labels = map[string]string{}
		}
		maps.Copy(labels, e.StructuredMetadata)
		maps.Copy(labels, e.Parsed)
		entry = [2]string{e.Timestamp, e.Line}
		if key := labelsKey(labels); !streams[key] {
			streams[key] = true
			stream = lokiNativeStream{Stream: labels}
		}
	default:
		entry = e
	}
	return jsonSize(entry) + jsonSize(stream) + 1 // +1 for the separating comma
}

// jsonSize is the length of v as JSON, 0 for nil.
func jsonSize(v any) int {
	if v == nil {
		return 0
	}
	b, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(b)
}

// lokiBudgetHints explains a clipped or budget-cut query_loki_logs result and how to narrow it,
// in the syntax of the backend that ran the query.
func lokiBudgetHints(budget, kept, clipped int, overBudget, victoria bool) *EmptyResultHints {
	h := &EmptyResultHints{
		Summary:        fmt.Sprintf("%d log lines longer than %d bytes were clipped.", clipped, maxLokiLineBytes),
		PossibleCauses: []string{fmt.Sprintf("Some log lines are longer than %d bytes.", maxLokiLineBytes)},
	}
	if overBudget {
		h.Summary = fmt.Sprintf("The result was cut to fit the %d-byte response budget: %d lines returned, %d long lines clipped.",
			budget, kept, clipped)
		h.PossibleCauses = []string{"The query matched more log text than fits in one response."}
	}
	h.SuggestedActions = []string{"Narrow the time range with startRfc3339 and endRfc3339."}
	if victoria {
		h.SuggestedActions = append(h.SuggestedActions,
			"Use a more selective stream filter or add word or field filters to the LogsQL query.",
			"Return only the fields you need (e.g. | fields _time, _msg).")
	} else {
		h.SuggestedActions = append(h.SuggestedActions,
			"Use a more selective stream selector or add line filters (|= \"...\").",
			"Return only the fields you need with a parser and line_format (e.g. | json | line_format \"{{.msg}}\").")
	}
	if overBudget {
		h.SuggestedActions = append(h.SuggestedActions, "Lower limit to return fewer lines.")
	}
	return h
}

// queryLokiLogs queries logs from a Loki-compatible datasource. The actual
// transport (native Loki vs VictoriaLogs) is selected by the backend
// dispatch; this function owns parameter normalization, truncation
// detection, metadata, and empty-result hints.
// labelsKey builds a stable, collision-resistant key for a label set so
// entries belonging to the same stream group together regardless of map
// iteration order.
func labelsKey(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(labels[k])
		b.WriteByte('\x00')
	}
	return b.String()
}

// compactLogEntries collapses a flat slice of log entries into one
// CompactStream per distinct label set, preserving the order in which each
// stream first appears and the order of lines within it.
//
// Structured metadata and parsed labels are partitioned: keys whose value is
// identical across every line in the stream are hoisted to the CompactStream
// header (emitted once), while keys that vary stay per-line on CompactLine.
func compactLogEntries(entries []LogEntry) []CompactStream {
	type streamAccum struct {
		labels  map[string]string
		entries []LogEntry
	}

	accums := make([]streamAccum, 0)
	index := make(map[string]int, len(entries))
	for _, e := range entries {
		key := labelsKey(e.Labels)
		i, ok := index[key]
		if !ok {
			i = len(accums)
			index[key] = i
			accums = append(accums, streamAccum{labels: e.Labels})
		}
		accums[i].entries = append(accums[i].entries, e)
	}

	streams := make([]CompactStream, 0, len(accums))
	for _, a := range accums {
		constMeta, constParsed := partitionConstant(a.entries)
		lines := make([]CompactLine, 0, len(a.entries))
		for _, e := range a.entries {
			lines = append(lines, CompactLine{
				Timestamp:          e.Timestamp,
				Line:               e.Line,
				StructuredMetadata: varyingOnly(e.StructuredMetadata, constMeta),
				Parsed:             varyingOnly(e.Parsed, constParsed),
			})
		}
		streams = append(streams, CompactStream{
			Labels:             a.labels,
			StructuredMetadata: constMeta,
			Parsed:             constParsed,
			Lines:              lines,
		})
	}
	return streams
}

// partitionConstant identifies structured-metadata and parsed-label keys that
// have the same value on every entry. It returns maps of only the constant
// keys (nil when empty).
func partitionConstant(entries []LogEntry) (constMeta, constParsed map[string]string) {
	if len(entries) == 0 {
		return nil, nil
	}
	constMeta = cloneMap(entries[0].StructuredMetadata)
	constParsed = cloneMap(entries[0].Parsed)
	for _, e := range entries[1:] {
		pruneChanged(constMeta, e.StructuredMetadata)
		pruneChanged(constParsed, e.Parsed)
	}
	if len(constMeta) == 0 {
		constMeta = nil
	}
	if len(constParsed) == 0 {
		constParsed = nil
	}
	return constMeta, constParsed
}

// cloneMap returns a shallow copy; nil in → nil out.
func cloneMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// pruneChanged removes from constant any key whose value differs in current
// (or is absent from current).
func pruneChanged(constant, current map[string]string) {
	for k, v := range constant {
		if cv, ok := current[k]; !ok || cv != v {
			delete(constant, k)
		}
	}
}

// varyingOnly returns the subset of entry whose keys are NOT in constant. It
// returns nil when the result would be empty.
func varyingOnly(entry, constant map[string]string) map[string]string {
	if len(entry) == 0 {
		return nil
	}
	var out map[string]string
	for k, v := range entry {
		if _, isConst := constant[k]; !isConst {
			if out == nil {
				out = make(map[string]string)
			}
			out[k] = v
		}
	}
	return out
}

// newLokiNativeData rebuilds the data field of Loki's query_range response from entries.
// Streams use the uncategorized form: stream labels, structured metadata and parsed labels in one set.
func newLokiNativeData(resultType string, entries []LogEntry) (lokiNativeData, error) {
	result := []any{}
	streams := map[string]*lokiNativeStream{}
	for _, e := range entries {
		metric := e.Labels
		if metric == nil {
			metric = map[string]string{} // Loki emits {} for a series without labels
		}
		switch resultType {
		case "streams":
			labels := maps.Clone(metric)
			maps.Copy(labels, e.StructuredMetadata)
			maps.Copy(labels, e.Parsed)
			key := labelsKey(labels)
			s, ok := streams[key]
			if !ok {
				s = &lokiNativeStream{Stream: labels}
				streams[key] = s
				result = append(result, s)
			}
			s.Values = append(s.Values, [2]string{e.Timestamp, e.Line})
		case "vector":
			if e.Value == nil {
				continue
			}
			ts, err := lokiNativeTime(e.Timestamp)
			if err != nil {
				return lokiNativeData{}, err
			}
			value := []any{ts, strconv.FormatFloat(*e.Value, 'f', -1, 64)}
			result = append(result, &lokiNativeSeries{Metric: metric, Value: value})
		default:
			series := &lokiNativeSeries{Metric: metric}
			for _, v := range e.Values {
				ts, err := lokiNativeTime(v.Timestamp)
				if err != nil {
					return lokiNativeData{}, err
				}
				series.Values = append(series.Values, [2]any{ts, strconv.FormatFloat(v.Value, 'f', -1, 64)})
			}
			result = append(result, series)
		}
	}
	return lokiNativeData{ResultType: resultType, Result: result}, nil
}

// isLogQLLogQuery reports whether logql is a log query. In LogQL grammar only a
// log query starts with a stream selector, after comments and parentheses.
func isLogQLLogQuery(logql string) bool {
	s := logql
	for {
		s = strings.TrimLeft(s, " \t\r\n(")
		switch {
		case strings.HasPrefix(s, "#"), strings.HasPrefix(s, "//"):
			_, s, _ = strings.Cut(s, "\n")
		case strings.HasPrefix(s, "/*"):
			_, s, _ = strings.Cut(s[2:], "*/")
		default:
			return strings.HasPrefix(s, "{")
		}
	}
}

// lokiNativeTime turns a "seconds.millis" sample timestamp into the JSON number Loki emits.
func lokiNativeTime(ts string) (json.Number, error) {
	f, err := strconv.ParseFloat(ts, 64)
	if err != nil {
		return "", fmt.Errorf("invalid Loki sample timestamp %q: %w", ts, err)
	}
	return json.Number(strconv.FormatFloat(f, 'f', -1, 64)), nil
}

func queryLokiLogs(ctx context.Context, args QueryLokiLogsParams) (*QueryLokiLogsResult, error) {
	if strings.TrimSpace(args.LogQL) == "" {
		return nil, fmt.Errorf("logql is required")
	}

	format := strings.ToLower(strings.TrimSpace(args.Format))
	switch format {
	case "", "full", "compact", "loki":
	default:
		return nil, fmt.Errorf("invalid format %q: must be 'full', 'compact' or 'loki'", args.Format)
	}

	switch args.QueryType {
	case "", "range", "instant":
	default:
		return nil, fmt.Errorf("invalid queryType %q: must be 'range' or 'instant'", args.QueryType)
	}

	backend, err := lokiBackendForDatasource(ctx, args.DatasourceUID)
	if err != nil {
		return nil, fmt.Errorf("creating Loki backend: %w", err)
	}

	// Time defaults: range queries default to "last hour"; instant queries
	// pass through verbatim because the backend chooses the anchor itself.
	var startTimeStr, endTimeStr string
	usedDefaultTimeRange := false
	if args.QueryType == "instant" {
		startTimeStr = args.StartRFC3339
		endTimeStr = args.EndRFC3339
	} else {
		usedDefaultTimeRange = args.StartRFC3339 == "" && args.EndRFC3339 == ""
		startTimeStr, endTimeStr = getDefaultTimeRange(args.StartRFC3339, args.EndRFC3339)
	}

	startTime, err := parseStartTime(startTimeStr)
	if err != nil {
		return nil, fmt.Errorf("parsing start time: %w", err)
	}
	endTime, err := parseEndTime(endTimeStr)
	if err != nil {
		return nil, fmt.Errorf("parsing end time: %w", err)
	}

	guardType, guardStart, guardEnd := args.QueryType, startTime, endTime
	if _, ok := backend.(*victoriaLogsBackend); ok && args.QueryType == "instant" {
		// VictoriaLogs reads instant as a lookback window, so check that window.
		guardType = "range"
		guardStart, guardEnd = vlInstantWindow(startTime, endTime)
	}
	if err := guardLokiQuery(ctx, backend, args.LogQL, guardType, guardStart, guardEnd); err != nil {
		return nil, err
	}

	limit := enforceLogLimit(ctx, args.Limit)
	queryLimit := limit + 1 // ask for one extra so we can detect truncation

	direction := args.Direction
	if direction == "" {
		direction = "backward"
	}

	step := time.Duration(args.StepSeconds) * time.Second
	if args.step > 0 {
		step = args.step
	}
	result, err := backend.QueryLogs(ctx, lokiQueryParams{
		Query:     args.LogQL,
		QueryType: args.QueryType,
		Start:     startTime,
		End:       endTime,
		Limit:     queryLimit,
		Direction: direction,
		Step:      step,
	})
	if err != nil {
		return nil, err
	}

	entries := result.Entries
	if entries == nil {
		entries = []LogEntry{}
	}

	// Truncation only applies to log (streams) queries — metric responses
	// don't carry a row limit on Loki and VictoriaLogs returns metric
	// shapes only for stats queries we don't route here.
	truncated, clipped, overBudget := false, 0, false
	if result.ResultType == "streams" {
		truncated = len(entries) > limit
		if truncated {
			entries = entries[:limit]
		}
		if args.byteBudget > 0 {
			entries, clipped, overBudget = applyLogByteBudget(entries, args.byteBudget, format)
			truncated = truncated || overBudget
		}
	}

	out := &QueryLokiLogsResult{
		Data: entries,
		Metadata: &QueryMetadata{
			LinesReturned:     len(entries),
			MaxLinesAllowed:   limit,
			ResultsTruncated:  truncated,
			LinesClipped:      clipped,
			TotalLinesScanned: result.TotalLinesScanned,
			StartTime:         startTimeStr,
			EndTime:           endTimeStr,
		},
	}

	if len(entries) == 0 {
		out.Hints = GenerateEmptyResultHints(HintContext{
			DatasourceType: "loki",
			Query:          args.LogQL,
			StartTime:      startTime,
			EndTime:        endTime,
			Cause:          lokiEmptyCause(ctx, backend, args.LogQL, startTime, endTime, time.Now(), result.TotalLinesScanned),
		})
	}

	if overBudget || clipped > 0 {
		_, victoria := backend.(*victoriaLogsBackend)
		out.Hints = lokiBudgetHints(args.byteBudget, len(entries), clipped, overBudget, victoria)
	}

	if usedDefaultTimeRange && out.Hints == nil {
		out.Hints = &EmptyResultHints{
			Summary:          "This query used the default 1-hour lookback window because startRfc3339 and endRfc3339 were not provided.",
			PossibleCauses:   []string{},
			SuggestedActions: []string{"If results seem incomplete or you need data from a wider time range, provide explicit startRfc3339 and endRfc3339 parameters."},
		}
	} else if usedDefaultTimeRange && (overBudget || clipped > 0) {
		out.Hints.SuggestedActions = append(out.Hints.SuggestedActions,
			"This query used the default 1-hour lookback window; a shorter explicit window returns less.")
	}

	if format == "loki" {
		resultType := result.ResultType
		if len(entries) == 0 && isLogQLLogQuery(args.LogQL) {
			// No log frame came back, so the frames path guessed matrix or vector.
			resultType = "streams"
		}
		data, err := newLokiNativeData(resultType, entries)
		if err != nil {
			return nil, err
		}
		out.loki = &lokiFormatResult{Status: "success", Data: data, Hints: out.Hints, Metadata: out.Metadata}
		return out, nil
	}

	// Compact format only applies to log (streams) responses; metric results
	// carry values rather than log lines and are left untouched. Data is kept
	// as an empty array so the field's "always a JSON array" contract holds.
	if format == "compact" && result.ResultType == "streams" {
		out.Streams = compactLogEntries(out.Data)
		out.Data = []LogEntry{}
	}

	return out, nil
}

// queryLokiLogsTool returns Loki's native shape when format=loki, else the usual result.
func queryLokiLogsTool(ctx context.Context, args QueryLokiLogsParams) (any, error) {
	args.byteBudget = lokiResponseBudget(ctx)
	out, err := queryLokiLogs(ctx, args)
	if err != nil {
		return nil, err
	}
	if out.loki != nil {
		return out.loki, nil
	}
	return out, nil
}

// QueryLokiLogs is a tool for querying logs from Loki
var QueryLokiLogs = mcpgrafana.MustTool(
	"query_loki_logs",
	"Executes a log query against a Loki or VictoriaLogs datasource and returns matching log entries (or metric samples on Loki). Defaults to the last hour, a limit of 10 entries, and 'backward' direction (newest first). The `logql` parameter takes LogQL on Loki and LogsQL on VictoriaLogs (e.g., Loki: `{app=\"foo\"} |= \"error\"`; VictoriaLogs: `{app=\"foo\"} \"error\"`). To count matching log lines precisely, use a `count_over_time()` metric query with queryType='instant'. For broad queries that match many lines, set `format` to 'compact' to group results by stream and avoid repeating label metadata on every line. Query cost is the bytes scanned, which the index statistics for the stream selector over the same time range estimate before a broad selector or long time range is run. If this server enables the Loki cost guardrail, expensive queries are rejected before execution: query cost is bytes SCANNED, determined only by the stream selector and time range — line filters (|=) and parsers (| json) reduce what is returned, not what is scanned. Use a stream selector with at least one selective positive label matcher (never `{}`, `=~\".*\"`/`=~\".+\"`, or negative-only matchers), keep time ranges narrow; rejected queries return rewrite guidance.",
	queryLokiLogsTool,
	mcpgrafana.WithTitleAnnotation("Query Loki logs"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)

// fetchStats is a method to fetch stats data from Loki API
func (c *Client) fetchStats(ctx context.Context, query, startRFC3339, endRFC3339 string) (*Stats, error) {
	params := url.Values{}
	params.Add("query", query)

	// Add time range parameters
	if err := addTimeRangeParams(params, startRFC3339, endRFC3339); err != nil {
		return nil, err
	}

	bodyBytes, err := c.makeRequest(ctx, "GET", "/loki/api/v1/index/stats", params)
	if err != nil {
		return nil, err
	}

	var stats Stats
	err = json.Unmarshal(bodyBytes, &stats)
	if err != nil {
		return nil, fmt.Errorf("unmarshalling response (content: %s): %w", string(bodyBytes), err)
	}

	return &stats, nil
}

// fetchPatterns is a method to fetch pattern data from Loki API
func (c *Client) fetchPatterns(ctx context.Context, query, startRFC3339, endRFC3339, step string) ([]Pattern, error) {
	params := url.Values{}
	params.Add("query", query)

	// Add time range parameters
	if err := addTimeRangeParams(params, startRFC3339, endRFC3339); err != nil {
		return nil, err
	}

	if step != "" {
		params.Add("step", step)
	}

	bodyBytes, err := c.makeRequest(ctx, "GET", "/loki/api/v1/patterns", params)
	if err != nil {
		return nil, err
	}

	var patternsResponse patternsAPIResponse
	err = json.Unmarshal(bodyBytes, &patternsResponse)
	if err != nil {
		return nil, fmt.Errorf("unmarshalling response (content: %s): %w", string(bodyBytes), err)
	}

	if patternsResponse.Status != "success" {
		return nil, fmt.Errorf("loki API returned unexpected response format: %s", string(bodyBytes))
	}

	if patternsResponse.Data == nil {
		return []Pattern{}, nil
	}

	// Convert API response to summarized patterns
	patterns := make([]Pattern, len(patternsResponse.Data))
	for i, p := range patternsResponse.Data {
		var total int64
		for _, s := range p.Samples {
			total += s[1] // s[0] is timestamp, s[1] is value
		}
		patterns[i] = Pattern{
			Pattern:    p.Pattern,
			TotalCount: total,
			Level:      p.Level,
		}
	}

	return patterns, nil
}

// QueryLokiStatsParams defines the parameters for querying Loki stats
type QueryLokiStatsParams struct {
	DatasourceUID string `json:"datasourceUid,omitempty" jsonschema:"description=The UID of the datasource to query. Omit to use the only or default Loki datasource"`
	LogQL         string `json:"logql" jsonschema:"required,description=The LogQL matcher expression to execute. This parameter only accepts label matcher expressions and does not support full LogQL queries. Line filters\\, pattern operations\\, and metric aggregations are not supported by the stats API endpoint. Only simple label selectors can be used here."`
	StartRFC3339  string `json:"startRfc3339,omitempty" jsonschema:"description=Optionally\\, the start time of the query in RFC3339 format or relative time (e.g. 'now-1h')"`
	EndRFC3339    string `json:"endRfc3339,omitempty" jsonschema:"description=Optionally\\, the end time of the query in RFC3339 format or relative time (e.g. 'now')"`
}

// queryLokiStats queries stats from a Loki-compatible datasource. On
// VictoriaLogs only the entries count is populated (no chunks/streams/bytes).
func queryLokiStats(ctx context.Context, args QueryLokiStatsParams) (*Stats, error) {
	if strings.TrimSpace(args.LogQL) == "" {
		return nil, fmt.Errorf("logql is required")
	}

	backend, err := lokiBackendForDatasource(ctx, args.DatasourceUID)
	if err != nil {
		return nil, fmt.Errorf("creating Loki backend: %w", err)
	}

	startTimeStr, endTimeStr := getDefaultTimeRange(args.StartRFC3339, args.EndRFC3339)
	startTime, err := parseStartTime(startTimeStr)
	if err != nil {
		return nil, fmt.Errorf("parsing start time: %w", err)
	}
	endTime, err := parseEndTime(endTimeStr)
	if err != nil {
		return nil, fmt.Errorf("parsing end time: %w", err)
	}

	return backend.QueryStats(ctx, args.LogQL, startTime, endTime)
}

// QueryLokiStats is a tool for querying stats from Loki
var QueryLokiStats = mcpgrafana.MustTool(
	"query_loki_stats",
	"Retrieves index-level statistics about log streams matching a given selector within a Loki or VictoriaLogs datasource and time range. Returns an object containing the count of streams, chunks, entries, and total bytes (e.g., `{\"streams\": 5, \"chunks\": 50, \"entries\": 10000, \"bytes\": 512000}`). **Important**: the `entries` count reflects storage-level index entries (chunk metadata), NOT the number of individual log lines matching the selector. Counting actual matching log lines requires a `count_over_time()` LogQL metric query. On VictoriaLogs only `entries` is populated; the other fields remain zero. The `logql` parameter **must** be a simple label selector (e.g., `{app=\"nginx\", env=\"prod\"}`) and does not support line filters, parsers, or aggregations. The `bytes` field estimates how much data a log query over the same selector and time range would scan, which is useful to know before running a broad selector or long time range. Defaults to the last hour if the time range is omitted.",
	queryLokiStats,
	mcpgrafana.WithTitleAnnotation("Get Loki log statistics"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)

// QueryLokiPatternsParams defines the parameters for querying Loki patterns
type QueryLokiPatternsParams struct {
	DatasourceUID string `json:"datasourceUid,omitempty" jsonschema:"description=The UID of the datasource to query. Omit to use the only or default Loki datasource"`
	LogQL         string `json:"logql" jsonschema:"required,description=A LogQL stream selector to identify the logs to analyze for patterns (e.g. {job=\"foo\"\\, namespace=\"bar\"})"`
	StartRFC3339  string `json:"startRfc3339,omitempty" jsonschema:"description=Optionally\\, the start time of the query in RFC3339 format or relative time (e.g. 'now-1h') (defaults to 1 hour ago)"`
	EndRFC3339    string `json:"endRfc3339,omitempty" jsonschema:"description=Optionally\\, the end time of the query in RFC3339 format or relative time (e.g. 'now') (defaults to now)"`
	Step          string `json:"step,omitempty" jsonschema:"description=Optionally\\, the query resolution step (e.g. '5m')"`
}

// queryLokiPatterns queries detected log patterns from a Loki-compatible
// datasource. VictoriaLogs has no equivalent endpoint and surfaces a clear
// error from the backend.
func queryLokiPatterns(ctx context.Context, args QueryLokiPatternsParams) ([]Pattern, error) {
	if strings.TrimSpace(args.LogQL) == "" {
		return nil, fmt.Errorf("logql is required")
	}

	backend, err := lokiBackendForDatasource(ctx, args.DatasourceUID)
	if err != nil {
		return nil, fmt.Errorf("creating Loki backend: %w", err)
	}

	startTimeStr, endTimeStr := getDefaultTimeRange(args.StartRFC3339, args.EndRFC3339)
	startTime, err := parseStartTime(startTimeStr)
	if err != nil {
		return nil, fmt.Errorf("parsing start time: %w", err)
	}
	endTime, err := parseEndTime(endTimeStr)
	if err != nil {
		return nil, fmt.Errorf("parsing end time: %w", err)
	}

	if err := guardLokiPatterns(ctx, backend, args.LogQL, startTime, endTime); err != nil {
		return nil, err
	}

	return backend.QueryPatterns(ctx, args.LogQL, args.Step, startTime, endTime)
}

// QueryLokiPatterns is a tool for querying detected log patterns from Loki
var QueryLokiPatterns = mcpgrafana.MustTool(
	"query_loki_patterns",
	"Retrieves detected log patterns from a Loki datasource for a given stream selector and time range. Returns a list of patterns, each containing a pattern string, a total count of occurrences, and a detected `level` when available. Patterns help identify common log structures and anomalies. The `logql` parameter must be a stream selector (e.g., `{job=\"nginx\"}`) and does not support line filters or aggregations. Defaults to the last hour if the time range is omitted. **Not supported on VictoriaLogs** datasources - use a `| stats` pipeline instead.",
	queryLokiPatterns,
	mcpgrafana.WithTitleAnnotation("Query Loki patterns"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)
