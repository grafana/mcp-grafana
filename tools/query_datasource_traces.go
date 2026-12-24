package tools

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

// query_datasource returns a trace frame (meta.preferredVisualisationType "trace", as Jaeger, Tempo, Zipkin and other
// tracing data sources send for a trace by ID) as a compact span tree in place of the raw frame. The raw frame repeats
// every tag, log and resource attribute on every row, about 1.5 KB per span, so an ordinary trace of 40 spans is over
// the 32 KB limit of the tool (grafana/mcp-grafana#1901).
const (
	// traceCollapseMin is the smallest number of leaf siblings with the same service and operation that are shown as
	// one line.
	traceCollapseMin = 3
	// traceMinTreeBytes is the smallest span tree budget worth returning for one trace.
	traceMinTreeBytes = 1 << 10
	// traceTopServices is the number of services listed in selfTimeMsByService.
	traceTopServices = 10
	// traceMaxMessageRunes caps the error message on a line of the tree.
	traceMaxMessageRunes = 120
)

// dsTraceResult is one trace frame of a query_datasource result, in the traces list of the result.
type dsTraceResult struct {
	RefID      string  `json:"refId"`
	TraceID    string  `json:"traceId"`
	Spans      int     `json:"spans"`
	Services   int     `json:"services"`
	DurationMs float64 `json:"durationMs"`
	ErrorSpans int     `json:"errorSpans"`
	// SelfTimeMsByService is the time that spans of each service spent outside their children, for the services
	// with the most.
	SelfTimeMsByService map[string]float64 `json:"selfTimeMsByService,omitempty"`
	// Tree has one line per span, children indented by two spaces under their parent.
	Tree string `json:"tree"`
	// OmittedSpans counts the spans left out of the tree to fit the size limit.
	OmittedSpans int    `json:"omittedSpans,omitempty"`
	Partial      bool   `json:"partial,omitempty"`
	Message      string `json:"message,omitempty"`

	roots []*traceNode
}

// dsTraceTreeFormat says how to read a tree. It is sent once per result, not once per trace.
const dsTraceTreeFormat = "One line per span: service, operation, start offset from the trace start, duration, " +
	"then http=<status> and ERROR with its message where present. Children are indented by two spaces. " +
	"\"(N spans)\" is N sibling spans with the same service, operation and HTTP status, with their total and longest duration. " +
	"\"... N more spans\" stands for spans left out to fit the size limit: query fewer traces at once to see more."

// traceNode is a span, or a group of collapsed leaf siblings, in the tree.
type traceNode struct {
	service, operation string
	startMs, durMs     float64
	failed             bool
	message            string
	httpStatus         string
	// count is the number of spans of a group, 1 for a span. For a group, durMs is the total and maxMs the longest.
	count    int
	maxMs    float64
	parent   *traceNode
	children []*traceNode
	keep     bool
}

func (n *traceNode) endMs() float64 { return n.startMs + n.durMs }

// splitDSTraceFrames takes the trace frames out of the results of /api/ds/query. It gives the results without them,
// and a trace for each. Results with no trace frame are returned as they came. A trace frame that cannot be read stays
// in the results.
func splitDSTraceFrames(raw json.RawMessage) (json.RawMessage, []*dsTraceResult, error) {
	if !bytes.Contains(raw, []byte(`"trace"`)) {
		return raw, nil, nil
	}
	var results map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &results); err != nil {
		return raw, nil, nil
	}
	refIDs := slices.Sorted(func(yield func(string) bool) {
		for k := range results {
			if !yield(k) {
				return
			}
		}
	})
	var traces []*dsTraceResult
	for _, refID := range refIDs {
		result := results[refID]
		var frames []json.RawMessage
		if err := json.Unmarshal(result["frames"], &frames); err != nil || len(frames) == 0 {
			continue
		}
		kept := make([]json.RawMessage, 0, len(frames))
		for _, frameJSON := range frames {
			trace := dsTraceFromFrame(refID, frameJSON)
			if trace == nil {
				kept = append(kept, frameJSON)
				continue
			}
			traces = append(traces, trace)
		}
		if len(kept) == len(frames) {
			continue
		}
		body, err := json.Marshal(kept)
		if err != nil {
			return nil, nil, err
		}
		result["frames"] = body
	}
	if len(traces) == 0 {
		return raw, nil, nil
	}
	body, err := json.Marshal(results)
	if err != nil {
		return nil, nil, err
	}
	return body, traces, nil
}

