package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	valueschema "github.com/google/jsonschema-go/jsonschema"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	vizcontract "github.com/grafana/viz-contract"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The chart options (viz-contract tool.36 to tool.45): the model sets options and fieldConfig of the chart of type,
// and reads them with get_chart_options. The chart-options.json of the Renderer lists the options of each chart.

// chartOption is one entry of chart-options.json (schemas/chart-options.schema.json).
type chartOption struct {
	Path        string          `json:"path"`
	Description string          `json:"description"`
	Tier        string          `json:"tier"`
	Default     json.RawMessage `json:"default"`
	Schema      json.RawMessage `json:"schema"`
	// Core is the place of the option in the core panel of the chart (delivery.25).
	Core *struct {
		Root string `json:"root"`
		Path string `json:"path"`
	} `json:"core"`
}

// chartPreset uses option paths as keys, including for field defaults (delivery.39).
type chartPreset struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Options     map[string]any `json:"options"`
	FieldConfig map[string]any `json:"fieldConfig"`
}

// chartOptionLists has the panel options, field options and presets of one chart.
type chartOptionLists struct {
	Options     []chartOption `json:"options"`
	FieldConfig []chartOption `json:"fieldConfig"`
	Presets     []chartPreset `json:"presets"`
}

func (lists chartOptionLists) preset(name dsPreset) chartPreset {
	for _, p := range lists.Presets {
		if p.Name == string(name) {
			return p
		}
	}
	return chartPreset{}
}

// withPresetValues merges flat paths after the duplicate checks. An explicit value wins
// even if the argument used nested keys and the preset used a dotted path (tool.83, save.83).
func withPresetValues(values, preset map[string]any) map[string]any {
	if len(preset) == 0 {
		return values
	}
	merged := deepCopy(preset)
	maps.Copy(merged, values)
	return merged
}

// vizChartOptions has the options of each chart, from the chart-options.json of the Renderer in the binary (tool.37).
// The conformance tests set it (fixtures.18). vizChartOptionsErr is the cause when that file does not pass the checks
// of the start of the server: the server then lists no query_datasource and no get_chart_options (tool.48).
var vizChartOptions, vizChartOptionsErr = loadChartOptions([]byte(mcpgrafana.VizChartOptionsJSON), []byte(mcpgrafana.VizRendererManifestJSON))

// ChartOptionsError is the cause when the chart-options.json in the binary is not correct, for the log of the server
// (tool.48). Resolve then selects no tool of dsquery.
func ChartOptionsError() error { return vizChartOptionsErr }

