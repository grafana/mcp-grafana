package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// This file holds helpers for the dashboard schema v2 (dashboard.grafana.app
// v2beta1), whose spec differs fundamentally from classic v1:
//   - panels live under `elements` (a map keyed by element name), each
//     {kind: "Panel"|"LibraryPanel", spec: {...}}; `layout` only references them.
//   - a panel's queries are at panel.spec.data.spec.queries[].spec.query, where
//     the datasource type is `group` and the uid is `datasource.name`.
//   - template variables live under `variables` (an array of {kind, spec}).
//   - the time range lives under `timeSettings` (from/to).

// dashboardV2Skeleton is the minimal v2 body quoted in the update_dashboard
// description and in the rejectNewV1Dashboard error, so the two cannot drift.
// TestDashboardV2DescriptionSkeleton saves it against a real Grafana.
const dashboardV2Skeleton = `{"title":"T","timeSettings":{"from":"now-6h","to":"now"},"variables":[],"links":[],"elements":{"p1":{"kind":"Panel","spec":{"id":1,"title":"Up","vizConfig":{"kind":"VizConfig","group":"timeseries","spec":{}},"data":{"kind":"QueryGroup","spec":{"queries":[{"kind":"PanelQuery","spec":{"refId":"A","query":{"kind":"DataQuery","group":"prometheus","datasource":{"name":"<ds uid>"},"spec":{"expr":"up"}}}}],"transformations":[]}}}}},"layout":{"kind":"GridLayout","spec":{"items":[{"kind":"GridLayoutItem","spec":{"x":0,"y":0,"width":24,"height":8,"element":{"kind":"ElementReference","name":"p1"}}}]}}}`

// newDashboardV2Version gives the v2 version of the dashboard API that new
// dashboards must use: the server requires schema v2 for new dashboards
// (GrafanaConfig.DashboardSchema) and this Grafana serves a v2 version. It
// gives "" when either is false, and an error when discovery is inconclusive,
// so callers fail closed.
func newDashboardV2Version(ctx context.Context) (string, error) {
	if mcpgrafana.GrafanaConfigFromContext(ctx).DashboardSchema != mcpgrafana.DashboardSchemaV2 {
		return "", nil
	}
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if k8s == nil {
		return "", nil // no dashboard API, so no v2 to require
	}
	versions, err := k8s.GroupVersions(ctx, dashboardAPIGroup)
	if err != nil {
		return "", fmt.Errorf("cannot check whether this Grafana serves dashboard schema v2, which this server requires for new dashboards, so the save was refused: %w", err)
	}
	return preferredV2Version(versions), nil
}

// rejectNewV1Dashboard refuses a classic v1 (panels[]) body that would create a
// new dashboard when new dashboards must use schema v2 (newDashboardV2Version).
// A body whose uid names an existing dashboard is an update and passes, as does
// a body with an id and no uid, and everything when the setting is off or v2 is
// not served. Like rejectV1BodyOverV2Stored, it fails closed when discovery is
// inconclusive.
func rejectNewV1Dashboard(ctx context.Context, dashboard map[string]interface{}) error {
	if isV2DashboardJSON(dashboard) {
		return nil
	}
	uid, _ := dashboard["uid"].(string)
	// Grafana saves a body with an id and no uid over that dashboard, or fails
	// with "not found"; it never creates one. With a uid it goes by the uid and
	// creates the dashboard when the uid is new, so the uid is checked below.
	if id, _ := dashboard["id"].(float64); id != 0 && uid == "" {
		return nil
	}
	version, err := newDashboardV2Version(ctx)
	if err != nil || version == "" {
		return err
	}
	if uid != "" {
		ns, err := mcpgrafana.GrafanaNamespace(ctx)
		if err != nil {
			return err
		}
		_, err = mcpgrafana.KubernetesClientFromContext(ctx).Get(ctx, dashboardDescriptor(version), ns, uid)
		if err == nil {
			return nil
		}
		if !isK8sNotFound(err) {
			return fmt.Errorf("check whether dashboard %q exists: %w", uid, err)
		}
	}
	return fmt.Errorf("this server requires new dashboards to use dashboard schema v2, so a classic v1 (panels[]) body cannot create one. Existing v1 dashboards stay editable as v1: send the body with their uid, or use patches. Send a v2 body (top-level elements/layout) instead, with <ds uid> set to a datasource uid. Minimal v2 body: %s", dashboardV2Skeleton)
}

