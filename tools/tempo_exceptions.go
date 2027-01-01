package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// tempoExceptionsTraceLimit is the most traces the tool samples. The
	// Exceptions tab in Traces Drilldown requests 400; the tool stays lower.
	tempoExceptionsTraceLimit = 300
	// tempoExceptionsSpansPerTrace is the tab's spans-per-span-set cap (spss).
	tempoExceptionsSpansPerTrace = 10
	// tempoGroupingEdgeLength is how many leading and trailing characters of a
	// normalized message the grouping key uses.
	tempoGroupingEdgeLength = 20
	// tempoExceptionsProjection selects the fields the table needs.
	tempoExceptionsProjection = "select(resource.service.name, event.exception.message, event.exception.type) with(most_recent=true)"
	// tracesDrilldownPluginID is the app plugin ID of Traces Drilldown.
	tracesDrilldownPluginID = "grafana-exploretraces-app"
)

type QueryTempoExceptionsParams struct {
	DatasourceUID string `json:"datasourceUid,omitempty" jsonschema:"description=UID of the tempo datasource to query. Omit to use the only or default Tempo datasource"`
	Query         string `json:"query,omitempty" jsonschema:"description=TraceQL spanset such as { resource.service.name = \"checkout\" }. Omit for all services. Pipelines are rejected."`
	Start         string `json:"start,omitempty" jsonschema:"description=Start time (RFC3339 format or relative expression like now-1h). Defaults to one hour before end."`
	End           string `json:"end,omitempty" jsonschema:"description=End time (RFC3339 format or relative expression like now). Defaults to now."`
	Limit         int    `json:"limit,omitempty" jsonschema:"default=300,description=Traces to sample (1 to 300)"`
}

// tempoExceptionGroup is one row of the table.
type tempoExceptionGroup struct {
	Service     string
	Type        string
	Message     string
	Occurrences int
	LastSeen    time.Time
	// URL opens the Exceptions tab for this service and exception type.
	URL string
}

type tempoExceptionsResult struct {
	TracesSampled int
	// SpansOmitted counts matching spans Tempo left out of its span sets, so
	// occurrences are lower bounds.
	SpansOmitted  int
	Exceptions    []tempoExceptionGroup
	ExceptionsURL string
	Notes         []string
}

// tempoSpanSearchResponse is the part of Tempo's span search payload the tool reads.
type tempoSpanSearchResponse struct {
	Traces []tempoSpanSearchTrace `json:"traces"`
}

type tempoSpanSearchTrace struct {
	SpanSet  *tempoSpanSearchSet  `json:"spanSet,omitempty"`
	SpanSets []tempoSpanSearchSet `json:"spanSets,omitempty"`
}

type tempoSpanSearchSet struct {
	Attributes []tempoSpanAttribute `json:"attributes,omitempty"`
	Spans      []tempoSpanHit       `json:"spans"`
	// Matched counts every matching span in the trace, which can exceed
	// len(Spans) because Tempo returns at most spss of them.
	Matched int `json:"matched,omitempty"`
}

type tempoSpanHit struct {
	StartTimeUnixNano tempoNanos           `json:"startTimeUnixNano"`
	Attributes        []tempoSpanAttribute `json:"attributes,omitempty"`
}

type tempoSpanAttribute struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// tempoNanos is a unix-nanosecond timestamp. Tempo's protojson encodes uint64
// as a JSON string; a bare number is accepted too.
type tempoNanos uint64

func (n *tempoNanos) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseUint(string(bytes.Trim(bytes.TrimSpace(b), `"`)), 10, 64)
	if err != nil {
		*n = 0
		return nil
	}
	*n = tempoNanos(v)
	return nil
}

func (n tempoNanos) time() time.Time {
	if n == 0 || uint64(n) > 1<<63-1 {
		return time.Time{}
	}
	return time.Unix(0, int64(n)).UTC()
}

