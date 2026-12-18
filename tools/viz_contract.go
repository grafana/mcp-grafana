package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	vizcontract "github.com/grafana/viz-contract"
)

// The chart registry of the viz contract (github.com/grafana/viz-contract, at the version in go.mod):
// registry/chart-types.json and registry/pick.json. The Source reads them and no other part does (tool.18). The summary
// of the frames and the matcher follow the condition rule language of schemas/registry.schema.json.

type vizChart struct {
	Name        string           `json:"name"`
	Panel       string           `json:"panel"`
	Options     map[string]any   `json:"options"`
	Fits        []map[string]any `json:"fits"`
	Description string           `json:"description"`
	DataShape   string           `json:"dataShape"`
	// QueryFormat is the format that the queries of the chart need when its condition matches the frames (tool.86).
	QueryFormat *vizQueryFormat `json:"queryFormat,omitempty"`
}

type vizQueryFormat struct {
	When   map[string]any `json:"when"`
	Format string         `json:"format"`
}

type vizPickRule struct {
	ID    string         `json:"id"`
	When  map[string]any `json:"when"`
	Chart string         `json:"chart"`
}

// vizHeldCharts are charts of the registry that the pinned Renderer does not draw yet. The Source leaves them out of
// the type argument, the pick and the alternatives. Remove an entry when a Renderer release draws the chart.
var vizHeldCharts = map[string]bool{}

var vizCharts, vizPickRules = mustLoadVizRegistry()

// vizLabelPairs are the label pairs that a condition of the registry names, as hasLabelPair.<a>.<b>. The summary
// reads only these pairs, so its work does not grow with the number of labels of a field.
var vizLabelPairs = func() [][2]string {
	var pairs [][2]string
	add := func(condition map[string]any) {
		for key := range condition {
			parts := strings.Split(key, ".")
			if len(parts) == 3 && parts[0] == "hasLabelPair" && !slices.Contains(pairs, [2]string{parts[1], parts[2]}) {
				pairs = append(pairs, [2]string{parts[1], parts[2]})
			}
		}
	}
	for _, c := range vizCharts {
		for _, condition := range c.Fits {
			add(condition)
		}
	}
	for _, r := range vizPickRules {
		add(r.When)
	}
	return pairs
}()

func mustLoadVizRegistry() ([]vizChart, []vizPickRule) {
	var charts struct {
		Charts []vizChart `json:"charts"`
	}
	var pick struct {
		Rules []vizPickRule `json:"rules"`
	}
	mustReadVizRegistry("chart-types.json", &charts)
	mustReadVizRegistry("pick.json", &pick)
	charts.Charts = slices.DeleteFunc(charts.Charts, func(c vizChart) bool { return vizHeldCharts[c.Name] })
	pick.Rules = slices.DeleteFunc(pick.Rules, func(r vizPickRule) bool { return vizHeldCharts[r.Chart] })
	for _, rule := range pick.Rules {
		if vizChartByName(charts.Charts, rule.Chart) == nil {
			panic(fmt.Sprintf("pick.json: rule %s has the unknown chart %s", rule.ID, rule.Chart))
		}
	}
	if len(pick.Rules) == 0 || len(pick.Rules[len(pick.Rules)-1].When) != 0 {
		panic("pick.json: the last rule must have an empty condition")
	}
	return charts.Charts, pick.Rules
}

func mustReadVizRegistry(name string, into any) { mustReadVizFile(vizcontract.Registry(), name, into) }

// mustReadVizFile reads a JSON file of the contract module, which is in the binary.
func mustReadVizFile(files fs.FS, name string, into any) {
	data, err := fs.ReadFile(files, name)
	if err == nil {
		err = json.Unmarshal(data, into)
	}
	if err != nil {
		panic(fmt.Sprintf("%s: %v", name, err))
	}
}

func vizChartByName(charts []vizChart, name string) *vizChart {
	for i := range charts {
		if charts[i].Name == name {
			return &charts[i]
		}
	}
	return nil
}

func vizChartNames() []string {
	names := make([]string, len(vizCharts))
	for i, c := range vizCharts {
		names[i] = c.Name
	}
	return names
}

var vizFieldTypes = []string{"time", "number", "string", "boolean", "trace", "geo", "enum", "other", "frame", "nestedFrames"}