// loadChartOptions reads a chart-options.json, after the checks of tool.48 and tool.49: its hash is the one of the
// Renderer manifest, it validates against its schema, and it has each chart and the panel of each chart, and no other.
func loadChartOptions(data, manifest []byte) (map[string]chartOptionLists, error) {
	var renderer struct {
		ChartOptionsSha256 string `json:"chartOptionsSha256"`
	}
	if err := json.Unmarshal(manifest, &renderer); err != nil {
		return nil, fmt.Errorf("renderer.manifest.json: %w", err)
	}
	if hash := fmt.Sprintf("%x", sha256.Sum256(data)); hash != renderer.ChartOptionsSha256 {
		return nil, fmt.Errorf("chart-options.json: its sha256 %s is not the chartOptionsSha256 %q of the Renderer manifest", hash, renderer.ChartOptionsSha256)
	}
	var schema valueschema.Schema
	mustReadVizFile(vizcontract.Schemas(), "chart-options.schema.json", &schema)
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, fmt.Errorf("chart-options.schema.json: %w", err)
	}
	var instance any
	if err := json.Unmarshal(data, &instance); err != nil {
		return nil, fmt.Errorf("chart-options.json: %w", err)
	}
	if err := resolved.Validate(instance); err != nil {
		return nil, fmt.Errorf("chart-options.json: %w", err)
	}
	var file struct {
		Panels map[string]json.RawMessage  `json:"panels"`
		Charts map[string]chartOptionLists `json:"charts"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("chart-options.json: %w", err)
	}
	var charts, panels []string
	for _, chart := range vizCharts {
		charts = append(charts, chart.Name)
		panels = append(panels, chart.Panel)
	}
	slices.Sort(charts)
	slices.Sort(panels)
	if got := slices.Sorted(maps.Keys(file.Charts)); !slices.Equal(got, charts) {
		return nil, fmt.Errorf("chart-options.json: charts has %v, and chart-types.json has %v", got, charts)
	}
	if got, want := slices.Sorted(maps.Keys(file.Panels)), slices.Compact(panels); !slices.Equal(got, want) {
		return nil, fmt.Errorf("chart-options.json: panels has %v, and the charts have the panels %v", got, want)
	}
	return file.Charts, nil
}

// overrideForm is the form of an override, as the model reads it (tool.44).
const overrideForm = `{"matcher":{"id":"byName"|"byFrameRefID","options":"<name or refId>"},"properties":[{"id":"<path>","value":<value>}]}`

func compactJSON(raw json.RawMessage) string {
	var out bytes.Buffer
	if json.Compact(&out, raw) != nil {
		return string(raw)
	}
	return out.String()
}

// optionTypeText is the type text of the schema of an option (tool.45).
func optionTypeText(raw json.RawMessage) string {
	var s struct {
		Type       json.RawMessage            `json:"type"`
		AnyOf      []json.RawMessage          `json:"anyOf"`
		Const      json.RawMessage            `json:"const"`
		Enum       []json.RawMessage          `json:"enum"`
		Minimum    json.RawMessage            `json:"minimum"`
		Maximum    json.RawMessage            `json:"maximum"`
		Items      json.RawMessage            `json:"items"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	_ = json.Unmarshal(raw, &s)
	union := func(parts []json.RawMessage, text func(json.RawMessage) string) string {
		texts := make([]string, len(parts))
		for i, p := range parts {
			texts[i] = text(p)
		}
		return strings.Join(texts, " | ")
	}
	ofType := func(t string) string {
		switch {
		case t == "boolean" || t == "string" || t == "null":
			return t
		case t == "integer" || t == "number":
			switch lo, hi := compactJSON(s.Minimum), compactJSON(s.Maximum); {
			case lo != "" && hi != "":
				return t + " " + lo + ".." + hi
			case lo != "":
				return t + " >=" + lo
			case hi != "":
				return t + " <=" + hi
			}
			return t
		case t == "array" && s.Items != nil:
			return "array of " + optionTypeText(s.Items)
		case t == "object" && s.Properties != nil:
			parts := make([]string, 0, len(s.Properties))
			for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
				optional := "?"
				if slices.Contains(s.Required, name) {
					optional = ""
				}
				parts = append(parts, name+optional+": "+optionTypeText(s.Properties[name]))
			}
			return "{" + strings.Join(parts, ", ") + "}"
		}
		return compactJSON(raw)
	}
	var one string
	var list []string
	switch {
	case len(s.AnyOf) > 0:
		return union(s.AnyOf, optionTypeText)
	case s.Const != nil:
		return compactJSON(s.Const)
	case len(s.Enum) > 0:
		return union(s.Enum, compactJSON)
	case json.Unmarshal(s.Type, &list) == nil && len(list) > 0:
		texts := make([]string, len(list))
		for i, t := range list {
			texts[i] = ofType(t)
		}
		return strings.Join(texts, " | ")
	case json.Unmarshal(s.Type, &one) == nil:
		return ofType(one)
	}
	return compactJSON(raw)
}

// accepts reports whether the value validates against the schema of the option (tool.39).
func (o chartOption) accepts(value any) bool {
	var schema valueschema.Schema
	if json.Unmarshal(o.Schema, &schema) != nil {
		return false
	}
	resolved, err := schema.Resolve(nil)
	return err == nil && resolved.Validate(value) == nil
}

func chartOptionByPath(list []chartOption, path string) *chartOption {
	for i := range list {
		if list[i].Path == path {
			return &list[i]
		}
	}
	return nil
}

// findOptions finds the options of the list in a root object, as readOptions does, and checks each value against
// the schema of its option (tool.39). values has the value of each option that is set one time and validates.
func findOptions(root map[string]any, list []chartOption, taken ...string) (values map[string]any, problems map[string]string) {
	values, problems = readOptions(root, list, taken...)
	for path, value := range values {
		if option := chartOptionByPath(list, path); !option.accepts(value) {
			problems[path] = "must be " + optionTypeText(option.Schema)
			delete(values, path)
		}
	}
	return values, problems
}