// buildTempoExceptionsQuery turns an optional single spanset into the span
// query the Exceptions tab runs. An empty filter, "{}" or a blank spanset such
// as "{ }" covers every service. The tool owns the status filter and the
// select projection.
func buildTempoExceptionsQuery(filter string) (string, error) {
	filter = strings.TrimSpace(filter)
	if tempoSpansetIsBlank(filter) {
		return "{ status = error } | " + tempoExceptionsProjection, nil
	}
	inner, rest, ok := splitTempoSpanset(filter)
	if !ok || strings.TrimSpace(rest) != "" {
		return "", fmt.Errorf("query must be one TraceQL spanset such as '{ resource.service.name = \"checkout\" }'; got %q", filter)
	}
	inner = strings.TrimSpace(inner)
	// Wrapping inner in parentheses only keeps status = error on every span
	// when inner's own parentheses balance; otherwise a stray ")" closes the
	// wrapper early and "||" can escape the status filter.
	if !tempoParensBalanced(inner) {
		return "", fmt.Errorf("query must be one TraceQL spanset such as '{ resource.service.name = \"checkout\" }'; got %q", filter)
	}
	return "{ (" + inner + ") && status = error } | " + tempoExceptionsProjection, nil
}

// annotateTempoExceptionsParseError adds a spanset hint to a Tempo parse error.
// annotateTraceQLParseError describes TraceQL metrics queries, which is the
// wrong language for this span search, so it is not used here.
func annotateTempoExceptionsParseError(msg string) string {
	if !strings.Contains(msg, "parse error") {
		return msg
	}
	return msg + "\n\nquery must be one TraceQL spanset such as '{ resource.service.name = \"checkout\" }'." +
		" Quote string values and omit pipelines; status = error is added for you."
}

// tempoSpansetIsBlank reports whether filter selects every span: it is empty,
// or it is one spanset with nothing inside the braces, such as "{}" or "{ }".
// Query building and link building share it so they treat such a filter alike.
func tempoSpansetIsBlank(filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	inner, rest, ok := splitTempoSpanset(filter)
	return ok && strings.TrimSpace(rest) == "" && strings.TrimSpace(inner) == ""
}

// tempoParensBalanced reports whether every "(" in s has a matching ")"
// outside quoted strings, and no ")" closes before it opens.
func tempoParensBalanced(s string) bool {
	depth := 0
	inQuotes := false
	escaped := false
	for _, c := range s {
		switch {
		case inQuotes:
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inQuotes = false
			}
		case c == '"':
			inQuotes = true
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0 && !inQuotes
}

func queryTempoExceptions(ctx context.Context, args QueryTempoExceptionsParams) (*mcp.CallToolResult, error) {
	limit := args.Limit
	if limit == 0 {
		limit = tempoExceptionsTraceLimit
	}
	if limit < 1 || limit > tempoExceptionsTraceLimit {
		return mcpgrafana.NewToolResultError(fmt.Sprintf("limit must be from 1 to %d; got %d", tempoExceptionsTraceLimit, args.Limit)), nil
	}
	query, err := buildTempoExceptionsQuery(args.Query)
	if err != nil {
		return mcpgrafana.NewToolResultError(err.Error()), nil
	}
	from, to, err := tempoTimeRange(args.Start, args.End)
	if err != nil {
		return mcpgrafana.NewToolResultError(err.Error()), nil
	}
	backend, err := tempoBackendForDatasource(ctx, args.DatasourceUID)
	if err != nil {
		return mcpgrafana.NewToolResultError(err.Error()), nil
	}

	params := url.Values{}
	params.Set("q", query)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("spss", strconv.Itoa(tempoExceptionsSpansPerTrace))
	params.Set("start", strconv.FormatInt(from.Unix(), 10))
	params.Set("end", strconv.FormatInt(to.Unix(), 10))
	body, err := backend.doGet(ctx, "/api/search", params)
	if err != nil {
		return mcpgrafana.NewToolResultError(annotateTempoExceptionsParseError(err.Error())), nil
	}
	var resp tempoSpanSearchResponse
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		return mcpgrafana.NewToolResultError(fmt.Sprintf("failed to parse span search response: %v", err)), nil
	}

	result := aggregateTempoExceptions(&resp)
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	attachTempoExceptionLinks(result, cfg.URL, cfg.OrgID, backend.dsUID, args.Query, from, to)
	addTempoExceptionNotes(result, limit)
	return tempoToolResult(renderTempoExceptionsMarkdown(result), "exceptions", "markdown"), nil
}