// vizSummary is the summary of the frames of a results object (the response of /api/ds/query, keyed by refId).
// It skips the frames that have schema.meta.dataTopic annotations.
func vizSummary(results map[string]vizResult) map[string]any {
	s := map[string]any{
		"frameCount": 0, "rowCountTotal": 0, "rowCountMax": 0, "fieldCount": 0, "fieldCountMax": 0,
	}
	counts := map[string]int{}
	hasTime, instant := false, true
	var first *float64
	// The order of the entries does not change the summary, but keep it stable.
	refIDs := make([]string, 0, len(results))
	for refID := range results {
		refIDs = append(refIDs, refID)
	}
	slices.Sort(refIDs)
	for _, refID := range refIDs {
		for _, f := range results[refID].Frames {
			if f.Schema.Meta.DataTopic == "annotations" {
				continue
			}
			s["frameCount"] = s["frameCount"].(int) + 1
			rows := 0
			if len(f.Data.Values) > 0 {
				rows = jsonArrayEach(f.Data.Values[0], nil)
			}
			s["rowCountTotal"] = s["rowCountTotal"].(int) + rows
			s["rowCountMax"] = max(s["rowCountMax"].(int), rows)
			s["fieldCount"] = s["fieldCount"].(int) + len(f.Schema.Fields)
			s["fieldCountMax"] = max(s["fieldCountMax"].(int), len(f.Schema.Fields))
			if t := f.Schema.Meta.Type; t != "" {
				s["hasDataFrameType."+t] = true
			}
			if t := f.Schema.Meta.PreferredVisualisationType; t != "" {
				s["hasPreferredVisualisationType."+t] = true
			}
			for i, field := range f.Schema.Fields {
				typ := field.Type
				if typ == "" {
					typ = "other"
				}
				if i < len(f.Data.Enums) && !isJSONNull(f.Data.Enums[i]) {
					typ = "string"
				}
				counts[typ]++
				s["hasFieldName."+strings.ToLower(field.Name)] = true
				if typ == "number" && len(vizLabelPairs) > 0 && len(field.Labels) > 0 {
					// hasLabelPair.<a>.<b>: the field has a label <a> and a label <b>, each with a value.
					var labels map[string]string
					_ = json.Unmarshal(field.Labels, &labels) // labels that are not strings match no pair
					for _, pair := range vizLabelPairs {
						if labels[pair[0]] != "" && labels[pair[1]] != "" {
							s["hasLabelPair."+pair[0]+"."+pair[1]] = true
						}
					}
				}
				if typ != "time" {
					continue
				}
				hasTime = true
				// isInstant needs only the first time and whether another time differs from it, so the scan stops at
				// the first difference.
				if i >= len(f.Data.Values) || !instant {
					continue
				}
				jsonArrayEach(f.Data.Values[i], func(elem []byte) bool {
					n, err := strconv.ParseFloat(string(elem), 64)
					if err != nil {
						return true // null, or not a number
					}
					if first == nil {
						first = &n
					} else if n != *first {
						instant = false
					}
					return instant
				})
			}
		}
	}
	s["isInstant"] = hasTime && first != nil && instant
	s["isClassicHistogram"] = vizIsClassicHistogram(results)
	s["isClassicHistograms"] = vizIsClassicHistograms(results)
	for _, t := range vizFieldTypes {
		s["fieldCountByType."+t] = counts[t]
		s["hasFieldType."+t] = counts[t] > 0
	}
	return s
}

var vizFiniteBound = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// vizIsClassicHistogram reports whether the frames are the buckets of one classic histogram, in the shape that
// renderer.116 converts: the frames of one entry, each a timeseries-multi frame with one time field and one number
// field. The number fields have the same labels except le. The le values are distinct numbers, at least one is a finite
// decimal number, and one is +Inf. A decimal text that overflows, such as 1e309, is not a bound.
func vizIsClassicHistogram(results map[string]vizResult) bool {
	entries := vizEntries(results)
	return len(entries) == 1 && vizIsOneHistogram(entries[0])
}

// vizIsClassicHistograms reports whether each entry with frames is one classic histogram, and one entry has frames.
func vizIsClassicHistograms(results map[string]vizResult) bool {
	entries := vizEntries(results)
	return len(entries) > 0 && !slices.ContainsFunc(entries, func(e []vizFrame) bool { return !vizIsOneHistogram(e) })
}

// vizEntries gives the frames of each entry, without annotations, for the entries that have frames.
func vizEntries(results map[string]vizResult) [][]vizFrame {
	var entries [][]vizFrame
	for _, r := range results {
		var frames []vizFrame
		for _, f := range r.Frames {
			if f.Schema.Meta.DataTopic != "annotations" {
				frames = append(frames, f)
			}
		}
		if len(frames) > 0 {
			entries = append(entries, frames)
		}
	}
	return entries
}