// dsTraceFromFrame reads a trace frame, or gives nil for a frame of another kind or one that cannot be read.
func dsTraceFromFrame(refID string, frameJSON json.RawMessage) *dsTraceResult {
	var head struct {
		Schema struct {
			Meta struct {
				PreferredVisualisationType string `json:"preferredVisualisationType"`
			} `json:"meta"`
		} `json:"schema"`
	}
	if json.Unmarshal(frameJSON, &head) != nil || head.Schema.Meta.PreferredVisualisationType != string(data.VisTypeTrace) {
		return nil
	}
	frame := &data.Frame{}
	if err := json.Unmarshal(frameJSON, frame); err != nil || frame.Rows() == 0 {
		return nil
	}
	traceID := frameString(frame, "traceID", 0)
	trace, _, err := tempoTraceFromFrames(traceID, data.Frames{frame})
	if err != nil {
		return nil
	}
	return newDSTraceResult(refID, trace)
}

// newDSTraceResult builds the span tree and the summary of a trace.
func newDSTraceResult(refID string, trace *tempoTrace) *dsTraceResult {
	result := &dsTraceResult{RefID: refID, TraceID: trace.TraceID, Partial: trace.Partial, Message: trace.Message}
	nodes := map[string]*traceNode{}
	var order []*traceNode
	parents := map[*traceNode]string{}
	services := map[string]bool{}
	start, end := math.Inf(1), math.Inf(-1)
	for _, svc := range trace.Services {
		services[svc.ServiceName] = true
		for _, span := range svc.Spans {
			n := &traceNode{
				service:    svc.ServiceName,
				operation:  span.Name,
				startMs:    span.StartTimeMs,
				durMs:      span.DurationMs,
				failed:     traceSpanFailed(span),
				httpStatus: traceHTTPStatus(span.Attributes),
				count:      1,
			}
			if n.failed {
				n.message = traceErrorMessage(span)
				result.ErrorSpans++
			}
			start, end = math.Min(start, n.startMs), math.Max(end, n.endMs())
			order = append(order, n)
			if span.SpanID != "" {
				nodes[span.SpanID] = n
			}
			parents[n] = span.ParentSpanID
		}
	}
	result.Spans = len(order)
	result.Services = len(services)
	if len(order) == 0 {
		return result
	}
	result.DurationMs = roundMs(end - start)

	// Link each span to its parent. A span whose parent is not in the frame is a root, as in a partial trace.
	for _, n := range order {
		if p := nodes[parents[n]]; p != nil && p != n {
			n.parent = p
			p.children = append(p.children, n)
		}
	}
	var roots []*traceNode
	for _, n := range order {
		if n.parent == nil {
			roots = append(roots, n)
		}
	}
	roots = breakTraceCycles(order, roots)

	selfTime := map[string]float64{}
	var walk func(n *traceNode)
	walk = func(n *traceNode) {
		slices.SortStableFunc(n.children, func(a, b *traceNode) int { return cmp.Compare(a.startMs, b.startMs) })
		selfTime[n.service] += traceSelfTime(n)
		for _, c := range n.children {
			walk(c)
		}
		n.children = collapseTraceSiblings(n.children)
		for _, c := range n.children {
			c.parent = n
			c.startMs -= start
		}
	}
	slices.SortStableFunc(roots, func(a, b *traceNode) int { return cmp.Compare(a.startMs, b.startMs) })
	for _, r := range roots {
		walk(r)
		r.startMs -= start
	}
	result.roots = roots
	result.SelfTimeMsByService = topTraceServices(selfTime)
	return result
}

// breakTraceCycles makes a root of a span in a cycle of parent links, which no root reaches.
func breakTraceCycles(order, roots []*traceNode) []*traceNode {
	seen := make(map[*traceNode]bool, len(order))
	var visit func(n *traceNode)
	visit = func(n *traceNode) {
		seen[n] = true
		for _, c := range n.children {
			if !seen[c] {
				visit(c)
			}
		}
	}
	for _, r := range roots {
		visit(r)
	}
	for _, n := range order {
		if seen[n] {
			continue
		}
		p := n.parent
		p.children = slices.DeleteFunc(p.children, func(c *traceNode) bool { return c == n })
		n.parent = nil
		roots = append(roots, n)
		visit(n)
	}
	return roots
}

// traceSelfTime is the time of a span that none of its children covers.
func traceSelfTime(n *traceNode) float64 {
	covered, cursor := 0.0, n.startMs
	for _, c := range n.children { // sorted by start
		s, e := math.Max(c.startMs, cursor), math.Min(c.endMs(), n.endMs())
		if e > s {
			covered += e - s
			cursor = e
		}
	}
	return math.Max(0, n.durMs-covered)
}

