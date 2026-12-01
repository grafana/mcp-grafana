//go:build unit

package tools

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// exceptionSpan returns one span JSON object with the given exception attributes.
func exceptionSpan(nanos, service, typ, message string) string {
	return `{"startTimeUnixNano":"` + nanos + `","attributes":` + exceptionAttrs(service, typ, message) + `}`
}

func exceptionAttrs(service, typ, message string) string {
	attr := func(k, v string) string {
		b, _ := json.Marshal(v)
		return `{"key":"` + k + `","value":{"stringValue":` + string(b) + `}}`
	}
	var parts []string
	if service != "" {
		parts = append(parts, attr("resource.service.name", service))
	}
	if typ != "" {
		parts = append(parts, attr("event.exception.type", typ))
	}
	if message != "" {
		parts = append(parts, attr("event.exception.message", message))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestBuildTempoExceptionsQuery(t *testing.T) {
	const projection = "select(resource.service.name, event.exception.message, event.exception.type) with(most_recent=true)"
	tests := map[string]struct {
		in, want string
		wantErr  bool
	}{
		"empty":     {in: "", want: "{ status = error } | " + projection},
		"braces":    {in: " {} ", want: "{ status = error } | " + projection},
		"blank":     {in: "{ }", want: "{ status = error } | " + projection},
		"spanset":   {in: `{ resource.service.name = "checkout" }`, want: `{ (resource.service.name = "checkout") && status = error } | ` + projection},
		"pipeline":  {in: `{ status = error } | count() > 2`, wantErr: true},
		"two sets":  {in: `{ a = 1 } || { b = 2 }`, wantErr: true},
		"no braces": {in: `resource.service.name = "x"`, wantErr: true},
		"stray close paren escapes status filter": {in: `{ a = 1) || (b = 2 }`, wantErr: true},
		"unclosed open paren":                     {in: `{ (a = 1 }`, wantErr: true},
		"paren inside quoted value":               {in: `{ a = "x)" }`, want: `{ (a = "x)") && status = error } | ` + projection},
		"balanced parens":                         {in: `{ (a = 1 || b = 2) }`, want: `{ ((a = 1 || b = 2)) && status = error } | ` + projection},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := buildTempoExceptionsQuery(tc.in)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNormalizeTempoExceptionMessage(t *testing.T) {
	tests := map[string]string{
		"failed  to call https://x.example/a?b=1 now":             "failed to call <url> now",
		"user 3f2504e0-4f89-11d3-9a0c-0305e82c3301 missing":       "user <uuid> missing",
		"dial 10.0.0.12 refused":                                  "dial <ip> refused",
		"bad pointer 0xDEADbeef":                                  "bad pointer <hex>",
		"at 2024-01-01T10:20:30.5Z failed":                        "at <timestamp> failed",
		"orderId=abc-123 not found":                               "orderId=<id> not found",
		"retry 3 of 10":                                           "retry <num> of <num>",
		"   leading\tand\ntrailing   ":                            "leading and trailing",
		"plain message":                                           "plain message",
		"https://x.example/1 and 0x1f and 7 and 1.2.3.4 together": "<url> and <hex> and <num> and <ip> together",
	}
	for in, want := range tests {
		assert.Equal(t, want, normalizeTempoExceptionMessage(in), in)
	}
}

func TestAggregateTempoExceptions(t *testing.T) {
	raw := `{"traces":[
	  {"spanSets":[{"matched":14,"spans":[
	    ` + exceptionSpan("1500", "checkout", "TimeoutError", "timeout after 30 ms") + `,
	    ` + exceptionSpan("1600", "checkout", "TimeoutError", "timeout after 45 ms") + `,
	    ` + exceptionSpan("1700", "checkout", "", "boom") + `,
	    ` + exceptionSpan("1800", "checkout", "TimeoutError", "") + `
	  ]}]},
	  {"spanSet":{"attributes":` + exceptionAttrs("cart", "", "") + `,"spans":[
	    {"startTimeUnixNano":"2500","attributes":` + exceptionAttrs("", "TimeoutError", "timeout after 30 ms") + `}
	  ]}}
	]}`
	var resp tempoSpanSearchResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))

	got := aggregateTempoExceptions(&resp)
	assert.Equal(t, 2, got.TracesSampled)
	assert.Equal(t, 10, got.SpansOmitted, "14 matched, 4 returned")
	require.Len(t, got.Exceptions, 3, "the span with no message is skipped")

	byKey := map[string]tempoExceptionGroup{}
	for _, g := range got.Exceptions {
		byKey[g.Service+"|"+g.Type] = g
	}

	timeout := byKey["checkout|TimeoutError"]
	assert.Equal(t, "timeout after <num> ms", timeout.Message)
	assert.Equal(t, 2, timeout.Occurrences)
	assert.Equal(t, time.Unix(0, 1600).UTC(), timeout.LastSeen)
	assert.Equal(t, "timeout after <num> ms", got.Exceptions[0].Message, "most occurrences first")

	// The span set's service applies when the span has none.
	assert.Equal(t, 1, byKey["cart|TimeoutError"].Occurrences)

	assert.Equal(t, "boom", byKey["checkout|Unknown"].Message, "a missing type gets the placeholder")
}

func TestTracesDrilldownURL(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)

	got, ok := tracesDrilldownURL("https://stack.grafana.net/", 7, "tempo-uid", []tempoFilter{
		{Scope: "resource", Tag: "service.name", Operator: "=", Value: "a|b,c#d"},
	}, from, to, "errors", "exceptions")
	require.True(t, ok)
	q := mustParseQuery(t, got)
	assert.Equal(t, "/a/grafana-exploretraces-app/explore", mustParseURL(t, got).Path)
	assert.Equal(t, "errors", q.Get("var-metric"))
	assert.Equal(t, "exceptions", q.Get("actionView"))
	assert.Equal(t, "tempo-uid", q.Get("var-ds"))
	assert.Equal(t, "7", q.Get("orgId"))
	assert.Equal(t, "1704067200000", q.Get("from"))
	assert.Equal(t, "1704070800000", q.Get("to"))
	assert.Equal(t, []string{"resource.service.name|=|a__gfp__b__gfc__c__gfh__d"}, q["var-filters"])

	noFilters, ok := tracesDrilldownURL("https://stack.grafana.net", 0, "tempo-uid", nil, from, to, "errors", "exceptions")
	require.True(t, ok)
	noQ := mustParseQuery(t, noFilters)
	assert.Empty(t, noQ["var-filters"], "no filters means every service")
	assert.Empty(t, noQ.Get("orgId"))

	for name, f := range map[string]tempoFilter{
		"empty value":  {Scope: "span", Tag: "a", Operator: "=", Value: ""},
		"escape token": {Scope: "span", Tag: "a", Operator: "=", Value: "x__gfp__y"},
	} {
		_, ok := tracesDrilldownURL("https://stack.grafana.net", 0, "uid", []tempoFilter{f}, from, to, "errors", "exceptions")
		assert.False(t, ok, name)
	}
	_, ok = tracesDrilldownURL("stack.grafana.net", 0, "uid", nil, from, to, "errors", "exceptions")
	assert.False(t, ok, "host without a scheme")
	_, ok = tracesDrilldownURL("https://stack.grafana.net", 0, "", nil, from, to, "errors", "exceptions")
	assert.False(t, ok, "missing datasource")
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	return u
}

func mustParseQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	return mustParseURL(t, raw).Query()
}