func vizIsOneHistogram(frames []vizFrame) bool {
	var others string
	bounds := map[float64]bool{}
	for _, f := range frames {
		fields := f.Schema.Fields
		if f.Schema.Meta.Type != "timeseries-multi" || len(fields) != 2 {
			return false
		}
		number := slices.IndexFunc(fields, func(x vizField) bool { return x.Type == "number" })
		if number < 0 || fields[1-number].Type != "time" {
			return false
		}
		var labels map[string]string
		if json.Unmarshal(fields[number].Labels, &labels) != nil {
			return false
		}
		le := labels["le"]
		delete(labels, "le")
		key, _ := json.Marshal(labels) // sorts the keys
		if le == "" || (len(bounds) > 0 && string(key) != others) {
			return false
		}
		bound := math.Inf(1)
		if le != "+Inf" {
			if !vizFiniteBound.MatchString(le) {
				return false
			}
			n, _ := strconv.ParseFloat(le, 64) // the pattern checked the syntax; an underflow is 0, as in the scripts
			if math.IsInf(n, 0) {
				return false
			}
			bound = n
		}
		if bounds[bound] {
			return false
		}
		others, bounds[bound] = string(key), true
	}
	return bounds[math.Inf(1)] && len(bounds) > 1
}

type vizField struct {
	Name   string          `json:"name"`
	Type   string          `json:"type"`
	Labels json.RawMessage `json:"labels"`
	Config struct {
		DisplayName       string `json:"displayName"`
		DisplayNameFromDS string `json:"displayNameFromDS"`
	} `json:"config"`
}

// vizResult is the part of an entry of the results object that the summary, the notes and the data lines read. The columns stay raw,
// so a large response is not decoded value by value.
type vizResult struct {
	Error  string     `json:"error"`
	Frames []vizFrame `json:"frames"`
}

type vizFrame struct {
	Schema struct {
		RefID *string `json:"refId"`
		Meta  struct {
			Type                       string `json:"type"`
			PreferredVisualisationType string `json:"preferredVisualisationType"`
			DataTopic                  string `json:"dataTopic"`
		} `json:"meta"`
		Fields []vizField `json:"fields"`
	} `json:"schema"`
	Data struct {
		Values []json.RawMessage `json:"values"`
		Enums  []json.RawMessage `json:"enums"`
	} `json:"data"`
}

// vizMatches reports whether each key of the condition matches the summary. A list matches when the value is a
// member. An object matches a number from min to max. Any other value matches when it is equal.
func vizMatches(summary map[string]any, condition map[string]any) bool {
	for key, want := range condition {
		value, ok := summary[key]
		if !ok {
			value = false
		}
		switch w := want.(type) {
		case []any:
			if !slices.ContainsFunc(w, func(x any) bool { return vizEqual(x, value) }) {
				return false
			}
		case map[string]any:
			n, isNumber := vizNumber(value)
			if !isNumber {
				return false
			}
			if lo, ok := vizNumber(w["min"]); ok && n < lo {
				return false
			}
			if hi, ok := vizNumber(w["max"]); ok && n > hi {
				return false
			}
		default:
			if !vizEqual(want, value) {
				return false
			}
		}
	}
	return true
}

func vizNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

func vizEqual(a, b any) bool {
	if x, ok := vizNumber(a); ok {
		y, ok := vizNumber(b)
		return ok && x == y
	}
	return a == b
}

func isJSONNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// jsonArrayEach gives each element of a JSON array to fn, without decoding them, until fn returns false. It returns the
// number of elements it gave, so with a nil fn the length. raw is valid JSON (json.Unmarshal checked it); a value that
// is not an array has no elements.
func jsonArrayEach(raw json.RawMessage, fn func(elem []byte) bool) int {
	n, depth, start := 0, 0, -1
	inString, escaped := false, false
	emit := func(end int) bool {
		elem := bytes.TrimSpace(raw[start:end])
		start = -1
		if len(elem) == 0 {
			return true
		}
		n++
		return fn == nil || fn(elem)
	}
	for i, c := range raw {
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '[', '{':
			depth++
			if depth == 1 {
				if c != '[' {
					return 0
				}
				start = i + 1
			}
		case ']', '}':
			depth--
			if depth == 0 {
				emit(i)
				return n
			}
		case ',':
			if depth == 1 {
				if !emit(i) {
					return n
				}
				start = i + 1
			}
		}
	}
	return n
}

func vizFits(summary map[string]any, chart vizChart) bool {
	return slices.ContainsFunc(chart.Fits, func(c map[string]any) bool { return vizMatches(summary, c) })
}

// vizMatchingRule gives the first rule that matches the summary (tool.18). The last rule has an empty condition, so
// one always matches (mustLoadVizRegistry checks it).
func vizMatchingRule(summary map[string]any) *vizPickRule {
	for i := range vizPickRules {
		if vizMatches(summary, vizPickRules[i].When) {
			return &vizPickRules[i]
		}
	}
	return nil
}

// vizPick gives the chart of the first rule that matches the summary.
func vizPick(summary map[string]any) *vizChart {
	if rule := vizMatchingRule(summary); rule != nil {
		return vizChartByName(vizCharts, rule.Chart)
	}
	return nil
}
