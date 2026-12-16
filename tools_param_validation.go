package mcpgrafana

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// unknownArguments returns the top-level argument keys that do not match any
// schema property, so that a typo'd argument is rejected instead of silently
// dropped by the decoder. Matching is case-insensitive, mirroring
// encoding/json's fallback field matching. Non-object argument shapes are left
// to the decode path to report.
func unknownArguments(args any, properties map[string]any) []string {
	argMap, ok := args.(map[string]any)
	if !ok {
		return nil
	}
	var unknown []string
	for key := range argMap {
		if _, ok := properties[key]; ok {
			continue
		}
		if !hasKeyFold(properties, key) {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	return unknown
}

// hasKeyFold reports whether m contains a key equal to k under Unicode case
// folding.
func hasKeyFold[V any](m map[string]V, k string) bool {
	for name := range m {
		if strings.EqualFold(name, k) {
			return true
		}
	}
	return false
}

// unknownArgumentsError builds the error message for a call carrying unknown
// arguments. Listing the valid argument names makes the error self-correcting
// for LLM callers.
func unknownArgumentsError(unknown []string, properties map[string]any) string {
	var sb strings.Builder
	sb.WriteString("unknown argument")
	if len(unknown) > 1 {
		sb.WriteString("s")
	}
	for i, key := range unknown {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, " %q", key)
	}
	if len(properties) > 0 {
		known := make([]string, 0, len(properties))
		for name := range properties {
			known = append(known, name)
		}
		sort.Strings(known)
		fmt.Fprintf(&sb, "; valid arguments: %s", strings.Join(known, ", "))
	} else {
		sb.WriteString("; this tool takes no arguments")
	}
	return sb.String()
}

// argumentAliases maps a normalised argument name that callers commonly guess
// to the normalised property names it may stand for. Clients that load tool
// schemas lazily (Claude Code, for one) often call a tool before seeing its
// schema, and guess names like traceId, path or expr. The aliases are
// deliberately not advertised in schemas, to keep tool definitions small.
var argumentAliases = map[string][]string{
	"from":  {"start"},
	"since": {"start"},
	"to":    {"end"},
	"until": {"end"},

	// Not uid, which as often means a dashboard or folder UID, nor
	// datasourceId, which is Grafana's numeric ID.
	"datasource": {"datasourceuid"},
	"dsuid":      {"datasourceuid"},

	"query":       {"expr", "logql", "filterquery"},
	"expr":        {"query", "logql"},
	"expression":  {"query", "expr", "logql"},
	"logql":       {"query", "expr"},
	"promql":      {"query", "expr"},
	"traceql":     {"query", "filterquery"},
	"filterquery": {"query"},
	"filter":      {"filterquery", "matcher"},

	"path": {"endpoint"},
	"url":  {"endpoint"},

	"id": {"traceid"},

	"label":         {"labelname", "name"},
	"key":           {"labelname", "name"},
	"tag":           {"labelname", "name"},
	"tagname":       {"labelname", "name"},
	"attribute":     {"labelname", "name"},
	"attributename": {"labelname", "name"},
	"name":          {"labelname"},

	// A metric name is a valid Prometheus selector but not a Loki one, so
	// these map only to Prometheus matches.
	"metric":      {"matches"},
	"metricname":  {"matches"},
	"metricmatch": {"matches"},
	"match":       {"matches", "matcher"},
	"selector":    {"matches", "matcher"},

	"nameregex":   {"regex"},
	"metricregex": {"regex"},
	"pattern":     {"regex"},

	// Not to stepSeconds: callers send durations such as "30s", which an
	// integer argument would reject with a less useful error.
	"interval": {"step"},
}

// normaliseArgumentName lowercases name and drops everything but letters and
// digits, so trace_id, traceId and traceID compare equal.
func normaliseArgumentName(name string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(name) {
		if ('a' <= r && r <= 'z') || ('0' <= r && r <= '9') {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// argumentBase strips the format suffixes time parameters carry, so start,
// startTime and startRfc3339 share a base.
func argumentBase(name string) string {
	n := normaliseArgumentName(name)
	for _, suffix := range []string{"rfc3339", "time"} {
		if base, ok := strings.CutSuffix(n, suffix); ok && base != "" {
			return base
		}
	}
	return n
}

// resolveArgumentAliases renames argument keys that name no schema property to
// the one property they unambiguously stand for: the same name in another
// case or spelling (traceId for trace_id), another time format (startTime for
// startRfc3339) or a common synonym (path for endpoint). A key that could mean
// more than one property, or whose property is already set, is left alone for
// the unknown-argument check to report. It reports whether args changed.
func resolveArgumentAliases[V any](args map[string]V, properties map[string]any) bool {
	bases := make(map[string][]string, len(properties))
	for name := range properties {
		b := argumentBase(name)
		bases[b] = append(bases[b], name)
	}
	renames := map[string]string{}
	targets := map[string]int{}
	for key := range args {
		if _, ok := properties[key]; ok || hasKeyFold(properties, key) {
			continue
		}
		base := argumentBase(key)
		candidates := append([]string{base}, argumentAliases[base]...)
		if n := normaliseArgumentName(key); n != base {
			candidates = append(candidates, argumentAliases[n]...)
		}
		var matched []string
		for _, c := range candidates {
			for _, name := range bases[c] {
				if !slices.Contains(matched, name) {
					matched = append(matched, name)
				}
			}
		}
		if len(matched) != 1 || hasKeyFold(args, matched[0]) {
			continue
		}
		renames[key] = matched[0]
		targets[matched[0]]++
	}
	changed := false
	for key, name := range renames {
		if targets[name] > 1 {
			// Two guesses for one property, such as traceId and id: ambiguous.
			continue
		}
		args[name] = args[key]
		delete(args, key)
		changed = true
	}
	return changed
}