func TestParseFlatSpansetFilters(t *testing.T) {
	got, ok := parseFlatSpansetFilters(`{ resource.service.name = "check&&out" && span.http.status_code = 500 && event.exception.type =~ "A.*" }`)
	require.True(t, ok)
	assert.Equal(t, []tempoFilter{
		{Scope: "resource", Tag: "service.name", Operator: "=", Value: "check&&out"},
		{Scope: "span", Tag: "http.status_code", Operator: "=", Value: "500"},
		{Scope: "event", Tag: "exception.type", Operator: "=~", Value: "A.*"},
	}, got)

	for _, expr := range []string{
		``, `{}`, `{ span.a = 1 || span.b = 2 }`, `{ span.a >= 1 }`, `{ duration > 1s }`, `{ status = error }`,
		`{ span.a = 1 } | count() > 1`, `{ span.a = 1 } { span.b = 2 }`, `{ span.a = "unterminated }`, `{ span.a = }`,
	} {
		_, ok := parseFlatSpansetFilters(expr)
		assert.False(t, ok, expr)
	}
}

func TestAttachTempoExceptionLinks(t *testing.T) {
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	newResult := func() *tempoExceptionsResult {
		return &tempoExceptionsResult{Exceptions: []tempoExceptionGroup{
			{Service: "checkout", Type: "TimeoutError"},
			{Service: "cart", Type: "Unknown"},
		}}
	}

	t.Run("every service", func(t *testing.T) {
		r := newResult()
		attachTempoExceptionLinks(r, "https://s.example", 0, "uid", "", from, to)
		assert.Empty(t, mustParseQuery(t, r.ExceptionsURL)["var-filters"])
		assert.Equal(t, []string{"resource.service.name|=|checkout", "event.exception.type|=|TimeoutError"}, mustParseQuery(t, r.Exceptions[0].URL)["var-filters"])
		assert.Equal(t, []string{"resource.service.name|=|cart"}, mustParseQuery(t, r.Exceptions[1].URL)["var-filters"], "no exception.type filter for Unknown")
	})

	t.Run("blank spanset links like every service", func(t *testing.T) {
		for _, filter := range []string{"{}", "{ }", "  {  }  "} {
			r := newResult()
			attachTempoExceptionLinks(r, "https://s.example", 0, "uid", filter, from, to)
			require.NotEmpty(t, r.ExceptionsURL, "filter %q", filter)
			assert.Empty(t, mustParseQuery(t, r.ExceptionsURL)["var-filters"], "filter %q", filter)
			assert.Equal(t, []string{"resource.service.name|=|checkout", "event.exception.type|=|TimeoutError"}, mustParseQuery(t, r.Exceptions[0].URL)["var-filters"], "filter %q", filter)
		}
	})

	t.Run("caller filter is kept and not duplicated", func(t *testing.T) {
		r := newResult()
		attachTempoExceptionLinks(r, "https://s.example", 0, "uid", `{ resource.service.name = "checkout" }`, from, to)
		assert.Equal(t, []string{"resource.service.name|=|checkout"}, mustParseQuery(t, r.ExceptionsURL)["var-filters"])
		assert.Equal(t, []string{"resource.service.name|=|checkout", "event.exception.type|=|TimeoutError"}, mustParseQuery(t, r.Exceptions[0].URL)["var-filters"])
	})

	t.Run("unsupported filter gets no links", func(t *testing.T) {
		r := newResult()
		attachTempoExceptionLinks(r, "https://s.example", 0, "uid", `{ span.http.status_code >= 500 }`, from, to)
		assert.Empty(t, r.ExceptionsURL)
		assert.Empty(t, r.Exceptions[0].URL)
	})
}

