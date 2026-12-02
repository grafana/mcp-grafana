package tools

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The core panel of a chart (viz-contract save.1 to save.10): the core Grafana panel that is nearest to the chart, from
// registry/core-panels.json. The Source has no chart-options.json yet (tool.37), so a chart has no chart options, and
// the core panel gets only the preset of its row, the title and the unit.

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

	defaults := map[string]any{}
	dropped := []string{}
	if chart.Unit != "" {
		if slices.Contains(row.FieldOptions, "unit") {
			defaults["unit"] = chart.Unit
		} else {
			dropped = append(dropped, "fieldConfig.defaults.unit")
		}
	}
	panel := map[string]any{
		"type":          row.Panel,
		"pluginVersion": coreVersion,
		"options":       deepCopy(row.Options),
		"fieldConfig":   map[string]any{"defaults": defaults, "overrides": []any{}},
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