// collapseTraceSiblings replaces leaf siblings with the same service, operation and HTTP status, none of them failed, by
// one group at the place of the first. The status is part of the key so that a group never hides a 5xx response that
// no tag marks as failed.
func collapseTraceSiblings(children []*traceNode) []*traceNode {
	if len(children) < traceCollapseMin {
		return children
	}
	type key struct{ service, operation, httpStatus string }
	members := map[key][]*traceNode{}
	for _, c := range children {
		if len(c.children) == 0 && !c.failed {
			k := key{c.service, c.operation, c.httpStatus}
			members[k] = append(members[k], c)
		}
	}
	out := make([]*traceNode, 0, len(children))
	for _, c := range children {
		k := key{c.service, c.operation, c.httpStatus}
		group := members[k]
		if len(group) < traceCollapseMin || len(c.children) > 0 || c.failed {
			out = append(out, c)
			continue
		}
		if group[0] != c {
			continue
		}
		g := &traceNode{service: c.service, operation: c.operation, httpStatus: c.httpStatus, startMs: c.startMs, count: len(group)}
		for _, m := range group {
			g.durMs += m.durMs
			g.maxMs = math.Max(g.maxMs, m.durMs)
		}
		out = append(out, g)
	}
	return out
}

func topTraceServices(selfTime map[string]float64) map[string]float64 {
	names := make([]string, 0, len(selfTime))
	for name := range selfTime {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(selfTime[b], selfTime[a]), cmp.Compare(a, b)) })
	out := make(map[string]float64, min(len(names), traceTopServices))
	for _, name := range names[:min(len(names), traceTopServices)] {
		out[name] = roundMs(selfTime[name])
	}
	return out
}

// traceSpanFailed reports whether a span has an error status, an error tag, or an exception event.
func traceSpanFailed(span tempoTraceSpan) bool {
	if span.Status == "error" {
		return true
	}
	if v, ok := span.Attributes["error"]; ok && (v == true || v == "true") {
		return true
	}
	for _, e := range span.Events {
		if e.Name == "exception" {
			return true
		}
	}
	return false
}

func traceErrorMessage(span tempoTraceSpan) string {
	message := span.StatusMessage
	for _, key := range []string{"error.message", "exception.message", "otel.status_description"} {
		if message != "" {
			break
		}
		message, _ = span.Attributes[key].(string)
	}
	for _, e := range span.Events {
		if message != "" {
			break
		}
		if e.Name == "exception" {
			message, _ = e.Attributes["exception.message"].(string)
		}
	}
	message = strings.Join(strings.Fields(message), " ")
	if r := []rune(message); len(r) > traceMaxMessageRunes {
		message = string(r[:traceMaxMessageRunes]) + "..."
	}
	return message
}

func traceHTTPStatus(attributes map[string]any) string {
	for _, key := range []string{"http.response.status_code", "http.status_code"} {
		if v, ok := attributes[key]; ok && v != nil {
			return fmt.Sprint(v)
		}
	}
	return ""
}

// line is the line of a node in the tree, without its indentation.
func (n *traceNode) line() string {
	var b strings.Builder
	b.WriteString(n.service)
	b.WriteByte(' ')
	b.WriteString(n.operation)
	if n.count > 1 {
		fmt.Fprintf(&b, " (%d spans) +%s total %s, max %s", n.count, formatTraceMs(n.startMs), formatTraceMs(n.durMs), formatTraceMs(n.maxMs))
		if n.httpStatus != "" {
			b.WriteString(" http=")
			b.WriteString(n.httpStatus)
		}
		return b.String()
	}
	fmt.Fprintf(&b, " +%s %s", formatTraceMs(n.startMs), formatTraceMs(n.durMs))
	if n.httpStatus != "" {
		b.WriteString(" http=")
		b.WriteString(n.httpStatus)
	}
	if n.failed {
		b.WriteString(" ERROR")
		if n.message != "" {
			b.WriteString(": ")
			b.WriteString(n.message)
		}
	}
	return b.String()
}

func formatTraceMs(ms float64) string {
	switch {
	case ms >= 9.95 || ms == 0:
		return strconv.FormatFloat(math.Round(ms), 'f', -1, 64) + "ms"
	case ms >= 0.995:
		return strconv.FormatFloat(ms, 'f', 1, 64) + "ms"
	default:
		return strconv.FormatFloat(ms, 'f', 2, 64) + "ms"
	}
}