func TestRenderTempoExceptionsMarkdown(t *testing.T) {
	t.Run("no link column without links", func(t *testing.T) {
		r := &tempoExceptionsResult{Exceptions: []tempoExceptionGroup{{
			Service: "a", Type: "T", Message: "m", Occurrences: 3,
			LastSeen: time.Date(2026, 11, 25, 8, 57, 12, 0, time.UTC),
		}}}
		out := renderTempoExceptionsMarkdown(r)
		assert.Contains(t, out, "| SERVICE | TYPE | OCCURRENCES | LAST_SEEN | MESSAGE |\n")
		assert.Contains(t, out, "| a | T | 3 | 11-25 08:57:12 | m |")
		assert.NotContains(t, out, "LINK")
	})

	t.Run("empty", func(t *testing.T) {
		assert.Equal(t, "no exceptions found\n", renderTempoExceptionsMarkdown(&tempoExceptionsResult{}))
	})

	t.Run("pipes in cells are escaped", func(t *testing.T) {
		assert.Equal(t, `a \| b c`, tempoMarkdownCell("a | b\n  c"))
	})
}

func TestQueryTempoExceptions(t *testing.T) {
	var captured url.Values
	var capturedPath string
	ts, cleanup := tempoTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		captured = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"traces":[{"spanSets":[{"matched":2,"spans":[` +
			exceptionSpan("1500", "checkout", "TimeoutError", "timeout after 30 ms") + `]}]}]}`))
	})
	defer cleanup()

	call := tempoTestContext(t, ts.URL)
	result, err := call(makeTempoRequest("query_tempo_exceptions", map[string]any{
		"datasourceUid": "test-tempo",
		"query":         `{ resource.service.name = "checkout" }`,
		"start":         "2025-01-01T00:00:00Z",
		"end":           "2025-01-01T01:00:00Z",
		"limit":         1,
	}))
	require.NoError(t, err)
	require.False(t, result.IsError, "%v", result.Content)
	assert.Equal(t, "markdown", result.Meta["encoding"])
	assert.Equal(t, "exceptions", result.Meta["type"])

	assert.Equal(t, "/api/datasources/proxy/uid/test-tempo/api/search", capturedPath)
	assert.Equal(t, `{ (resource.service.name = "checkout") && status = error } | select(resource.service.name, event.exception.message, event.exception.type) with(most_recent=true)`, captured.Get("q"))
	assert.Equal(t, "1", captured.Get("limit"))
	assert.Equal(t, "10", captured.Get("spss"))
	assert.Equal(t, "1735689600", captured.Get("start"))
	assert.Equal(t, "1735693200", captured.Get("end"))

	text := result.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, text, "| SERVICE | TYPE | OCCURRENCES | LAST_SEEN | MESSAGE | LINK |")
	assert.Contains(t, text, "| checkout | TimeoutError | 1 | 01-01 00:00:00 | timeout after <num> ms | [open](")
	assert.Contains(t, text, "[Open Exceptions tab](")
	assert.Contains(t, text, "Tempo omitted 1 matching spans")
	assert.Contains(t, text, "Counts use the first 1 traces")
	assert.NotContains(t, text, "```", "no JSON block")
}