// v2Element is a single entry from a v2 dashboard's `elements` map.
type v2Element struct {
	Name string
	Kind string
	Spec map[string]interface{}
}

// collectElementsV2 returns all entries from a v2 dashboard's `elements` map,
// sorted by panel id (then name) for stable output.
func collectElementsV2(spec map[string]interface{}) []v2Element {
	elements := safeObject(spec, "elements")
	if elements == nil {
		return nil
	}

	out := make([]v2Element, 0, len(elements))
	for name, raw := range elements {
		el, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		inner := safeObject(el, "spec")
		if inner == nil {
			continue
		}
		out = append(out, v2Element{
			Name: name,
			Kind: safeString(el, "kind"),
			Spec: inner,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		idi, idj := safeInt(out[i].Spec, "id"), safeInt(out[j].Spec, "id")
		if idi != idj {
			return idi < idj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// collectAllPanelsV2 returns the inner spec of every Panel element (excluding
// library panels, whose queries are resolved separately), for query extraction.
func collectAllPanelsV2(spec map[string]interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	for _, el := range collectElementsV2(spec) {
		if el.Kind == "Panel" {
			out = append(out, el.Spec)
		}
	}
	return out
}

// findLibraryPanelByIDV2 returns the spec of the LibraryPanel element with the
// given id.
func findLibraryPanelByIDV2(spec map[string]interface{}, panelID int) (map[string]interface{}, bool) {
	for _, el := range collectElementsV2(spec) {
		if el.Kind == "LibraryPanel" && safeInt(el.Spec, "id") == panelID {
			return el.Spec, true
		}
	}
	return nil, false
}

// findPanelByIDV2 returns the spec of the Panel element with the given id.
func findPanelByIDV2(spec map[string]interface{}, panelID int) (map[string]interface{}, error) {
	for _, el := range collectElementsV2(spec) {
		if el.Kind == "Panel" && safeInt(el.Spec, "id") == panelID {
			return el.Spec, nil
		}
	}
	return nil, fmt.Errorf("panel with ID %d not found", panelID)
}

// getPanelQueriesV2 implements get_dashboard_panel_queries for v2 dashboards.
// A LibraryPanel element holds no queries; they are read from its library
// element, whose model has the classic panel shape.
func getPanelQueriesV2(ctx context.Context, spec map[string]interface{}, args DashboardPanelQueriesParams) ([]panelQuery, error) {
	result := make([]panelQuery, 0)
	cache := newLibraryPanelCache()
	found := false
	for _, el := range collectElementsV2(spec) {
		if args.PanelID != nil && safeInt(el.Spec, "id") != *args.PanelID {
			continue
		}
		switch el.Kind {
		case "Panel":
			found = true
			result = append(result, extractPanelQueriesV2(el.Spec)...)
		case "LibraryPanel":
			found = true
			resolved, err := resolveLibraryPanel(ctx, cache, el.Spec)
			if err != nil {
				if args.PanelID != nil {
					return nil, err
				}
				result = append(result, libraryPanelFailure(el.Spec, err))
				continue
			}
			result = append(result, extractPanelQueries(resolved)...)
		}
	}
	if args.PanelID != nil && !found {
		return nil, fmt.Errorf("panel with ID %d not found", *args.PanelID)
	}
	return preparePanelQueries(templatingV1FromV2(spec), args, result, extractDashboardVariablesV2(spec))
}

// extractPanelQueriesV2 extracts all queries from a v2 panel spec. The query
// string is read from the free-form per-query body (query.spec), reusing the
// same field-probe as v1; the datasource type is the query `group` and the uid
// is `datasource.name`.
func extractPanelQueriesV2(panel map[string]interface{}) []panelQuery {
	var queries []panelQuery

	title := safeString(panel, "title")
	data := safeObject(panel, "data")
	if data == nil {
		return queries
	}
	dataSpec := safeObject(data, "spec")
	if dataSpec == nil {
		return queries
	}

	for _, q := range safeArray(dataSpec, "queries") {
		pq, ok := q.(map[string]interface{})
		if !ok {
			continue
		}
		pqSpec := safeObject(pq, "spec")
		if pqSpec == nil {
			continue
		}

		query := safeObject(pqSpec, "query")
		if query == nil {
			continue
		}

		dsInfo := datasourceInfo{Type: safeString(query, "group")}
		if dsRef := safeObject(query, "datasource"); dsRef != nil {
			dsInfo.UID = safeString(dsRef, "name")
		}

		body := safeObject(query, "spec")
		rawQuery := extractQueryExpression(body)
		result := panelQuery{
			Title:      title,
			Query:      rawQuery,
			rawTarget:  queryTargetFields(body),
			Datasource: dsInfo,
			RefID:      safeString(pqSpec, "refId"),
			interval:   panelIntervalOptionsV2(panel),
		}
		result.interval.minStep = safeString(body, "interval")

		// As in v1, a target built in a visual editor has no string expression;
		// hand back the query body rather than dropping the panel.
		if rawQuery == "" {
			if body == nil || !targetDescribesQuery(body) {
				continue
			}
			result.Target = queryTargetFields(body)
		} else {
			result.LegendFormat = safeString(body, "legendFormat")
		}

		queries = append(queries, result)
	}

	return queries
}

// extractDashboardVariablesV2 extracts variable definitions from a v2
// dashboard's `variables` array.
func extractDashboardVariablesV2(spec map[string]interface{}) map[string]VariableInfo {
	variables := make(map[string]VariableInfo)

	for _, v := range safeArray(spec, "variables") {
		vk, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		vspec := safeObject(vk, "spec")
		if vspec == nil {
			continue
		}
		name := safeString(vspec, "name")
		if name == "" {
			continue
		}

		info := VariableInfo{Name: name}

		if current := safeObject(vspec, "current"); current != nil {
			if val, ok := current["value"]; ok {
				switch t := val.(type) {
				case string:
					info.CurrentValue = t
				case []interface{}:
					strs := make([]string, 0, len(t))
					for _, item := range t {
						if s, ok := item.(string); ok {
							strs = append(strs, s)
						}
					}
					info.CurrentValue = strings.Join(strs, ",")
				}
			}
		}

		// Default value: first option, or the query for constant variables.
		if options := safeArray(vspec, "options"); len(options) > 0 {
			if first, ok := options[0].(map[string]interface{}); ok {
				if val, ok := first["value"].(string); ok {
					info.DefaultValue = val
				}
			}
		}
		if info.DefaultValue == "" && strings.TrimSuffix(safeString(vk, "kind"), "Variable") == "Constant" {
			info.DefaultValue = safeString(vspec, "query")
		}

		variables[name] = info
	}

	return variables
}

// dashboardSummaryV2 implements get_dashboard_summary for v2 dashboards.
func dashboardSummaryV2(spec map[string]interface{}, uid string, meta *models.DashboardMeta) (*DashboardSummary, error) {
	summary := &DashboardSummary{
		UID:         uid,
		Meta:        meta,
		Title:       safeString(spec, "title"),
		Description: safeString(spec, "description"),
		Tags:        safeStringSlice(spec, "tags"),
	}

	if ts := safeObject(spec, "timeSettings"); ts != nil {
		summary.TimeRange = TimeRangeSummary{
			From: safeString(ts, "from"),
			To:   safeString(ts, "to"),
		}
		summary.Refresh = safeString(ts, "autoRefresh")
	}

	for _, el := range collectElementsV2(spec) {
		summary.Panels = append(summary.Panels, extractPanelSummaryV2(el))
	}
	summary.PanelCount = len(summary.Panels)

	for _, v := range safeArray(spec, "variables") {
		if vk, ok := v.(map[string]interface{}); ok {
			summary.Variables = append(summary.Variables, extractVariableSummaryV2(vk))
		}
	}

	return summary, nil
}

// extractPanelSummaryV2 builds a PanelSummary from a v2 element. The panel type
// is the visualization plugin id (vizConfig.group); for library panels it is
// the element kind.
func extractPanelSummaryV2(el v2Element) PanelSummary {
	summary := PanelSummary{
		ID:          safeInt(el.Spec, "id"),
		Title:       safeString(el.Spec, "title"),
		Description: safeString(el.Spec, "description"),
	}

	if el.Kind == "Panel" {
		if viz := safeObject(el.Spec, "vizConfig"); viz != nil {
			summary.Type = safeString(viz, "group")
		}
		if data := safeObject(el.Spec, "data"); data != nil {
			if dataSpec := safeObject(data, "spec"); dataSpec != nil {
				summary.QueryCount = len(safeArray(dataSpec, "queries"))
			}
		}
	} else {
		summary.Type = el.Kind
	}

	return summary
}

// extractVariableSummaryV2 builds a VariableSummary from a v2 variable entry.
// The type is derived from the discriminator kind (e.g. "QueryVariable" -> "query").
func extractVariableSummaryV2(vk map[string]interface{}) VariableSummary {
	summary := VariableSummary{
		Type: strings.ToLower(strings.TrimSuffix(safeString(vk, "kind"), "Variable")),
	}
	if spec := safeObject(vk, "spec"); spec != nil {
		summary.Name = safeString(spec, "name")
		summary.Label = safeString(spec, "label")
	}
	return summary
}

// extractPanelInfoV2 is extractPanelInfo for a v2 panel spec. A v2 query keeps
// its plugin-specific fields in query.spec, its refId on the PanelQuery and its
// datasource in query.datasource.name, so RawTarget is a copy of the body plus
// the refId and datasource the panel query executors read.
func extractPanelInfoV2(panel map[string]interface{}, queryIndex int) (*panelInfo, error) {
	info := &panelInfo{
		ID:       safeInt(panel, "id"),
		Title:    safeString(panel, "title"),
		Interval: panelIntervalOptionsV2(panel),
	}

	var queries []interface{}
	if data := safeObject(panel, "data"); data != nil {
		if dataSpec := safeObject(data, "spec"); dataSpec != nil {
			queries = safeArray(dataSpec, "queries")
		}
	}
	if len(queries) == 0 {
		return nil, fmt.Errorf("panel has no query targets")
	}
	if queryIndex < 0 || queryIndex >= len(queries) {
		return nil, fmt.Errorf("queryIndex %d out of range (panel has %d queries, valid range: 0-%d)", queryIndex, len(queries), len(queries)-1)
	}

	pq, _ := queries[queryIndex].(map[string]interface{})
	pqSpec := safeObject(pq, "spec")
	query := safeObject(pqSpec, "query")
	if query == nil {
		return nil, fmt.Errorf("invalid target format")
	}

	info.DatasourceType = safeString(query, "group")
	if ref := safeObject(query, "datasource"); ref != nil {
		info.DatasourceUID = safeString(ref, "name")
	}
	if info.DatasourceUID == "" {
		return nil, fmt.Errorf("could not determine datasource for panel")
	}

	target := map[string]interface{}{}
	for k, v := range safeObject(query, "spec") {
		target[k] = v
	}
	target["refId"] = safeString(pqSpec, "refId")
	target["datasource"] = map[string]interface{}{"uid": info.DatasourceUID, "type": info.DatasourceType}
	info.RawTarget = target
	info.Interval.minStep = safeString(target, "interval")

	// CloudWatch and Infinity panels use structured targets rather than string expressions
	info.Query = panelQueryExpression(target, info.DatasourceType)
	if info.Query == "" && !usesStructuredTarget(info.DatasourceType) {
		return nil, errNoQueryExpression
	}

	return info, nil
}

// templatingV1FromV2 converts a v2 dashboard's variables to the v1
// `templating.list` shape that run_panel_query reads.
func templatingV1FromV2(spec map[string]interface{}) map[string]interface{} {
	list := []interface{}{}
	for _, v := range safeArray(spec, "variables") {
		vk, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		vspec := safeObject(vk, "spec")
		if vspec == nil {
			continue
		}

		variable := map[string]interface{}{}
		for _, key := range []string{"name", "current", "query", "multi", "includeAll", "allValue", "options", "refresh", "auto", "auto_min", "auto_count"} {
			if val, ok := vspec[key]; ok {
				variable[key] = val
			}
		}
		// Only constant and textbox variables need their v1 type: their value
		// falls back to `query` when no `current` is saved.
		switch safeString(vk, "kind") {
		case "ConstantVariable":
			variable["type"] = "constant"
		case "TextVariable":
			variable["type"] = "textbox"
		case "IntervalVariable":
			variable["type"] = "interval"
		case "DatasourceVariable":
			// v2 names the plugin type pluginId; v1 keeps it in query.
			variable["type"] = "datasource"
			variable["query"] = vspec["pluginId"]
			if regex, ok := vspec["regex"]; ok {
				variable["regex"] = regex
			}
		}
		list = append(list, variable)
	}
	return map[string]interface{}{"templating": map[string]interface{}{"list": list}}
}
