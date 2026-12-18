package tools

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ZabbixDatasourceType is the plugin ID of the Zabbix datasource (alexanderzobnin-zabbix-datasource).
const ZabbixDatasourceType = "alexanderzobnin-zabbix-datasource"

// Query types the plugin backend runs in its QueryData handler. Every other type
// (services, text, triggers, problems, user macros) runs in the browser.
var zabbixBackendQueryTypes = map[string]bool{"0": true, "3": true, "7": true}

var zabbixQueryTypeNames = map[string]string{
	"0": "metrics", "1": "services", "2": "text", "3": "item ID",
	"4": "triggers", "5": "problems", "6": "user macros", "7": "multi-metric table",
}

// zabbixFilterFields are the target fields whose filter the plugin interpolates as a regex.
var zabbixFilterFields = []string{"group", "host", "application", "itemTag", "item", "proxy", "trigger", "tags"}

// zabbixRegexRE is the plugin's isRegex: a /pattern/flags string.
var zabbixRegexRE = regexp.MustCompile(`(?m)^/(.*)/([gmi]*)$`)

// zabbixFilterFormat is the plugin's zabbixTemplateFormat: values are regex escaped,
// and a multi-value selection becomes (a|b).
var zabbixFilterFormat = datasourceFormat{
	explicit: formatTemplateVariable,
	unformatted: func(values []string, list bool) string {
		if !list {
			return zabbixEscapeRegex(firstTemplateVariableValue(values))
		}
		escaped := make([]string, len(values))
		for i, v := range values {
			escaped[i] = zabbixEscapeRegex(v)
		}
		return "(" + strings.Join(escaped, "|") + ")"
	},
}

// zabbixItemIDsFormat is the plugin's zabbixItemIdsTemplateFormat: a comma-separated list.
var zabbixItemIDsFormat = datasourceFormat{
	explicit: formatTemplateVariable,
	unformatted: func(values []string, list bool) string {
		if !list {
			return firstTemplateVariableValue(values)
		}
		return strings.Join(values, ",")
	},
}

// zabbixParamFormat is Grafana's default replace, which the plugin's replaceVariablesInFuncParams
// uses: several selected values become a {a,b} glob.
var zabbixParamFormat = datasourceFormat{
	explicit:    formatTemplateVariable,
	unformatted: func(values []string, _ bool) string { return formatTemplateVariable(values, "glob") },
}

var zabbixRegexSpecialRE = regexp.MustCompile(`[\\^$*+?.()|\[\]{}/]`)

func zabbixEscapeRegex(s string) string {
	return zabbixRegexSpecialRE.ReplaceAllString(s, `\$0`)
}

