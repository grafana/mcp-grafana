package tools

import (
	"strconv"
	"strings"
)

// tempoFilter is one scope.tag op value comparison from a flat, &&-joined
// TraceQL spanset, such as the `span.http.status_code = 500` in
// `{ span.http.status_code = 500 }`.
type tempoFilter struct {
	Scope    string // span, resource, trace, parent, instrumentation, event
	Tag      string // e.g. "http.status_code", "service.name"
	Operator string // one of =, !=, >, <, =~, !~
	Value    string
}

// isTempoFilterScope reports whether scope is an attribute scope that Traces
// Drilldown's var-filters encoding recognizes with a "." separator. Unscoped
// intrinsics (duration, status, kind, name, ...) are separated with ":" by
// Drilldown and are deliberately unsupported, so filters using them get no
// Drilldown link rather than an inaccurate one. Event intrinsics such as
// event:name use a colon and stay unsupported too.
func isTempoFilterScope(scope string) bool {
	switch scope {
	case "span", "resource", "trace", "parent", "instrumentation", "event":
		return true
	default:
		return false
	}
}

// parseFlatSpansetFilters extracts &&-joined scope.tag op value comparisons
// from a single, non-nested TraceQL spanset. Anything else (||, nested
// spansets, pipeline or structural stages, unscoped intrinsics, >= and <=)
// returns ok=false.
func parseFlatSpansetFilters(expr string) ([]tempoFilter, bool) {
	spanset, rest, ok := splitTempoSpanset(strings.TrimSpace(expr))
	if !ok || strings.TrimSpace(rest) != "" {
		return nil, false
	}
	spanset = strings.TrimSpace(spanset)
	if spanset == "" || indexOutsideQuotes(spanset, "||") >= 0 {
		return nil, false
	}

	var filters []tempoFilter
	for _, part := range splitOutsideQuotes(spanset, "&&") {
		f, ok := parseTempoComparison(strings.TrimSpace(part))
		if !ok {
			return nil, false
		}
		filters = append(filters, f)
	}
	return filters, len(filters) > 0
}

// splitTempoSpanset separates the leading {...} spanset from the remainder of
// expr, tracking brace depth outside quoted strings.
func splitTempoSpanset(expr string) (inner, rest string, ok bool) {
	if !strings.HasPrefix(expr, "{") {
		return "", "", false
	}
	depth := 0
	inQuotes := false
	escaped := false
	for i, c := range expr {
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
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return expr[1:i], strings.TrimSpace(expr[i+1:]), true
			}
		}
	}
	return "", "", false
}

func parseTempoComparison(part string) (tempoFilter, bool) {
	// Longer operators must be tried before their prefixes so ">=" is not
	// misread as ">" with the value "=500". The search skips quoted content so
	// an operator inside a value is not mistaken for the real one.
	for _, op := range []string{"!=", "=~", "!~", ">=", "<=", "=", ">", "<"} {
		idx := indexOutsideQuotes(part, op)
		if idx <= 0 {
			continue
		}
		if op == ">=" || op == "<=" {
			return tempoFilter{}, false
		}
		scope, tag, ok := splitTempoScopedTag(strings.TrimSpace(part[:idx]))
		if !ok {
			return tempoFilter{}, false
		}
		value, ok := parseTempoComparisonValue(strings.TrimSpace(part[idx+len(op):]))
		if !ok {
			return tempoFilter{}, false
		}
		return tempoFilter{Scope: scope, Tag: tag, Operator: op, Value: value}, true
	}
	return tempoFilter{}, false
}

func splitTempoScopedTag(key string) (scope, tag string, ok bool) {
	dot := strings.Index(key, ".")
	if dot <= 0 || dot == len(key)-1 {
		return "", "", false
	}
	scope, tag = key[:dot], key[dot+1:]
	if !isTempoFilterScope(scope) {
		return "", "", false
	}
	return scope, tag, true
}

// parseTempoComparisonValue accepts a double-quoted string, which it unquotes,
// or a bare token such as a number, duration or boolean.
func parseTempoComparisonValue(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if strings.HasPrefix(raw, `"`) {
		if len(raw) < 2 || !strings.HasSuffix(raw, `"`) {
			return "", false
		}
		v, err := strconv.Unquote(raw)
		return v, err == nil
	}
	if strings.ContainsAny(raw, ` "`) {
		return "", false
	}
	return raw, true
}

// indexOutsideQuotes returns the index of the first sub in s outside a
// double-quoted string, or -1.
func indexOutsideQuotes(s, sub string) int {
	inQuotes := false
	escaped := false
	for i := range len(s) {
		c := s[i]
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
		case strings.HasPrefix(s[i:], sub):
			return i
		}
	}
	return -1
}

// splitOutsideQuotes splits s on sep wherever sep is outside a quoted string.
func splitOutsideQuotes(s, sep string) []string {
	var parts []string
	for {
		idx := indexOutsideQuotes(s, sep)
		if idx < 0 {
			return append(parts, s)
		}
		parts = append(parts, s[:idx])
		s = s[idx+len(sep):]
	}
}