func TestQueryTempoExceptions_Defaults(t *testing.T) {
	var captured url.Values
	ts, cleanup := tempoTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		captured = r.URL.Query()
		_, _ = w.Write([]byte(`{"traces":[]}`))
	})
	defer cleanup()

	result, err := tempoTestContext(t, ts.URL)(makeTempoRequest("query_tempo_exceptions", map[string]any{"datasourceUid": "test-tempo"}))
	require.NoError(t, err)
	require.False(t, result.IsError, "%v", result.Content)
	assert.Equal(t, "300", captured.Get("limit"))
	assert.True(t, strings.HasPrefix(captured.Get("q"), "{ status = error } | select("))
	text := result.Content[0].(*mcp.TextContent).Text
	assert.True(t, strings.HasPrefix(text, "no exceptions found\n"))
	assert.Contains(t, text, "[Open Exceptions tab](", "the whole-query link still applies")
}

func TestQueryTempoExceptions_ParseErrorHint(t *testing.T) {
	ts, cleanup := tempoTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "parse error at line 1, col 22: syntax error: unexpected IDENTIFIER", http.StatusBadRequest)
	})
	defer cleanup()

	result, err := tempoTestContext(t, ts.URL)(makeTempoRequest("query_tempo_exceptions", map[string]any{
		"datasourceUid": "test-tempo",
		"query":         `{ resource.service.name = checkout }`,
	}))
	require.NoError(t, err)
	require.True(t, result.IsError)
	text := result.Content[0].(*mcp.TextContent).Text
	assert.Contains(t, text, "parse error at line 1")
	assert.Contains(t, text, "one TraceQL spanset")
	assert.NotContains(t, text, "quantile_over_time", "the metrics example does not apply to a span search")
	assert.NotContains(t, text, "get_tempo_traceql_docs", "the metrics docs pointer does not apply to a span search")
}

func TestAnnotateTempoExceptionsParseError_PassesThroughOtherErrors(t *testing.T) {
	msg := "tempo API returned 500: boom"
	assert.Equal(t, msg, annotateTempoExceptionsParseError(msg))
}

func TestQueryTempoExceptions_Errors(t *testing.T) {
	ts, cleanup := tempoTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	defer cleanup()
	call := tempoTestContext(t, ts.URL)

	for name, args := range map[string]map[string]any{
		"limit too high": {"datasourceUid": "test-tempo", "limit": 301},
		"negative limit": {"datasourceUid": "test-tempo", "limit": -1},
		"pipeline":       {"datasourceUid": "test-tempo", "query": `{ a.b = 1 } | count() > 1`},
		"bad start":      {"datasourceUid": "test-tempo", "start": "not-a-time"},
		"tempo error":    {"datasourceUid": "test-tempo"},
	} {
		t.Run(name, func(t *testing.T) {
			result, err := call(makeTempoRequest("query_tempo_exceptions", args))
			require.NoError(t, err)
			assert.True(t, result.IsError)
		})
	}
}
