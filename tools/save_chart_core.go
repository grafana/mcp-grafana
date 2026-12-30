package tools

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The core panel of a chart (viz-contract save.1 to save.10): the core Grafana panel that is nearest to the chart, from
// registry/core-panels.json. The chart-options.json of the Renderer gives the place of each chart option in it
// (delivery.25).

type coreRow struct {
	Chart        string         `json:"chart"`
	Panel        string         `json:"panel"`
	Options      map[string]any `json:"options"`
	FieldOptions []string       `json:"fieldOptions"`
}

var coreRows, coreVersion = mustLoadCoreRegistry()

func mustLoadCoreRegistry() ([]coreRow, string) {
	var panels struct {
		Charts []coreRow `json:"charts"`
	}
	var constants map[string]struct {
		Value any `json:"value"`
	}
	mustReadVizRegistry("core-panels.json", &panels)
	mustReadVizRegistry("constants.json", &constants)
	version, _ := constants["coreVersion"].Value.(string)
	if _, ok := parseGrafanaVersion(version); !ok {
		panic(fmt.Sprintf("constants.json: coreVersion %q is not a version", version))
	}
	return panels.Charts, version
}

func coreRowByName(chart string) *coreRow {
	for i := range coreRows {
		if coreRows[i].Chart == chart {
			return &coreRows[i]
		}
	}
	return nil
}

type corePanel struct {
	panel   map[string]any
	dropped []string
}

// coreSavePanel makes the core panel of the chart (save.2, save.10), or refuses a chart with none (save.7).
func coreSavePanel(chart QueryDatasourceParams) (corePanel, error) {
	row := coreRowByName(string(chart.Type))
	if row == nil || row.Panel == "none" {
		var with []string
		for _, r := range coreRows {
			if r.Panel != "none" && vizChartByName(vizCharts, r.Chart) != nil {
				with = append(with, r.Chart)
			}
		}
		panel := string(chart.Type)
		if c := vizChartByName(vizCharts, panel); c != nil {
			panel = c.Panel
		}
		return corePanel{}, fmt.Errorf("%s has no core Grafana panel, and save_chart saves a core panel, so a Grafana without the %s plugin can draw it. The chart is not saved. Charts with a core panel: %s", chart.Type, panel, strings.Join(with, ", "))
	}

	lists := vizChartOptions[string(chart.Type)]
	selected := lists.preset(chart.Preset)
	core := map[string]map[string]any{"options": deepCopy(row.Options), "fieldConfig": {}}
	// place gives the place of an option in the core panel: the core of its entry (delivery.25), or the same path for
	// a standard field option that the core panel registers (save.10). With no place, the root is "".
	place := func(entry *chartOption, path string, field bool) (root, corePath string) {
		switch {
		case entry != nil && entry.Core != nil:
			return entry.Core.Root, entry.Core.Path
		case field && slices.Contains(row.FieldOptions, path):
			return "fieldConfig", path
		}
		return "", ""
	}

	// The unit of the arguments is the unit of fieldConfig.defaults (tool.22).
	fieldDefaults := map[string]any{}
	if set, ok := chart.FieldConfig["defaults"].(map[string]any); ok {
		maps.Copy(fieldDefaults, set)
	}
	if chart.Unit != "" {
		fieldDefaults["unit"] = chart.Unit
	}
	roots := []struct {
		name   string
		set    map[string]any
		preset map[string]any
		list   []chartOption
		field  bool
		values map[string]any
		other  map[string]string
	}{
		{name: "options.", set: chart.Options, preset: selected.Options, list: lists.Options},
		{name: "fieldConfig.defaults.", set: fieldDefaults, preset: selected.FieldConfig, list: lists.FieldConfig, field: true},
	}
	// Step 1 of save.3: the default of each entry with a place, if the panel of the chart does not have the option.
	for i := range roots {
		r := &roots[i]
		r.values, r.other = readOptions(r.set, r.list)
		r.values = withPresetValues(r.values, r.preset)
		for j := range r.list {
			entry := &r.list[j]
			root, path := place(entry, entry.Path, r.field)
			if _, set := r.values[entry.Path]; set || root == "" || entry.Default == nil {
				continue
			}
			var value any
			if err := json.Unmarshal(entry.Default, &value); err != nil {
				return corePanel{}, fmt.Errorf("chart-options.json: default of %s: %w", entry.Path, err)
			}
			setPath(core[root], path, value)
		}
	}
	// Step 2: the value of each carried option. The other paths are dropped options (save.5), but not a path of the
	// options of the chart row: the type and the preset of the core panel take its place.
	var preset map[string]any
	if c := vizChartByName(vizCharts, string(chart.Type)); c != nil {
		preset = c.Options
	}
	dropped := []string{}
	for _, r := range roots {
		var drop []string
		for j := range r.list {
			entry := &r.list[j]
			value, set := r.values[entry.Path]
			if !set {
				continue
			}
			if root, path := place(entry, entry.Path, r.field); root != "" {
				setPath(core[root], path, value)
			} else {
				drop = append(drop, entry.Path)
			}
		}
		// A path that is not an option of the chart.
		for path := range r.other {
			first, _, _ := strings.Cut(path, ".")
			if root, _ := place(nil, path, r.field); root != "" {
				core[root][path] = r.set[path]
			} else if _, ofRow := preset[first]; r.field || !ofRow {
				// shortcut: a path of the row is found by its first key, because each row option is one key now;
				// compare whole paths when a row of chart-types.json gets a nested option.
				drop = append(drop, path)
			}
		}
		slices.Sort(drop)
		for _, path := range drop {
			dropped = append(dropped, r.name+path)
		}
	}
	// save.4: an override keeps its carried properties. With none, it is not in the core panel.
	overrides := []any{}
	chartOverrides, _ := chart.FieldConfig["overrides"].([]any)
	for n, o := range chartOverrides {
		override, _ := o.(map[string]any)
		properties, _ := override["properties"].([]any)
		var carried []any
		for _, p := range properties {
			property, _ := p.(map[string]any)
			id, _ := property["id"].(string)
			if root, path := place(chartOptionByPath(lists.FieldConfig, id), id, true); root == "fieldConfig" {
				carried = append(carried, map[string]any{"id": path, "value": property["value"]})
			} else {
				dropped = append(dropped, fmt.Sprintf("fieldConfig.overrides[%d].%s", n, id))
			}
		}
		if len(carried) > 0 {
			overrides = append(overrides, map[string]any{"matcher": override["matcher"], "properties": carried})
		}
	}
	panel := map[string]any{
		"type":          row.Panel,
		"pluginVersion": coreVersion,
		"options":       core["options"],
		"fieldConfig":   map[string]any{"defaults": core["fieldConfig"], "overrides": overrides},
	}
	if title := chart.Title.text(); title != "" {
		panel["title"] = title
	}
	return corePanel{panel: panel, dropped: dropped}, nil
}

