//go:build unit

package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testSpan is one row of a Jaeger trace frame, with times in milliseconds.
type testSpan struct {
	id, parent, service, operation string
	start, duration                float64
	tags                           string
}

// jaegerTraceFrame builds a trace frame shaped like the ones the Jaeger data
// source returns from /api/ds/query.
func jaegerTraceFrame(traceID string, spans []testSpan) *data.Frame {
	frame := data.NewFrame("A",
		data.NewField("traceID", nil, []string{}),
		data.NewField("spanID", nil, []string{}),
		data.NewField("parentSpanID", nil, []*string{}),
		data.NewField("operationName", nil, []string{}),
		data.NewField("serviceName", nil, []string{}),
		data.NewField("serviceTags", nil, []json.RawMessage{}),
		data.NewField("startTime", nil, []float64{}),
		data.NewField("duration", nil, []float64{}),
		data.NewField("logs", nil, []json.RawMessage{}),
		data.NewField("references", nil, []json.RawMessage{}),
		data.NewField("tags", nil, []json.RawMessage{}),
	)
	frame.RefID = "A"
	frame.SetMeta(&data.FrameMeta{
		PreferredVisualization: data.VisTypeTrace,
		Custom:                 map[string]any{"traceFormat": "jaeger"},
	})
	for _, s := range spans {
		var parent *string
		if s.parent != "" {
			parent = &s.parent
		}
		tags := s.tags
		if tags == "" {
			tags = "[]"
		}
		frame.AppendRow(traceID, s.id, parent, s.operation, s.service,
			json.RawMessage(fmt.Sprintf(`[{"key":"service.name","value":%q}]`, s.service)),
			1750000000000+s.start, s.duration, json.RawMessage(`[]`), json.RawMessage(`[]`), json.RawMessage(tags))
	}
	return frame
}

// dsResponse wraps frames per refId in a /api/ds/query response.
func dsResponse(t *testing.T, frames map[string][]*data.Frame) string {
	t.Helper()
	results := map[string]any{}
	for refID, fs := range frames {
		results[refID] = map[string]any{"status": 200, "frames": fs}
	}
	b, err := json.Marshal(map[string]any{"results": results})
	require.NoError(t, err)
	return string(b)
}

func checkoutTrace() []testSpan {
	spans := []testSpan{
		{id: "a", service: "frontend", operation: "GET /checkout", start: 0, duration: 1200, tags: `[{"key":"http.response.status_code","value":500}]`},
		{id: "b", parent: "a", service: "cart", operation: "GetCart", start: 5, duration: 40},
		{id: "c", parent: "a", service: "payment", operation: "Charge", start: 50, duration: 1100,
			tags: `[{"key":"error","value":true},{"key":"otel.status_description","value":"card   declined\nby bank"}]`},
	}
	for i := 0; i < 5; i++ {
		spans = append(spans, testSpan{id: fmt.Sprintf("r%d", i), parent: "c", service: "redis", operation: "GET", start: float64(60 + i*10), duration: float64(2 + i)})
	}
	return spans
}

func runTraceQuery(t *testing.T, response string) (*mcp.CallToolResult, datasourceValuesResult) {
	t.Helper()
	result, _, err := runDatasourceTool(t, queryDatasourceValues, `{"datasourceUid":"jaeger","queries":[{"refId":"A","query":"abc"}]}`, response)
	require.NoError(t, err)
	var out datasourceValuesResult
	if !result.IsError {
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &out))
	}
	return result, out
}

func resultFrames(t *testing.T, out datasourceValuesResult, refID string) []json.RawMessage {
	t.Helper()
	var results map[string]struct {
		Frames []json.RawMessage `json:"frames"`
	}
	require.NoError(t, json.Unmarshal(out.Results, &results))
	return results[refID].Frames
}

func TestDirectDatasourceReturnsTraceTree(t *testing.T) {
	response := dsResponse(t, map[string][]*data.Frame{"A": {jaegerTraceFrame("abc", checkoutTrace())}})
	result, out := runTraceQuery(t, response)
	require.False(t, result.IsError, result.Content)

	require.Len(t, out.Traces, 1)
	trace := out.Traces[0]
	assert.Equal(t, "A", trace.RefID)
	assert.Equal(t, "abc", trace.TraceID)
	assert.Equal(t, 8, trace.Spans)
	assert.Equal(t, 4, trace.Services)
	assert.Equal(t, float64(1200), trace.DurationMs)
	assert.Equal(t, 1, trace.ErrorSpans, "the http status alone does not mark a span as failed")
	assert.Equal(t, strings.Join([]string{
		"frontend GET /checkout +0ms 1200ms http=500",
		"  cart GetCart +5.0ms 40ms",
		"  payment Charge +50ms 1100ms ERROR: card declined by bank",
		"    redis GET (5 spans) +60ms total 20ms, max 6.0ms",
	}, "\n"), trace.Tree)
	assert.Equal(t, map[string]float64{"frontend": 60, "cart": 40, "payment": 1080, "redis": 20}, trace.SelfTimeMsByService)
	assert.Zero(t, trace.OmittedSpans)
	assert.Equal(t, dsTraceTreeFormat, out.TreeFormat)
	assert.Empty(t, resultFrames(t, out, "A"), "the trace frame is replaced by its tree")
}