// readOptions finds the options of the list in a root object, key by key (tool.38). values has the value of each
// option that is set one time. problems has the problem of each other path. A path of taken is already set by
// another argument, so a key that gives it sets it two times. It does not check the values: the core panel of a
// save reads options that checkChartOptions checked before (save.33).
func readOptions(root map[string]any, list []chartOption, taken ...string) (values map[string]any, problems map[string]string) {
	values, problems = map[string]any{}, map[string]string{}
	count := map[string]int{}
	for _, path := range taken {
		count[path] = 1
	}
	var read func(prefix string, object map[string]any)
	read = func(prefix string, object map[string]any) {
		for key, value := range object {
			path := prefix + key
			inner, isObject := value.(map[string]any)
			switch {
			case chartOptionByPath(list, path) != nil:
				values[path] = value
				count[path]++
			case !slices.ContainsFunc(list, func(o chartOption) bool { return strings.HasPrefix(o.Path, path+".") }):
				problems[path] = "is not an option"
			case isObject:
				read(path+".", inner)
			default:
				problems[path] = "must be object"
			}
		}
	}
	read("", root)
	for path := range values {
		if count[path] > 1 {
			problems[path] = "is set two times"
			delete(values, path)
		}
	}
	return values, problems
}

// sortedProblems gives the problems of a root object in the code point order of their paths (tool.39).
func sortedProblems(root string, problems map[string]string) []string {
	out := make([]string, 0, len(problems))
	for _, path := range slices.Sorted(maps.Keys(problems)) {
		out = append(out, root+path+" "+problems[path])
	}
	return out
}

// isOverride reports whether the value has the override form of schemas/field-config.schema.json (tool.40).
func isOverride(value any) bool {
	override, _ := value.(map[string]any)
	matcher, _ := override["matcher"].(map[string]any)
	id, _ := matcher["id"].(string)
	target, _ := matcher["options"].(string)
	properties, _ := override["properties"].([]any)
	if len(override) != 2 || len(matcher) != 2 || id != "byName" && id != "byFrameRefID" || target == "" || len(properties) == 0 {
		return false
	}
	for _, p := range properties {
		property, _ := p.(map[string]any)
		id, _ := property["id"].(string)
		if _, hasValue := property["value"]; len(property) != 2 || id == "" || !hasValue {
			return false
		}
	}
	return true
}

// checkChartOptions checks the options and the fieldConfig of the arguments (tool.38 to tool.40). It gives the value
// of each option of options and of fieldConfig.defaults by its path, and the problems in the order of tool.39.
func checkChartOptions(args QueryDatasourceParams) (options, defaults map[string]any, problems []string) {
	lists := vizChartOptions[string(args.Type)]
	preset := lists.preset(args.Preset)
	if args.Preset != "" && preset.Name == "" {
		// Report preset errors first, using the order of the renderer file (tool.82).
		problem := "preset is not an option"
		if len(lists.Presets) > 0 {
			names := make([]string, len(lists.Presets))
			for i, p := range lists.Presets {
				names[i] = fmt.Sprintf("%q", p.Name)
			}
			problem = "preset must be " + strings.Join(names, " | ")
		}
		problems = append(problems, problem)
	}
	options, found := findOptions(args.Options, lists.Options)
	problems = append(problems, sortedProblems("options.", found)...)

	if value, ok := args.FieldConfig["defaults"]; ok {
		object, isObject := value.(map[string]any)
		if !isObject {
			problems = append(problems, "fieldConfig.defaults must be object")
		}
		// The unit argument sets the path unit (tool.22).
		var taken []string
		if args.Unit != "" {
			taken = []string{"unit"}
		}
		defaults, found = findOptions(object, lists.FieldConfig, taken...)
		problems = append(problems, sortedProblems("fieldConfig.defaults.", found)...)
	}

	if value, ok := args.FieldConfig["overrides"]; ok {
		overrides, isArray := value.([]any)
		if !isArray {
			problems = append(problems, "fieldConfig.overrides must be array")
		}
		for n, override := range overrides {
			at := fmt.Sprintf("fieldConfig.overrides[%d]", n)
			if !isOverride(override) {
				problems = append(problems, at+" must be "+overrideForm)
				continue
			}
			// Each id has one problem at most, in the order of the properties.
			var ids []string
			values := map[string][]any{}
			for _, p := range override.(map[string]any)["properties"].([]any) {
				property := p.(map[string]any)
				id := property["id"].(string)
				if values[id] == nil {
					ids = append(ids, id)
				}
				values[id] = append(values[id], property["value"])
			}
			for _, id := range ids {
				option := chartOptionByPath(lists.FieldConfig, id)
				switch {
				case len(values[id]) > 1:
					problems = append(problems, at+"."+id+" is set two times")
				case option == nil:
					problems = append(problems, at+"."+id+" is not an option")
				case !option.accepts(values[id][0]):
					problems = append(problems, at+"."+id+" must be "+optionTypeText(option.Schema))
				}
			}
		}
	}

	for _, key := range slices.Sorted(maps.Keys(args.FieldConfig)) {
		if key != "defaults" && key != "overrides" {
			problems = append(problems, "fieldConfig."+key+" is not an option")
		}
	}
	return withPresetValues(options, preset.Options), withPresetValues(defaults, preset.FieldConfig), problems
}