// renderTempoExceptionsMarkdown formats the sample as a table with the same
// columns as the gcx exceptions table. LINK appears only when a row has a link.
func renderTempoExceptionsMarkdown(result *tempoExceptionsResult) string {
	var b strings.Builder
	if len(result.Exceptions) == 0 {
		b.WriteString("no exceptions found\n")
	} else {
		hasLink := slices.ContainsFunc(result.Exceptions, func(g tempoExceptionGroup) bool { return g.URL != "" })
		headers := []string{"SERVICE", "TYPE", "OCCURRENCES", "LAST_SEEN", "MESSAGE"}
		if hasLink {
			headers = append(headers, "LINK")
		}
		b.WriteString("| " + strings.Join(headers, " | ") + " |\n")
		b.WriteString("|" + strings.Repeat(" --- |", len(headers)) + "\n")
		for _, g := range result.Exceptions {
			lastSeen := ""
			if !g.LastSeen.IsZero() {
				lastSeen = g.LastSeen.Format("01-02 15:04:05")
			}
			cells := []string{
				tempoMarkdownCell(g.Service),
				tempoMarkdownCell(g.Type),
				strconv.Itoa(g.Occurrences),
				lastSeen,
				tempoMarkdownCell(g.Message),
			}
			if hasLink {
				link := ""
				if g.URL != "" {
					link = "[open](" + g.URL + ")"
				}
				cells = append(cells, link)
			}
			b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
		}
	}
	if result.ExceptionsURL != "" {
		fmt.Fprintf(&b, "\n[Open Exceptions tab](%s)\n", result.ExceptionsURL)
	}
	if len(result.Notes) > 0 {
		b.WriteString("\n")
		for _, n := range result.Notes {
			fmt.Fprintf(&b, "- %s\n", n)
		}
	}
	return b.String()
}

// tempoMarkdownCell keeps a value on one table line and stops it from closing
// the cell early.
func tempoMarkdownCell(s string) string {
	return strings.ReplaceAll(collapseTempoSpace(s), "|", `\|`)
}

func addTempoExceptionNotes(result *tempoExceptionsResult, limit int) {
	if result.SpansOmitted > 0 {
		result.Notes = append(result.Notes, fmt.Sprintf(
			"Tempo omitted %d matching spans, so counts are lower bounds. Narrow the query.", result.SpansOmitted))
	}
	if result.TracesSampled >= limit {
		advice := "Narrow the query or time range."
		if limit < tempoExceptionsTraceLimit {
			advice = fmt.Sprintf("Raise limit (max %d) or narrow the query.", tempoExceptionsTraceLimit)
		}
		result.Notes = append(result.Notes, fmt.Sprintf(
			"Counts use the first %d traces (%d spans each). %s", result.TracesSampled, tempoExceptionsSpansPerTrace, advice))
	}
}

// attachTempoExceptionLinks fills in the Exceptions tab URLs. Nothing is linked
// when the caller's spanset cannot be expressed as Drilldown filters, so no
// link is wider than its query.
func attachTempoExceptionLinks(result *tempoExceptionsResult, host string, orgID int64, datasourceUID, filter string, from, to time.Time) {
	var base []tempoFilter
	if !tempoSpansetIsBlank(filter) {
		parsed, ok := parseFlatSpansetFilters(strings.TrimSpace(filter))
		if !ok {
			return
		}
		base = parsed
	}
	result.ExceptionsURL, _ = tracesDrilldownURL(host, orgID, datasourceUID, base, from, to, "errors", "exceptions")
	for i := range result.Exceptions {
		g := &result.Exceptions[i]
		filters := slices.Clone(base)
		if g.Service != "" && !hasExactTempoFilter(filters, "resource", "service.name", g.Service) {
			filters = append(filters, tempoFilter{Scope: "resource", Tag: "service.name", Operator: "=", Value: g.Service})
		}
		// "Unknown" is the placeholder for a missing exception type.
		if g.Type != "" && g.Type != "Unknown" && !hasExactTempoFilter(filters, "event", "exception.type", g.Type) {
			filters = append(filters, tempoFilter{Scope: "event", Tag: "exception.type", Operator: "=", Value: g.Type})
		}
		g.URL, _ = tracesDrilldownURL(host, orgID, datasourceUID, filters, from, to, "errors", "exceptions")
	}
}