func roundMs(ms float64) float64 { return math.Round(ms*10) / 10 }

// render writes the tree of the trace in at most budget bytes, and sets Tree and OmittedSpans. The budget covers the
// tree as a JSON string and, when spans are left out, the omittedSpans field. With a tree too large for the budget, it
// keeps the roots, the failed spans and the spans that lead to them, the slowest path from each root, and then the
// longest spans, in that order, skipping any that do not fit, and counts the rest under their parents.
func (t *dsTraceResult) render(budget int) bool {
	all := t.renderKept(func(*traceNode) bool { return true })
	if jsonStringSize(all.tree) <= budget {
		t.Tree, t.OmittedSpans = all.tree, 0
		return true
	}
	candidates := t.candidates()
	for attempt := 0; attempt < 8; attempt++ {
		// Each attempt keeps fewer lines than the last until the tree fits.
		target := budget * (8 - attempt) / 8
		for _, n := range candidates {
			n.keep = false
		}
		cost := 0
		for _, n := range candidates {
			add := 0
			depth := 0
			for p := n; p != nil; p = p.parent {
				depth++
			}
			for p, d := n, depth; p != nil && !p.keep; p, d = p.parent, d-1 {
				add += 2*(d-1) + len(p.line()) + 2
			}
			if cost+add > target {
				// A smaller span later in the order may still fit.
				continue
			}
			cost += add
			for p := n; p != nil && !p.keep; p = p.parent {
				p.keep = true
			}
		}
		kept := t.renderKept(func(n *traceNode) bool { return n.keep })
		if kept.lines > 0 && jsonStringSize(kept.tree)+omittedSpansFieldSize(kept.omitted) <= budget {
			t.Tree, t.OmittedSpans = kept.tree, kept.omitted
			return true
		}
	}
	return false
}

// candidates are the nodes in the order that render keeps them.
func (t *dsTraceResult) candidates() []*traceNode {
	var all, failed []*traceNode
	var walk func(n *traceNode)
	walk = func(n *traceNode) {
		all = append(all, n)
		if n.failed {
			failed = append(failed, n)
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	for _, r := range t.roots {
		walk(r)
	}
	out := slices.Clone(t.roots)
	out = append(out, failed...)
	for _, r := range t.roots {
		for n := r; len(n.children) > 0; {
			n = slices.MaxFunc(n.children, func(a, b *traceNode) int { return cmp.Compare(a.durMs, b.durMs) })
			out = append(out, n)
		}
	}
	byDuration := slices.Clone(all)
	slices.SortStableFunc(byDuration, func(a, b *traceNode) int { return cmp.Compare(b.durMs, a.durMs) })
	return append(out, byDuration...)
}

type renderedTree struct {
	tree           string
	lines, omitted int
}

func (t *dsTraceResult) renderKept(keep func(*traceNode) bool) renderedTree {
	var b strings.Builder
	var out renderedTree
	newline := func() {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
	}
	var walk func(n *traceNode, depth int)
	walk = func(n *traceNode, depth int) {
		newline()
		b.WriteString(strings.Repeat("  ", depth))
		b.WriteString(n.line())
		out.lines++
		omitted := 0
		for _, c := range n.children {
			if keep(c) {
				walk(c, depth+1)
			} else {
				omitted += traceSpanCount(c)
			}
		}
		if omitted > 0 {
			newline()
			noun := "spans"
			if omitted == 1 {
				noun = "span"
			}
			fmt.Fprintf(&b, "%s... %d more %s", strings.Repeat("  ", depth+1), omitted, noun)
			out.omitted += omitted
		}
	}
	for _, r := range t.roots {
		if keep(r) {
			walk(r, 0)
		} else {
			out.omitted += traceSpanCount(r)
		}
	}
	out.tree = b.String()
	return out
}

func traceSpanCount(n *traceNode) int {
	count := n.count
	for _, c := range n.children {
		count += traceSpanCount(c)
	}
	return count
}

// omittedSpansFieldSize is the size of the omittedSpans field of a result that leaves out n spans.
func omittedSpansFieldSize(n int) int {
	if n == 0 {
		return 0
	}
	return len(`,"omittedSpans":`) + len(strconv.Itoa(n))
}

// jsonStringSize is the size of s as a JSON string, quotes included.
func jsonStringSize(s string) int {
	body, _ := json.Marshal(s)
	return len(body)
}
