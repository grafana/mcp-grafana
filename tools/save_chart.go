package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend/gtime"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
	"github.com/invopop/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// save_chart saves a chart of render_grafana_app to a dashboard as a new panel (viz-contract 9-save.md). It always
// writes the core panel of the chart, so any Grafana of coreVersion or newer can draw it without a plugin.

const (
	saveChartName = "save_chart"
	// The size of a saved panel in the grid of the dashboard. The contract leaves the place of the panel open.
	savePanelWidth  = 12
	savePanelHeight = 8
	// The schema version of a new dashboard: one that Grafana of coreVersion knows, so it runs few migrations.
	saveSchemaVersion = 41
)

// SaveChartParams are the arguments of save_chart (schemas/save-chart-args.schema.json). The target rules of save.30
// are checked in code, because the tool schemas of this server cannot hold the boolean schemas of the contract.
type SaveChartParams struct {
	DashboardUID *string        `json:"dashboardUid,omitempty" jsonschema:"minLength=1,description=UID of the dashboard that gets the panel. Not with title."`
	Title        *saveTitle     `json:"title,omitempty" jsonschema:"description=Title of a new dashboard that gets the panel. Not with dashboardUid."`
	FolderUID    *string        `json:"folderUid,omitempty" jsonschema:"minLength=1,description=Optional UID of the folder of the new dashboard. With none\\, the root folder. Needs title."`
	Chart        saveChartInput `json:"chart" jsonschema:"required"`
}

type saveTitle string

func (saveTitle) JSONSchema() *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Pattern: `\S`}
}

// saveChartInput holds the query_datasource arguments of the chart (save.31). The schema gives only its type.
type saveChartInput map[string]any

func (saveChartInput) JSONSchema() *jsonschema.Schema {
	props := jsonschema.NewProperties()
	minLength := uint64(1)
	props.Set("type", &jsonschema.Schema{Type: "string", MinLength: &minLength, Description: "The chart, as the type of query_datasource."})
	return &jsonschema.Schema{
		Type:        "object",
		Description: "The arguments of the query_datasource call of the chart, with its type.",
		Required:    []string{"type"},
		Properties:  props,
	}
}

// SaveChartResult is the structured content of a result (schemas/save-chart-result.schema.json).
type SaveChartResult struct {
	Dashboard saveDashboard `json:"dashboard"`
	Panel     savePanel     `json:"panel"`
	Dropped   []string      `json:"dropped"`
}