func TestDirectDatasourceKeepsOtherFrames(t *testing.T) {
	result, out := runTraceQuery(t, dsQueryResponse)
	require.False(t, result.IsError)
	assert.Empty(t, out.Traces)
	assert.Empty(t, out.TreeFormat)
	assert.NotContains(t, result.Content[0].(*mcp.TextContent).Text, "traces")
}

func TestDirectDatasourceTraceSearchIsNotATree(t *testing.T) {
	// A search returns a table of traces, not one trace, so it stays a frame.
	frame := data.NewFrame("traces",
		data.NewField("traceID", nil, []string{"abc"}),
		data.NewField("traceName", nil, []string{"GET /checkout"}),
	)
	frame.SetMeta(&data.FrameMeta{PreferredVisualization: data.VisTypeTable})
	result, out := runTraceQuery(t, dsResponse(t, map[string][]*data.Frame{"A": {frame}}))
	require.False(t, result.IsError)
	assert.Empty(t, out.Traces)
	assert.Len(t, resultFrames(t, out, "A"), 1)
}

func TestDirectDatasourceLargeTraceFitsTheLimit(t *testing.T) {
	spans := []testSpan{{id: "root", service: "gateway", operation: "GET /batch", duration: 5000}}
	for i := 0; i < 3000; i++ {
		parent := "root"
		if i > 0 {
			parent = fmt.Sprintf("s%d", (i-1)/4)
		}
		s := testSpan{id: fmt.Sprintf("s%d", i), parent: parent, service: fmt.Sprintf("svc-%d", i%7),
			operation: fmt.Sprintf("op-%d", i), start: float64(i), duration: float64(1 + i%50)}
		if i == 2999 {
			s.duration = 4000
			s.tags = `[{"key":"otel.status_code","value":"ERROR"},{"key":"otel.status_description","value":"timeout"}]`
		}
		spans = append(spans, s)
	}
	response := dsResponse(t, map[string][]*data.Frame{"A": {jaegerTraceFrame("big", spans)}})
	require.Greater(t, len(response), directResultBytes*8)

	result, out := runTraceQuery(t, response)
	require.False(t, result.IsError, result.Content)
	assert.LessOrEqual(t, len(result.Content[0].(*mcp.TextContent).Text), directResultBytes)
	trace := out.Traces[0]
	assert.Equal(t, 3001, trace.Spans)
	assert.Positive(t, trace.OmittedSpans)
	assert.Contains(t, trace.Tree, "ERROR: timeout", "failed spans are kept")
	assert.True(t, strings.HasPrefix(trace.Tree, "gateway GET /batch"), "the root is kept")
	assert.Contains(t, trace.Tree, "more spans")
	assert.Len(t, trace.SelfTimeMsByService, 8)
}

func TestDirectDatasourceSeveralTraces(t *testing.T) {
	response := dsResponse(t, map[string][]*data.Frame{
		"A": {jaegerTraceFrame("one", checkoutTrace())},
		"B": {jaegerTraceFrame("two", checkoutTrace()[:2])},
	})
	result, _, err := runDatasourceTool(t, queryDatasourceValues, `{"datasourceUid":"jaeger","queries":[{"refId":"A","query":"one"},{"refId":"B","query":"two"}]}`, response)
	require.NoError(t, err)
	require.False(t, result.IsError)
	var out datasourceValuesResult
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &out))
	require.Len(t, out.Traces, 2)
	assert.Equal(t, "one", out.Traces[0].TraceID)
	assert.Equal(t, "two", out.Traces[1].TraceID)
	assert.Equal(t, 2, out.Traces[1].Spans)
}

func TestTraceTreeOrphansAndCycles(t *testing.T) {
	trace := newDSTraceResult("A", &tempoTrace{TraceID: "x", Services: []tempoTraceService{{ServiceName: "svc", Spans: []tempoTraceSpan{
		{SpanID: "a", ParentSpanID: "b", Name: "one", StartTimeMs: 0, DurationMs: 10},
		{SpanID: "b", ParentSpanID: "a", Name: "two", StartTimeMs: 1, DurationMs: 5},
		{SpanID: "c", ParentSpanID: "missing", Name: "three", StartTimeMs: 2, DurationMs: 1},
	}}}})
	require.True(t, trace.render(directResultBytes))
	assert.Equal(t, 3, strings.Count(trace.Tree, "\n")+1, "every span appears once")
	assert.Contains(t, trace.Tree, "svc three +2.0ms 1.0ms")
}