// zabbixQueryType reads the target's queryType. The plugin stores it as a string
// and treats a missing one as metrics.
func zabbixQueryType(target map[string]interface{}) string {
	switch v := target["queryType"].(type) {
	case string:
		if v != "" {
			return v
		}
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return "0"
}

// executeZabbixPanelQuery runs a Zabbix panel target through /api/ds/query, with
// variables interpolated as the plugin's interpolateVariablesInQueries does.
func executeZabbixPanelQuery(ctx context.Context, datasourceUID, datasourceType string, panelData *panelInfo, start, end string, interp *variableInterpolator) (interface{}, map[string]interface{}, error) {
	if panelData == nil || panelData.RawTarget == nil {
		return nil, nil, fmt.Errorf("panel target not available")
	}
	queryType := zabbixQueryType(panelData.RawTarget)
	if !zabbixBackendQueryTypes[queryType] {
		name := zabbixQueryTypeNames[queryType]
		if name == "" {
			name = "type " + queryType
		}
		return nil, nil, fmt.Errorf("zabbix %s queries run in the browser, not through /api/ds/query; run_panel_query supports metrics, item ID and multi-metric table queries", name)
	}
	startTime, err := parseTime(start)
	if err != nil {
		return nil, nil, fmt.Errorf("parsing start time: %w", err)
	}
	endTime, err := parseEndTime(end)
	if err != nil {
		return nil, nil, fmt.Errorf("parsing end time: %w", err)
	}

	target := mapStrings(panelData.RawTarget, func(s string) string { return s }).(map[string]interface{})
	if err := zabbixCheckHostTags(target, interp); err != nil {
		return nil, nil, err
	}
	for _, field := range zabbixFilterFields {
		if obj := safeObject(target, field); obj != nil {
			if filter, ok := obj["filter"].(string); ok {
				obj["filter"] = zabbixInterpolateFilter(interp, filter)
			}
		}
	}
	if ids, ok := target["itemids"].(string); ok {
		target["itemids"] = interp.substitute(ids, zabbixItemIDsFormat)
	}
	if funcs, ok := target["functions"].([]interface{}); ok {
		for _, f := range funcs {
			if fn, ok := f.(map[string]interface{}); ok && fn["params"] != nil {
				fn["params"] = mapStrings(fn["params"], func(s string) string {
					return interp.substitute(substituteGrafanaMacros(s, startTime, endTime, panelData.Interval), zabbixParamFormat)
				})
			}
		}
	}
	if table := safeObject(target, "tableConfig"); table != nil {
		if entity := safeObject(table, "entityPattern"); entity != nil {
			if p, ok := entity["pattern"].(string); ok {
				entity["pattern"] = zabbixInterpolatePattern(interp, p)
			}
		}
		if metrics, ok := table["metrics"].([]interface{}); ok {
			for _, m := range metrics {
				if metric, ok := m.(map[string]interface{}); ok {
					if p, ok := metric["pattern"].(string); ok {
						metric["pattern"] = zabbixInterpolatePattern(interp, p)
					}
				}
			}
		}
	}
	// The plugin backend reads queryType as a string or a number.
	target["queryType"] = queryType
	// Without these the plugin groups series over 100 points by 1s, filling empty buckets with nulls.
	maxDataPoints := panelData.Interval.maxDataPoints
	if maxDataPoints <= 0 {
		maxDataPoints = defaultMaxDataPoints
	}
	target["maxDataPoints"] = maxDataPoints
	target["intervalMs"] = macroInterval(startTime, endTime, panelData.Interval).Milliseconds()
	return queryStructuredTarget(ctx, datasourceUID, datasourceType, target, startTime, endTime)
}

// zabbixInterpolateFilter is the plugin's replaceTemplateVars: a filter changed by
// a variable becomes /^...$/ unless the result is already a /regex/.
func zabbixInterpolateFilter(interp *variableInterpolator, s string) string {
	r := interp.substitute(s, zabbixFilterFormat)
	if r != s && !zabbixRegexRE.MatchString(r) {
		r = "/^" + r + "$/"
	}
	return r
}

// zabbixInterpolatePattern is the plugin's replaceTemplateVarsInPattern: in a plain
// pattern the text around each variable is regex escaped too.
func zabbixInterpolatePattern(interp *variableInterpolator, s string) string {
	if s == "" || zabbixRegexRE.MatchString(s) || interp.pattern == nil {
		return zabbixInterpolateFilter(interp, s)
	}
	matches := interp.pattern.FindAllStringSubmatchIndex(s, -1)
	if matches == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(zabbixEscapeRegex(s[last:m[0]]))
		b.WriteString(interp.formatReference(s, m, zabbixFilterFormat))
		last = m[1]
	}
	b.WriteString(zabbixEscapeRegex(s[last:]))
	r := b.String()
	if zabbixRegexRE.MatchString(r) {
		return r
	}
	return "/^" + r + "$/"
}

// zabbixCheckHostTags refuses host tag filters that use variables: the plugin expands
// them per value and drops All selections, which is not reproduced here.
func zabbixCheckHostTags(target map[string]interface{}, interp *variableInterpolator) error {
	tags, ok := target["hostTags"].([]interface{})
	if !ok || interp.pattern == nil {
		return nil
	}
	var names []string
	for _, t := range tags {
		tag, ok := t.(map[string]interface{})
		if !ok {
			continue
		}
		for _, key := range []string{"tag", "value"} {
			if s, ok := tag[key].(string); ok {
				names = append(names, interp.pattern.FindAllString(s, -1)...)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return fmt.Errorf("zabbix host tag filters with variables (%s) are not supported by run_panel_query; set the tag values in the panel or remove the host tag filter", strings.Join(names, ", "))
}

// zabbixQuerySummary describes what a substituted target selects, for the result's query field.
func zabbixQuerySummary(target map[string]interface{}) string {
	if zabbixQueryType(target) == "3" {
		return "itemids: " + safeString(target, "itemids")
	}
	var parts []string
	for _, field := range []string{"group", "host", "application", "itemTag", "item"} {
		if filter := safeString(safeObject(target, field), "filter"); filter != "" {
			parts = append(parts, field+": "+filter)
		}
	}
	return strings.Join(parts, ", ")
}