type saveDashboard struct {
	UID   string `json:"uid"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}

type savePanel struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
}

// errSaveRefused is a tool error that already has its text, for example a code of states.json (save.38 to save.41).
type errSaveRefused struct{ result *mcp.CallToolResult }

func (e errSaveRefused) Error() string { return e.result.Content[0].(*mcp.TextContent).Text }

func saveError(code, message string) error { return errSaveRefused{dsToolError(code, message)} }

var (
	errSaveConflict  = saveError("save-conflict", "The dashboard changed during the save. The chart is not saved. Save again.")
	errSaveForbidden = saveError("save-forbidden", "The user does not have the permission to save to this target. The chart is not saved.")
)

func errSaveNotFound(kind string) error {
	return saveError("save-not-found", fmt.Sprintf("The %s of the target does not exist. The chart is not saved.", kind))
}

func saveChart(ctx context.Context, args SaveChartParams) (*mcp.CallToolResult, error) {
	chart, err := checkSaveArgs(args)
	if err != nil {
		return nil, err
	}
	core, err := coreSavePanel(chart)
	if err != nil {
		return nil, err
	}
	if err := checkCoreVersion(mcpgrafana.GrafanaVersion(ctx)); err != nil {
		return nil, err
	}
	from, to, err := saveTimeRange(chart.From, chart.To, dsNow())
	if err != nil {
		return nil, err
	}

	var dash saveDashboard
	var panelID int
	if args.DashboardUID != nil {
		dash, panelID, err = addSavedPanel(ctx, *args.DashboardUID, chart, core)
	} else {
		dash, err = createSavedDashboard(ctx, strings.TrimSpace(string(*args.Title)), args.FolderUID, chart, core, from, to)
		panelID = 1
	}
	var refused errSaveRefused
	if errors.As(err, &refused) {
		return refused.result, nil
	}
	if err != nil {
		return nil, err
	}

	if base, err := grafanaBaseURLFromContext(ctx); err == nil {
		dash.URL = base + "/d/" + url.PathEscape(dash.UID) + "?from=" + saveURLValue(from) + "&to=" + saveURLValue(to)
	}
	result := SaveChartResult{Dashboard: dash, Panel: savePanel{ID: panelID, Type: core.panel["type"].(string)}, Dropped: core.dropped}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: saveText(string(chart.Type), result)}},
		StructuredContent: result,
	}, nil
}

// checkSaveArgs checks the target (save.30) and the chart (save.31) before any read (save.32).
func checkSaveArgs(args SaveChartParams) (QueryDatasourceParams, error) {
	var chart QueryDatasourceParams
	switch {
	case args.DashboardUID != nil && args.Title != nil:
		return chart, fmt.Errorf("give dashboardUid or title, not both")
	case args.DashboardUID == nil && args.Title == nil:
		return chart, fmt.Errorf("give dashboardUid for a dashboard that exists, or title for a new dashboard")
	case args.DashboardUID != nil && *args.DashboardUID == "":
		return chart, fmt.Errorf("dashboardUid must not be empty")
	case args.DashboardUID != nil && args.FolderUID != nil:
		return chart, fmt.Errorf("folderUid needs title: a save to a dashboard that exists keeps its folder")
	case args.Title != nil && strings.TrimSpace(string(*args.Title)) == "":
		return chart, fmt.Errorf("title must have a character that is not white space")
	case args.FolderUID != nil && *args.FolderUID == "":
		return chart, fmt.Errorf("folderUid must not be empty")
	}

	// The chart is checked as the arguments of query_datasource (tool.4). The Source takes no chart options yet
	// (tool.37), so options and fieldConfig are not valid keys.
	body, err := json.Marshal(args.Chart)
	if err != nil {
		return chart, fmt.Errorf("chart: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&chart); err != nil {
		return chart, fmt.Errorf("chart is not valid query_datasource arguments: %w", err)
	}
	if chart.DatasourceUID == "" {
		return chart, fmt.Errorf("chart: datasourceUid is required")
	}
	if chart.Type == "" {
		return chart, fmt.Errorf("chart: type is required, because save_chart does not query to pick the chart")
	}
	if vizChartByName(vizCharts, string(chart.Type)) == nil {
		return chart, fmt.Errorf("chart: type must be one of: %s", strings.Join(vizChartNames(), ", "))
	}
	if err := chart.Title.validate(); err != nil {
		return chart, fmt.Errorf("chart: %w", err)
	}
	from, to, err := resolveDSRange(chart.From, chart.To, dsNow())
	if err != nil {
		return chart, fmt.Errorf("chart: %w", err)
	}
	if _, err := prepareDSQueries(chart.DatasourceUID, chart.Queries, from, to); err != nil {
		return chart, fmt.Errorf("chart: %w", err)
	}
	return chart, nil
}

// saveTimeRange gives the from and the to of a save (save.20): a relative value as it is, or an absolute time.
func saveTimeRange(from, to dsTime, now time.Time) (saveTime, saveTime, error) {
	tr := gtime.TimeRange{From: string(cmp.Or(from, defaultDSFrom)), To: string(cmp.Or(to, defaultDSTo)), Now: now}
	f, err := newSaveTime(tr.From, tr.ParseFrom)
	if err != nil {
		return saveTime{}, saveTime{}, fmt.Errorf("chart: parsing from: %w", err)
	}
	t, err := newSaveTime(tr.To, tr.ParseTo)
	if err != nil {
		return saveTime{}, saveTime{}, fmt.Errorf("chart: parsing to: %w", err)
	}
	return f, t, nil
}

// saveTime is a relative value, or an absolute time when relative is "".
type saveTime struct {
	relative string
	absolute time.Time
}

func newSaveTime(value string, parse func(...gtime.TimeRangeOption) (time.Time, error)) (saveTime, error) {
	if strings.HasPrefix(value, "now") {
		return saveTime{relative: value}, nil
	}
	t, err := parse()
	return saveTime{absolute: t}, err
}

// dashboardValue is the value of the time range of a new dashboard (save.23).
func (t saveTime) dashboardValue() string {
	if t.relative != "" {
		return t.relative
	}
	return t.absolute.UTC().Format("2006-01-02T15:04:05.000Z")
}

// saveURLValue is the value of a query parameter of the dashboard URL (save.24).
func saveURLValue(t saveTime) string {
	value := t.relative
	if value == "" {
		value = strconv.FormatInt(t.absolute.UnixMilli(), 10)
	}
	var b strings.Builder
	for _, c := range []byte(value) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// saveText is the text of the result (save.45).
func saveText(chart string, r SaveChartResult) string {
	lines := []string{
		fmt.Sprintf("Saved %s as panel %d (%s) of the dashboard %s.", chart, r.Panel.ID, r.Panel.Type, r.Dashboard.UID),
		"Title: " + strings.Join(strings.Fields(r.Dashboard.Title), " "),
	}
	if r.Dashboard.URL != "" {
		lines = append(lines, "URL: "+r.Dashboard.URL)
	}
	if len(r.Dropped) > 0 {
		lines = append(lines, "Options not saved: "+strings.Join(r.Dropped, ", ")+".")
	}
	return strings.Join(lines, "\n")
}

// savedTargets are the queries of the saved panel: the queries of the chart, each with the data source of the chart.
func savedTargets(chart QueryDatasourceParams) []any {
	targets := make([]any, len(chart.Queries))
	for i, q := range chart.Queries {
		q = maps.Clone(q)
		if q["datasource"] == nil {
			q["datasource"] = map[string]any{"uid": chart.DatasourceUID}
		}
		targets[i] = q
	}
	return targets
}

// savedV1Panel is the v1 JSON of the saved panel: the core panel with its id, its place and its queries.
func savedV1Panel(chart QueryDatasourceParams, core corePanel, id int, y float64) map[string]any {
	panel := maps.Clone(core.panel)
	panel["id"] = id
	panel["gridPos"] = map[string]any{"x": 0, "y": y, "w": savePanelWidth, "h": savePanelHeight}
	panel["datasource"] = map[string]any{"uid": chart.DatasourceUID}
	panel["targets"] = savedTargets(chart)
	return panel
}

func createSavedDashboard(ctx context.Context, title string, folderUID *string, chart QueryDatasourceParams, core corePanel, from, to saveTime) (saveDashboard, error) {
	body := map[string]any{
		"dashboard": map[string]any{
			"title":         title,
			"schemaVersion": saveSchemaVersion,
			"time":          map[string]any{"from": from.dashboardValue(), "to": to.dashboardValue()},
			"panels":        []any{savedV1Panel(chart, core, 1, 0)},
		},
		"overwrite": false,
		"message":   "Saved a chart of the Grafana App",
	}
	if folderUID != nil {
		body["folderUid"] = *folderUID
	}
	uid, err := postSavedDashboard(ctx, body, "folder")
	if err != nil {
		return saveDashboard{}, err
	}
	return saveDashboard{UID: uid, Title: title}, nil
}

// addSavedPanel adds the panel to a dashboard that exists, and writes it with the version that it read (save.36,
// save.37). It gives the dashboard and the id of the panel.
func addSavedPanel(ctx context.Context, uid string, chart QueryDatasourceParams, core corePanel) (saveDashboard, int, error) {
	if k8s := mcpgrafana.KubernetesClientFromContext(ctx); k8s != nil {
		if versions, err := k8s.GroupVersions(ctx, dashboardAPIGroup); err == nil && slices.Contains(versions, dashboardReadVersion) {
			res, err := fetchDashboard(ctx, uid, true)
			if err != nil {
				return saveDashboard{}, 0, saveK8sError(err, "dashboard")
			}
			if res.IsV2 {
				return addSavedPanelV2(ctx, uid, res, chart, core)
			}
		}
	}
	return addSavedPanelV1(ctx, uid, chart, core)
}

func addSavedPanelV1(ctx context.Context, uid string, chart QueryDatasourceParams, core corePanel) (saveDashboard, int, error) {
	status, raw, err := grafanaRequest(ctx, http.MethodGet, "/api/dashboards/uid/"+url.PathEscape(uid), nil)
	if err != nil {
		return saveDashboard{}, 0, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return saveDashboard{}, 0, errSaveNotFound("dashboard")
	case http.StatusUnauthorized, http.StatusForbidden:
		return saveDashboard{}, 0, errSaveForbidden
	default:
		return saveDashboard{}, 0, grafanaStatusError("reading the dashboard", status, raw)
	}
	var read struct {
		Dashboard map[string]any `json:"dashboard"`
		Meta      struct {
			FolderUID string `json:"folderUid"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &read); err != nil || read.Dashboard == nil {
		return saveDashboard{}, 0, fmt.Errorf("reading the dashboard %s: the answer has no dashboard", uid)
	}

	dashboard := read.Dashboard
	panels, _ := dashboard["panels"].([]any)
	id, y := nextV1Panel(panels)
	dashboard["panels"] = append(panels, savedV1Panel(chart, core, id, y))
	body := map[string]any{"dashboard": dashboard, "overwrite": false, "message": "Saved a chart of the Grafana App"}
	if read.Meta.FolderUID != "" {
		body["folderUid"] = read.Meta.FolderUID
	}
	if _, err := postSavedDashboard(ctx, body, "dashboard"); err != nil {
		return saveDashboard{}, 0, err
	}
	title, _ := dashboard["title"].(string)
	return saveDashboard{UID: uid, Title: title}, id, nil
}