func hasExactTempoFilter(filters []tempoFilter, scope, tag, value string) bool {
	return slices.ContainsFunc(filters, func(f tempoFilter) bool {
		return f.Scope == scope && f.Tag == tag && f.Operator == "=" && f.Value == value
	})
}

// tracesDrilldownURL builds a Traces Drilldown deep link in the URL shape
// Traces Drilldown builds itself. ok is false when host is not an http(s) URL
// or a filter cannot round-trip through the Scenes filter decoder.
func tracesDrilldownURL(host string, orgID int64, datasourceUID string, filters []tempoFilter, from, to time.Time, metric, actionView string) (string, bool) {
	host = strings.TrimRight(strings.TrimSpace(host), "/")
	if datasourceUID == "" || (!strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://")) {
		return "", false
	}
	u, err := url.Parse(host + "/a/" + tracesDrilldownPluginID + "/explore")
	if err != nil {
		return "", false
	}
	q := url.Values{
		"var-ds":            {datasourceUID},
		"from":              {strconv.FormatInt(from.UnixMilli(), 10)},
		"to":                {strconv.FormatInt(to.UnixMilli(), 10)},
		"var-primarySignal": {"true"},
		"var-metric":        {metric},
		"actionView":        {actionView},
	}
	if orgID > 0 {
		q.Set("orgId", strconv.FormatInt(orgID, 10))
	}
	for _, f := range filters {
		encoded, ok := encodeTempoDrilldownFilter(f)
		if !ok {
			return "", false
		}
		q.Add("var-filters", encoded)
	}
	u.RawQuery = q.Encode()
	return u.String(), true
}

// encodeTempoDrilldownFilter renders one var-filters entry: scope and tag
// joined by ".", then the operator and value, pipe-delimited.
func encodeTempoDrilldownFilter(f tempoFilter) (string, bool) {
	// Traces Drilldown drops a filter with an empty value, so the link would
	// show more than the query asked for.
	if f.Value == "" {
		return "", false
	}
	key, ok := escapeScenesFilterField(f.Scope + "." + f.Tag)
	if !ok {
		return "", false
	}
	value, ok := escapeScenesFilterField(f.Value)
	if !ok {
		return "", false
	}
	return key + "|" + f.Operator + "|" + value, true
}

// escapeScenesFilterField escapes a filter key or value so it survives the
// Scenes URL handler's split on #, | and ",". ok is false if the field already
// contains one of the escape tokens.
func escapeScenesFilterField(field string) (string, bool) {
	const pipe, comma, hash = "__gfp__", "__gfc__", "__gfh__"
	if strings.Contains(field, pipe) || strings.Contains(field, comma) || strings.Contains(field, hash) {
		return "", false
	}
	field = strings.ReplaceAll(field, "|", pipe)
	field = strings.ReplaceAll(field, ",", comma)
	field = strings.ReplaceAll(field, "#", hash)
	return field, true
}