// checkCoreVersion refuses a save to a Grafana older than coreVersion, or of a version that is not known (save.9).
func checkCoreVersion(version string) error {
	got, ok := parseGrafanaVersion(version)
	if !ok {
		return fmt.Errorf("the version of this Grafana is not known, so save_chart cannot check that it draws the saved panel, which needs Grafana %s or newer. The chart is not saved", coreVersion)
	}
	want, _ := parseGrafanaVersion(coreVersion)
	for i := range got {
		if got[i] != want[i] {
			if got[i] < want[i] {
				return fmt.Errorf("this Grafana is version %s, and the saved panel needs Grafana %s or newer. The chart is not saved", version, coreVersion)
			}
			break
		}
	}
	return nil
}

// parseGrafanaVersion reads the major, the minor and the patch number of a version of the form of save.9.
func parseGrafanaVersion(version string) ([3]int, bool) {
	var out [3]int
	core := version
	if i := strings.IndexAny(version, "-+"); i >= 0 {
		core = version[:i]
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		if p == "" || len(p) > 1 && p[0] == '0' || strings.Trim(p, "0123456789") != "" {
			return out, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// deepCopy copies a JSON value, so a saved panel does not share maps with the registry.
func deepCopy(v map[string]any) map[string]any {
	out := maps.Clone(v)
	if out == nil {
		return map[string]any{}
	}
	for k, val := range out {
		if m, ok := val.(map[string]any); ok {
			out[k] = deepCopy(m)
		}
	}
	return out
}