// nextV1Panel gives the id after the largest id of the panels, also of the panels in collapsed rows, and the bottom
// of the grid.
func nextV1Panel(panels []any) (int, float64) {
	maxID, bottom := 0.0, 0.0
	var walk func([]any)
	walk = func(panels []any) {
		for _, p := range panels {
			panel, _ := p.(map[string]any)
			if id, ok := panel["id"].(float64); ok {
				maxID = max(maxID, id)
			}
			if pos, ok := panel["gridPos"].(map[string]any); ok {
				y, _ := pos["y"].(float64)
				h, _ := pos["h"].(float64)
				bottom = max(bottom, y+h)
			}
			if nested, ok := panel["panels"].([]any); ok {
				walk(nested)
			}
		}
	}
	walk(panels)
	return int(maxID) + 1, bottom
}

// postSavedDashboard writes a v1 dashboard with no overwrite, and gives its UID. notFound is the kind of target that
// a not-found answer names.
func postSavedDashboard(ctx context.Context, body map[string]any, notFound string) (string, error) {
	status, raw, err := grafanaRequest(ctx, http.MethodPost, "/api/dashboards/db", body)
	if err != nil {
		return "", err
	}
	var answer struct {
		UID     string `json:"uid"`
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &answer)
	switch {
	case status == http.StatusOK && answer.UID != "":
		return answer.UID, nil
	case status == http.StatusPreconditionFailed && answer.Status == "version-mismatch":
		return "", errSaveConflict
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "", errSaveForbidden
	case status == http.StatusNotFound,
		status == http.StatusBadRequest && strings.EqualFold(answer.Message, "folder not found"):
		return "", errSaveNotFound(notFound)
	}
	return "", grafanaStatusError("writing the dashboard", status, raw)
}