// aggregateTempoExceptions groups span-search rows the way the Exceptions tab
// does. The group key includes the service, so a row's count and its link
// describe the same service.
func aggregateTempoExceptions(resp *tempoSpanSearchResponse) *tempoExceptionsResult {
	result := &tempoExceptionsResult{TracesSampled: len(resp.Traces), Exceptions: []tempoExceptionGroup{}}
	groups := map[string]*tempoExceptionGroup{}
	var order []string
	for _, tr := range resp.Traces {
		sets := tr.SpanSets
		if sets == nil && tr.SpanSet != nil {
			sets = []tempoSpanSearchSet{*tr.SpanSet}
		}
		for _, set := range sets {
			result.SpansOmitted += max(0, set.Matched-len(set.Spans))
			for _, span := range set.Spans {
				attrs := map[string]string{}
				addTempoStringAttrs(attrs, set.Attributes)
				addTempoStringAttrs(attrs, span.Attributes) // span values win
				message := normalizeTempoExceptionMessage(firstNonEmpty(attrs["event.exception.message"], attrs["exception.message"]))
				if message == "" {
					continue
				}
				typ := firstNonEmpty(attrs["event.exception.type"], attrs["exception.type"])
				service := firstNonEmpty(attrs["resource.service.name"], attrs["service.name"])
				key := tempoExceptionGroupingKey(message, typ, service)
				g := groups[key]
				if g == nil {
					if typ == "" {
						typ = "Unknown"
					}
					g = &tempoExceptionGroup{Service: service, Type: typ, Message: message}
					groups[key] = g
					order = append(order, key)
				}
				g.Occurrences++
				if when := span.StartTimeUnixNano.time(); when.After(g.LastSeen) {
					g.LastSeen = when
				}
			}
		}
	}

	slices.SortStableFunc(order, func(a, b string) int {
		return cmp.Compare(groups[b].Occurrences, groups[a].Occurrences)
	})
	for _, key := range order {
		result.Exceptions = append(result.Exceptions, *groups[key])
	}
	return result
}

func addTempoStringAttrs(dst map[string]string, attrs []tempoSpanAttribute) {
	for _, attr := range attrs {
		var v struct {
			StringValue string `json:"stringValue"`
		}
		if err := json.Unmarshal(attr.Value, &v); err == nil && v.StringValue != "" {
			dst[attr.Key] = v.StringValue
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

var tempoSpaceRE = regexp.MustCompile(`\s+`)

func collapseTempoSpace(s string) string {
	return strings.TrimSpace(tempoSpaceRE.ReplaceAllString(s, " "))
}

type tempoPlaceholder struct {
	re   *regexp.Regexp
	repl string
}

// Placeholder order matches the Exceptions tab: specific tokens before bare numbers.
var tempoExceptionPlaceholders = []tempoPlaceholder{
	{regexp.MustCompile(`(?i)\bhttps?://\S+`), "<url>"},
	{regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\b`), "<uuid>"},
	{regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`), "<ip>"},
	{regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b`), "<hex>"},
	{regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z?\b`), "<timestamp>"},
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9._-]*id)=([a-z0-9_-]+)\b`), "${1}=<id>"},
	{regexp.MustCompile(`\b\d+\b`), "<num>"},
}

func normalizeTempoExceptionMessage(message string) string {
	normalized := collapseTempoSpace(message)
	for _, p := range tempoExceptionPlaceholders {
		normalized = p.re.ReplaceAllString(normalized, p.repl)
	}
	return normalized
}

// tempoExceptionGroupingKey groups messages that share a service, type, first
// and last characters and length, as the Exceptions tab does.
func tempoExceptionGroupingKey(normalized, typ, service string) string {
	runes := []rune(normalized)
	prefix, suffix := string(runes), string(runes)
	if len(runes) > tempoGroupingEdgeLength {
		prefix = string(runes[:tempoGroupingEdgeLength])
		suffix = string(runes[len(runes)-tempoGroupingEdgeLength:])
	}
	return service + "|" + typ + "|" + prefix + "|" + suffix + "|" + strconv.Itoa(len(runes))
}

var QueryTempoExceptionsTool = mcpgrafana.MustTool(
	"query_tempo_exceptions",
	"Group exception messages on error spans by service, type and message, as the Traces Drilldown Exceptions tab does. Returns a markdown table with links. Counts are lower bounds when notes say so.",
	queryTempoExceptions,
	mcpgrafana.WithTitleAnnotation("Query Tempo exceptions"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(datasourceQuery...),
)