func TestFormatTraceMs(t *testing.T) {
	for ms, want := range map[float64]string{0: "0ms", 0.042: "0.04ms", 0.999: "1.0ms", 1.26: "1.3ms", 9.96: "10ms", 18120.4: "18120ms"} {
		assert.Equal(t, want, formatTraceMs(ms), ms)
	}
}

func TestTraceErrorMessageIsShort(t *testing.T) {
	span := tempoTraceSpan{Status: "error", StatusMessage: strings.Repeat("é", 500)}
	msg := traceErrorMessage(span)
	assert.Equal(t, traceMaxMessageRunes+3, len([]rune(msg)))
	assert.True(t, strings.HasSuffix(msg, "..."))
}

func TestDirectDatasourceReturnsTempoTraceTree(t *testing.T) {
	// Tempo frames carry the status in a statusCode column.
	frame := testTraceFrame(testTraceData("stack"))
	frame.Meta.PreferredVisualization = data.VisTypeTrace
	result, out := runTraceQuery(t, dsResponse(t, map[string][]*data.Frame{"A": {frame}}))
	require.False(t, result.IsError, result.Content)
	require.Len(t, out.Traces, 1)
	assert.Equal(t, 2, out.Traces[0].Spans)
	assert.Equal(t, 1, out.Traces[0].ErrorSpans, "a span with an exception event failed")
	assert.True(t, strings.HasPrefix(out.Traces[0].Tree, "checkout POST /checkout +0ms 125ms ERROR"), out.Traces[0].Tree)
}

func TestTraceTreeBudgetCoversOmittedSpans(t *testing.T) {
	var spans []tempoTraceSpan
	spans = append(spans, tempoTraceSpan{SpanID: "root", Name: "GET /orders", DurationMs: 900})
	for i := 0; i < 400; i++ {
		spans = append(spans, tempoTraceSpan{SpanID: fmt.Sprintf("s%d", i), ParentSpanID: "root",
			Name: fmt.Sprintf("SELECT orders shard %d", i), StartTimeMs: float64(i), DurationMs: float64(i%37 + 1)})
	}
	truncated := 0
	for budget := traceMinTreeBytes; budget < 12_000; budget += 37 {
		trace := newDSTraceResult("A", &tempoTrace{TraceID: "x", Services: []tempoTraceService{{ServiceName: "db", Spans: spans}}})
		if !trace.render(budget) || trace.OmittedSpans == 0 {
			continue
		}
		truncated++
		size := jsonStringSize(trace.Tree) + omittedSpansFieldSize(trace.OmittedSpans)
		assert.LessOrEqual(t, size, budget, "budget %d", budget)
	}
	assert.Positive(t, truncated, "some budgets truncate the tree")
}

func TestTraceTreeKeepsLaterFailuresThatFit(t *testing.T) {
	// The first failed span sits at the end of a long chain that cannot fit; a later, shallow failure can.
	spans := []tempoTraceSpan{{SpanID: "root", Name: "GET /checkout", DurationMs: 1000}}
	parent := "root"
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("deep%d", i)
		span := tempoTraceSpan{SpanID: id, ParentSpanID: parent, Name: fmt.Sprintf("middleware layer number %d", i), StartTimeMs: 1, DurationMs: 900}
		if i == 59 {
			span.Status, span.StatusMessage = "error", "deep failure"
		}
		spans = append(spans, span)
		parent = id
	}
	spans = append(spans, tempoTraceSpan{SpanID: "late", ParentSpanID: "root", Name: "Charge", StartTimeMs: 950, DurationMs: 20,
		Status: "error", StatusMessage: "card declined"})
	trace := newDSTraceResult("A", &tempoTrace{TraceID: "x", Services: []tempoTraceService{{ServiceName: "svc", Spans: spans}}})
	require.True(t, trace.render(traceMinTreeBytes))
	assert.Positive(t, trace.OmittedSpans)
	assert.Contains(t, trace.Tree, "svc Charge +950ms 20ms ERROR: card declined")
}

func TestTraceTreeGroupsKeepHTTPStatus(t *testing.T) {
	spans := []tempoTraceSpan{{SpanID: "root", Name: "GET /search", DurationMs: 100}}
	for i := 0; i < 6; i++ {
		status := 200
		if i%2 == 1 {
			status = 503
		}
		spans = append(spans, tempoTraceSpan{SpanID: fmt.Sprintf("c%d", i), ParentSpanID: "root", Name: "GET /backend",
			StartTimeMs: float64(i), DurationMs: 5, Attributes: map[string]any{"http.status_code": status}})
	}
	trace := newDSTraceResult("A", &tempoTrace{TraceID: "x", Services: []tempoTraceService{{ServiceName: "svc", Spans: spans}}})
	require.True(t, trace.render(directResultBytes))
	assert.Contains(t, trace.Tree, "svc GET /backend (3 spans) +0ms total 15ms, max 5.0ms http=200")
	assert.Contains(t, trace.Tree, "svc GET /backend (3 spans) +1.0ms total 15ms, max 5.0ms http=503")
}