// grafanaRequest sends a request to the Grafana of the context, and gives the status and the body of the answer.
func grafanaRequest(ctx context.Context, method, path string, body any) (int, []byte, error) {
	client, baseURL, err := newDSQueryHTTPClient(ctx)
	if err != nil {
		return 0, nil, err
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("marshaling the request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return 0, nil, fmt.Errorf("creating the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := readResponseBody(resp.Body, maxDSResultBytes)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("reading the answer of %s: %w", path, err)
	}
	return resp.StatusCode, raw, nil
}

// grafanaStatusError is the cause of a failed read or write (save.41). Its text starts with no code of states.json.
func grafanaStatusError(action string, status int, body []byte) error {
	var answer struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &answer) == nil && answer.Message != "" {
		return fmt.Errorf("%s failed with status %d: %s", action, status, answer.Message)
	}
	return fmt.Errorf("%s failed with status %d: %s", action, status, body[:min(len(body), 512)])
}

// addSavedPanelV2 adds the panel to a v2 dashboard with a grid layout, and writes it with the resourceVersion of the
// read (save.37).
func addSavedPanelV2(ctx context.Context, uid string, res *dashboardResult, chart QueryDatasourceParams, core corePanel) (saveDashboard, int, error) {
	spec := res.Spec
	layout, _ := spec["layout"].(map[string]any)
	if kind, _ := layout["kind"].(string); kind != "GridLayout" {
		return saveDashboard{}, 0, fmt.Errorf("save_chart adds a panel to a v2 dashboard with a GridLayout only, and this dashboard has a %s. The chart is not saved", cmp.Or(kind, "layout of no kind"))
	}
	layoutSpec, _ := layout["spec"].(map[string]any)
	if layoutSpec == nil {
		layoutSpec = map[string]any{}
		layout["spec"] = layoutSpec
	}
	ds, err := datasource.ByUID(ctx, chart.DatasourceUID)
	if err != nil {
		return saveDashboard{}, 0, fmt.Errorf("reading the data source %s of the chart: %w", chart.DatasourceUID, err)
	}

	elements, _ := spec["elements"].(map[string]any)
	if elements == nil {
		elements = map[string]any{}
		spec["elements"] = elements
	}
	maxID := 0.0
	for _, el := range elements {
		elSpec, _ := el.(map[string]any)["spec"].(map[string]any)
		if id, ok := elSpec["id"].(float64); ok {
			maxID = max(maxID, id)
		}
	}
	id := int(maxID) + 1
	name := fmt.Sprintf("panel-%d", id)
	for elements[name] != nil {
		name += "-saved"
	}
	elements[name] = savedV2Panel(chart, core, id, ds.Type)

	items, _ := layoutSpec["items"].([]any)
	bottom := 0.0
	for _, it := range items {
		itSpec, _ := it.(map[string]any)["spec"].(map[string]any)
		y, _ := itSpec["y"].(float64)
		h, _ := itSpec["height"].(float64)
		bottom = max(bottom, y+h)
	}
	layoutSpec["items"] = append(items, map[string]any{"kind": "GridLayoutItem", "spec": map[string]any{
		"x": 0, "y": bottom, "width": savePanelWidth, "height": savePanelHeight,
		"element": map[string]any{"kind": "ElementReference", "name": name},
	}})

	res.Object["spec"] = fillV2ListDefaults(spec)
	setDashboardAnnotation(res.Object, annoKeyMessage, "Saved a chart of the Grafana App")
	ns, err := mcpgrafana.GrafanaNamespace(ctx)
	if err != nil {
		return saveDashboard{}, 0, err
	}
	k8s := mcpgrafana.KubernetesClientFromContext(ctx)
	if _, err := k8s.Update(ctx, dashboardDescriptor(res.APIVersion), ns, uid, res.Object); err != nil {
		return saveDashboard{}, 0, saveK8sError(err, "dashboard")
	}
	title, _ := spec["title"].(string)
	return saveDashboard{UID: uid, Title: title}, id, nil
}