// invalidChartOptions is the invalid-options tool error of states.json (tool.39), or nil with no problem. It names
// get_chart_options only when the server lists that tool.
func invalidChartOptions(chart string, problems []string, listed saveListing) *mcp.CallToolResult {
	if len(problems) == 0 {
		return nil
	}
	message := fmt.Sprintf("%s does not accept these options: %s.", chart, strings.Join(problems, "; "))
	if !listed.noChartOptions {
		message += fmt.Sprintf(" get_chart_options lists the options of %s.", chart)
	}
	return dsToolError("invalid-options", message)
}

// setPath writes a value at a path of a root object, as nested objects (tool.41).
func setPath(root map[string]any, path string, value any) {
	keys := strings.Split(path, ".")
	for _, key := range keys[:len(keys)-1] {
		next, ok := root[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			root[key] = next
		}
		root = next
	}
	root[keys[len(keys)-1]] = value
}

// nested writes each value at its path of a new object.
func nested(values map[string]any) map[string]any {
	out := map[string]any{}
	for path, value := range values {
		setPath(out, path, value)
	}
	return out
}

type GetChartOptionsParams struct {
	Type     string `json:"type" jsonschema:"required,minLength=1,description=A datasource chart type."`
	Advanced bool   `json:"advanced,omitempty" jsonschema:"default=false,description=Also list the advanced options."`
}

// chartOptionsText is the text of get_chart_options (tool.44).
func chartOptionsText(chart vizChart, advanced bool) string {
	lists := vizChartOptions[chart.Name]
	hidden := 0
	lines := []string{fmt.Sprintf("Options of %s. It needs %s. Set them in options.", chart.Name, chart.DataShape)}
	list := func(options []chartOption) {
		for _, o := range options {
			if o.Tier == "advanced" && !advanced {
				hidden++
				continue
			}
			line := o.Path + ": " + optionTypeText(o.Schema)
			if o.Default != nil {
				line += " = " + compactJSON(o.Default)
			}
			lines = append(lines, line+" // "+o.Description)
		}
	}
	list(lists.Options)
	lines = append(lines, fmt.Sprintf("Field options of %s. Set them in fieldConfig.defaults for all fields, or in the properties of an override.", chart.Name))
	list(lists.FieldConfig)
	lines = append(lines, "An override is "+overrideForm+".")
	if hidden > 0 {
		lines = append(lines, fmt.Sprintf("Advanced options not listed: %d. Set advanced to true to list them.", hidden))
	}
	if len(lists.Presets) > 0 {
		lines = append(lines, fmt.Sprintf("Presets of %s. Set one in preset. A value of options or fieldConfig.defaults replaces a value of the preset.", chart.Name))
		for _, p := range lists.Presets {
			lines = append(lines, p.Name+" // "+p.Description)
		}
	}
	return strings.Join(lines, "\n")
}

func getChartOptions(_ context.Context, args GetChartOptionsParams) (*mcp.CallToolResult, error) {
	chart := vizChartByName(vizCharts, args.Type)
	if chart == nil {
		return dsToolError("unknown-chart", fmt.Sprintf("%s is not a chart. The charts are: %s.", args.Type, strings.Join(vizChartNames(), ", "))), nil
	}
	return mcpgrafana.NewToolResultText(chartOptionsText(*chart, args.Advanced)), nil
}

// GetChartOptions lists the options of one chart as text. It reads chart-options.json only, and it has no App, so a
// call draws no view (tool.43).
var GetChartOptions = mcpgrafana.MustTool(
	"get_chart_options",
	// The text of the contract says to call it before each use of options. That asks for a new list when the model
	// already has the list of the chart, and one list has about 60 entries.
	"List the options of one chart: the paths that chart options and fieldConfig take. Look them up when needed.",
	getChartOptions,
	mcpgrafana.WithTitleAnnotation("Get chart options"),
	mcpgrafana.WithIdempotentHintAnnotation(true),
	mcpgrafana.WithReadOnlyHintAnnotation(true),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(),
)