// savedV2Panel is the v2 element of the saved panel.
func savedV2Panel(chart QueryDatasourceParams, core corePanel, id int, dsType string) map[string]any {
	queries := make([]any, len(chart.Queries))
	for i, q := range chart.Queries {
		q = maps.Clone(q)
		refID, _ := q["refId"].(string)
		delete(q, "refId")
		delete(q, "datasource")
		queries[i] = map[string]any{"kind": "PanelQuery", "spec": map[string]any{
			"refId":  refID,
			"hidden": false,
			"query": map[string]any{
				"kind": "DataQuery", "group": dsType, "version": "v0",
				"datasource": map[string]any{"name": chart.DatasourceUID},
				"spec":       q,
			},
		}}
	}
	title, _ := core.panel["title"].(string)
	return map[string]any{"kind": "Panel", "spec": map[string]any{
		"id": id, "title": title, "description": "", "links": []any{},
		"data": map[string]any{"kind": "QueryGroup", "spec": map[string]any{
			"queries": queries, "transformations": []any{}, "queryOptions": map[string]any{},
		}},
		"vizConfig": map[string]any{
			"kind": "VizConfig", "group": core.panel["type"], "version": core.panel["pluginVersion"],
			"spec": map[string]any{"options": core.panel["options"], "fieldConfig": core.panel["fieldConfig"]},
		},
	}}
}

// saveK8sError maps a refusal of the Kubernetes API to a tool error (save.38 to save.40). A conflict is known by its
// reason, not by its status alone.
func saveK8sError(err error, kind string) error {
	var apiErr *mcpgrafana.KubernetesAPIError
	if !errors.As(err, &apiErr) {
		return err
	}
	var status struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(apiErr.Body), &status)
	switch {
	case status.Reason == "Conflict":
		return errSaveConflict
	case apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden:
		return errSaveForbidden
	case apiErr.StatusCode == http.StatusNotFound:
		return errSaveNotFound(kind)
	}
	return err
}

var SaveChart = mcpgrafana.MustTool(
	saveChartName,
	"Save a chart of the Grafana App to a Grafana dashboard as a new panel.",
	saveChart,
	mcpgrafana.WithTitleAnnotation("Save a chart to a dashboard"),
	mcpgrafana.WithReadOnlyHintAnnotation(false),
	mcpgrafana.WithDestructiveHintAnnotation(false),
	mcpgrafana.WithIdempotentHintAnnotation(false),
	mcpgrafana.WithOpenWorldHintAnnotation(false),
	mcpgrafana.RequiresPermissions(
		"dashboards:read", "dashboards:write", "dashboards:create", "datasources:read",
		"dashboard.grafana.app/dashboards:get", "dashboard.grafana.app/dashboards:update",
	),
)

// userActions reads the Grafana actions of the user, each with its scopes, or gives nil when it cannot (tool.51). It
// reads them for each result, so no user gets the actions of another user.
func userActions(ctx context.Context) map[string][]string {
	status, raw, err := grafanaRequest(ctx, http.MethodGet, "/api/access-control/user/permissions", nil)
	if err != nil || status != http.StatusOK {
		return nil
	}
	var actions map[string][]string
	if json.Unmarshal(raw, &actions) != nil {
		return nil
	}
	return actions
}

// saveAllowed reports if the user has dashboards:write or dashboards:create, in any scope (tool.51).
func saveAllowed(actions map[string][]string) bool {
	_, write := actions["dashboards:write"]
	_, create := actions["dashboards:create"]
	return write || create
}
