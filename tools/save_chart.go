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
	"strconv"
	"strings"
	"time"

	"github.com/grafana/grafana-openapi-client-go/client/dashboards"
	"github.com/grafana/grafana-openapi-client-go/models"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/internal/datasource"
	"github.com/invopop/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// save_chart saves a chart of render_grafana_app to a dashboard as a new panel (viz-contract 9-save.md). It always
// writes the core panel of the chart, so any Grafana of coreVersion or newer can draw it without a plugin.

const (
	// The size of a saved panel in the grid. The contract leaves the place of the panel open.
	savePanelWidth  = 12
	savePanelHeight = 8
	// A schema version that Grafana of coreVersion knows, so a new dashboard runs few migrations.
	saveSchemaVersion = 41
	saveMessage       = "Saved a chart of the Grafana App"
)

// SaveChartParams are the arguments of save_chart (schemas/save-chart-args.schema.json). The target rules of save.30
// are checked in code, because the tool schemas of this server cannot hold the boolean schemas of the contract. The
// pointers tell a missing value from an empty one.
type SaveChartParams struct {
	DashboardUID  *string        `json:"dashboardUid,omitempty" jsonschema:"minLength=1,description=UID of the dashboard that gets the panel. Not with title."`
	Title         *saveTitle     `json:"title,omitempty" jsonschema:"description=Title of a new dashboard that gets the panel. Not with dashboardUid."`
	FolderUID     *string        `json:"folderUid,omitempty" jsonschema:"minLength=1,description=Optional UID of the folder of the new dashboard. With none\\, the root folder. Needs title."`
	NotebookUID   *string        `json:"notebookUid,omitempty" jsonschema:"minLength=1,description=UID of the notebook that gets the chart at its end. Not with another target."`
	NotebookTitle *saveTitle     `json:"notebookTitle,omitempty" jsonschema:"description=Title of a new notebook that gets the chart. Not with another target."`
	Chart         saveChartInput `json:"chart" jsonschema:"required"`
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
	Dashboard saveDashboard `json:"dashboard,omitzero"`
	Notebook  saveDashboard `json:"notebook,omitzero"`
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

// saveError is a tool error of states.json (save.38 to save.40). A handler error becomes a tool error with its text: the
// code, a colon and the message, which ends with a period (tool.25).
type saveError string

func (e saveError) Error() string { return string(e) }

const (
	errSaveConflict         saveError = "save-conflict: The dashboard changed during the save. The chart is not saved. Save again."
	errSaveNotebookConflict saveError = "save-conflict: The notebook changed during the save. The chart is not saved. Save again."
	errSaveForbidden        saveError = "save-forbidden: The user does not have the permission to save to this target. The chart is not saved."
)

func errSaveNotFound(kind string) error {
	return saveError(fmt.Sprintf("save-not-found: The %s of the target does not exist. The chart is not saved.", kind))
}

func saveChart(ctx context.Context, args SaveChartParams, listed saveListing) (*mcp.CallToolResult, error) {
	chart, from, to, err := checkSaveArgs(args)
	if err != nil {
		return nil, err
	}
	// The check of the core panel is before the check of the options (save.60), so the App does not save again with
	// no options (save.51) a chart that the Source then refuses.
	core, err := coreSavePanel(chart)
	if err != nil {
		return nil, err
	}
	// The options of the chart are checked before any read (save.33).
	if _, _, problems := checkChartOptions(chart); len(problems) > 0 {
		return invalidChartOptions(string(chart.Type), problems, listed), nil
	}
	if err := checkCoreVersion(mcpgrafana.GrafanaVersion(ctx)); err != nil {
		return nil, err
	}
	fromDash, fromURL := saveTimes(chart.From, defaultDSFrom, from)
	toDash, toURL := saveTimes(chart.To, defaultDSTo, to)

	if args.NotebookUID != nil || args.NotebookTitle != nil {
		return saveChartToNotebook(ctx, args, chart, core, fromDash, toDash, fromURL, toURL)
	}

	var dash saveDashboard
	panelID := 1
	if args.DashboardUID != nil {
		dash, panelID, err = addSavedPanel(ctx, *args.DashboardUID, chart, core)
	} else {
		dash, err = createSavedDashboard(ctx, string(*args.Title), args.FolderUID, chart, core, fromDash, toDash)
	}
	if err != nil {
		return nil, err
	}

	if base, err := grafanaBaseURLFromContext(ctx); err == nil {
		dash.URL = base + "/d/" + url.PathEscape(dash.UID) + "?from=" + fromURL + "&to=" + toURL
	}
	result := SaveChartResult{Dashboard: dash, Panel: savePanel{ID: panelID, Type: core.panel["type"].(string)}, Dropped: core.dropped}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: saveText(string(chart.Type), result)}},
		StructuredContent: result,
	}, nil
}

// checkSaveArgs checks the target (save.30) and the chart (save.31) before any read (save.32). It gives the chart and
// its absolute time range.
func checkSaveArgs(args SaveChartParams) (chart QueryDatasourceParams, from, to time.Time, err error) {
	targets := 0
	for _, set := range []bool{args.DashboardUID != nil, args.Title != nil, args.NotebookUID != nil, args.NotebookTitle != nil} {
		if set {
			targets++
		}
	}
	switch {
	case targets > 1:
		err = fmt.Errorf("give only one target of dashboardUid, title, notebookUid and notebookTitle")
	case targets == 0:
		err = fmt.Errorf("give dashboardUid or title for a dashboard, or notebookUid or notebookTitle for a notebook")
	case args.NotebookUID != nil && *args.NotebookUID == "":
		err = fmt.Errorf("notebookUid must not be empty")
	case args.NotebookTitle != nil && strings.TrimSpace(string(*args.NotebookTitle)) == "":
		err = fmt.Errorf("notebookTitle must have a character that is not white space")
	case args.FolderUID != nil && args.Title == nil:
		err = fmt.Errorf("folderUid needs title: only a new dashboard takes a folder")
	case args.DashboardUID != nil && *args.DashboardUID == "":
		err = fmt.Errorf("dashboardUid must not be empty")
	case args.Title != nil && strings.TrimSpace(string(*args.Title)) == "":
		err = fmt.Errorf("title must have a character that is not white space")
	case args.FolderUID != nil && *args.FolderUID == "":
		err = fmt.Errorf("folderUid must not be empty")
	}
	if err != nil {
		return
	}

	// The chart is checked as the arguments of query_datasource (tool.4).
	body, err := json.Marshal(args.Chart)
	if err != nil {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&chart); err != nil {
		err = fmt.Errorf("chart is not valid query_datasource arguments: %w", err)
		return
	}
	switch {
	case chart.DatasourceUID == "":
		err = fmt.Errorf("datasourceUid is required")
	case chart.Type == "":
		err = fmt.Errorf("type is required, because save_chart does not query to pick the chart")
	case vizChartByName(vizCharts, string(chart.Type)) == nil:
		err = fmt.Errorf("type must be one of: %s", strings.Join(vizChartNames(), ", "))
	default:
		err = chart.Title.validate()
	}
	if err == nil {
		from, to, err = resolveDSRange(chart.From, chart.To, dsNow())
	}
	if err == nil {
		_, err = prepareDSQueries(chart.DatasourceUID, chart.Queries, from, to)
	}
	if err != nil {
		err = fmt.Errorf("chart: %w", err)
	}
	return
}

// saveTimes gives a time of the save as a new dashboard writes it (save.23) and as the URL gives it (save.24). A value
// that starts with now stays relative; any other is the absolute time it resolved to (save.20).
func saveTimes(value dsTime, fallback string, resolved time.Time) (dashboard, query string) {
	if v := cmp.Or(string(value), fallback); strings.HasPrefix(v, "now") {
		// save.24 encodes a space as %20, where url.QueryEscape gives +.
		return v, strings.ReplaceAll(url.QueryEscape(v), "+", "%20")
	}
	return resolved.UTC().Format("2006-01-02T15:04:05.000Z"), strconv.FormatInt(resolved.UnixMilli(), 10)
}

// saveText is the text of the result (save.45).
func saveText(chart string, r SaveChartResult) string {
	kind, target := "dashboard", r.Dashboard
	if r.Notebook.UID != "" {
		kind, target = "notebook", r.Notebook
	}
	lines := []string{
		fmt.Sprintf("Saved %s as panel %d (%s) of the %s %s.", chart, r.Panel.ID, r.Panel.Type, kind, target.UID),
		"Title: " + strings.Join(strings.Fields(target.Title), " "),
	}
	if target.URL != "" {
		lines = append(lines, "URL: "+target.URL)
	}
	if len(r.Dropped) > 0 {
		lines = append(lines, "Options not saved: "+strings.Join(r.Dropped, ", ")+".")
	}
	return strings.Join(lines, "\n")
}

// savedV1Panel is the v1 JSON of the saved panel: the core panel with its id, its place and the queries of the chart.
func savedV1Panel(chart QueryDatasourceParams, core corePanel, id int, y float64) map[string]any {
	targets := make([]any, len(chart.Queries))
	for i, q := range chart.Queries {
		q = maps.Clone(q)
		if q["datasource"] == nil {
			q["datasource"] = map[string]any{"uid": chart.DatasourceUID}
		}
		targets[i] = q
	}
	panel := maps.Clone(core.panel)
	panel["id"] = id
	panel["gridPos"] = map[string]any{"x": 0, "y": y, "w": savePanelWidth, "h": savePanelHeight}
	panel["datasource"] = map[string]any{"uid": chart.DatasourceUID}
	panel["targets"] = targets
	return panel
}

// createSavedDashboard creates a dashboard with the panel. It has the v2 schema when the server requires it for new
// dashboards (--dashboard-schema), as update_dashboard does, and the v1 schema otherwise.
func createSavedDashboard(ctx context.Context, title string, folderUID *string, chart QueryDatasourceParams, core corePanel, from, to string) (saveDashboard, error) {
	folder := ""
	if folderUID != nil {
		folder = *folderUID
	}
	v2, err := newDashboardV2Version(ctx)
	if err != nil {
		return saveDashboard{}, err
	}
	if v2 != "" {
		uid, err := createSavedDashboardV2(ctx, title, folder, chart, core, from, to)
		return saveDashboard{UID: uid, Title: title}, err
	}
	dashboard := map[string]any{
		"title":         title,
		"schemaVersion": saveSchemaVersion,
		"time":          map[string]any{"from": from, "to": to},
		"panels":        []any{savedV1Panel(chart, core, 1, 0)},
	}
	// The legacy save can't set labels, so a dashboard that must start as a draft is created through the Kubernetes
	// API, as update_dashboard does.
	if draftModeEnabled(ctx) {
		uid, err := createSavedV1Draft(ctx, dashboard, folder)
		return saveDashboard{UID: uid, Title: title}, err
	}
	uid, err := postSavedDashboard(ctx, dashboard, folder, "folder")
	return saveDashboard{UID: uid, Title: title}, err
}

// createSavedV1Draft creates a v1 dashboard as a draft, and gives its UID.
func createSavedV1Draft(ctx context.Context, dashboard map[string]any, folderUID string) (string, error) {
	saved, err := createV1Draft(ctx, "", UpdateDashboardParams{Dashboard: dashboard, FolderUID: folderUID, Message: saveMessage})
	if err != nil {
		return "", saveRefusal(err, "folder")
	}
	if saved == nil || saved.UID == nil || *saved.UID == "" {
		return "", fmt.Errorf("writing the dashboard: the answer has no uid")
	}
	return *saved.UID, nil
}

// createSavedDashboardV2 creates a v2 dashboard with a grid layout that holds the panel, and gives its UID.
func createSavedDashboardV2(ctx context.Context, title, folderUID string, chart QueryDatasourceParams, core corePanel, from, to string) (string, error) {
	dsType, err := chartDatasourceType(ctx, chart)
	if err != nil {
		return "", err
	}
	const name = "panel-1"
	spec := map[string]any{
		"title":        title,
		"timeSettings": map[string]any{"from": from, "to": to},
		"elements":     map[string]any{name: savedV2Panel(chart, core, 1, dsType)},
		"layout":       map[string]any{"kind": "GridLayout", "spec": map[string]any{"items": []any{savedV2GridItem(name, 0)}}},
	}
	saved, err := createOrUpdateDashboardV2(ctx, UpdateDashboardParams{Dashboard: spec, FolderUID: folderUID, Message: saveMessage})
	if err != nil {
		return "", saveRefusal(err, "folder")
	}
	if saved == nil || saved.UID == nil || *saved.UID == "" {
		return "", fmt.Errorf("writing the dashboard: the answer has no uid")
	}
	return *saved.UID, nil
}

// addSavedPanel adds the panel to a dashboard that exists, and writes it with the version that it read (save.36,
// save.37). It gives the dashboard and the id of the panel.
func addSavedPanel(ctx context.Context, uid string, chart QueryDatasourceParams, core corePanel) (saveDashboard, int, error) {
	res, err := fetchDashboard(ctx, uid, true)
	if err != nil {
		return saveDashboard{}, 0, saveRefusal(err, "dashboard")
	}
	dash := saveDashboard{UID: uid, Title: safeString(res.Spec, "title")}
	if res.IsV2 {
		id, err := addSavedPanelV2(ctx, uid, res, chart, core)
		return dash, id, err
	}

	// A dashboard of schemaVersion 15 or older keeps its panels in rows. Grafana moves them to panels when it loads
	// the dashboard, so a panel added next to the rows can overlap them or get lost.
	if len(safeArray(res.Spec, "rows")) > 0 {
		return dash, 0, fmt.Errorf("save_chart cannot add a panel to a dashboard with the old rows layout. Open and save the dashboard in Grafana once to upgrade it. The chart is not saved")
	}
	id, bottom := 1, 0.0
	for _, p := range collectAllPanels(res.Spec) {
		id = max(id, safeInt(p, "id")+1)
		pos := safeObject(p, "gridPos")
		bottom = max(bottom, safeFloat64(pos, "y")+safeFloat64(pos, "h"))
	}
	res.Spec["panels"] = append(safeArray(res.Spec, "panels"), savedV1Panel(chart, core, id, bottom))
	// The write goes by the uid of the body. With none, Grafana would create a second dashboard.
	res.Spec["uid"] = uid
	// The legacy save drops labels, so it would publish a draft. A draft is written back from its stored object, which
	// keeps its labels and folder and carries the resourceVersion of the read (save.37).
	if res.Object != nil && isDraft(res.Object) {
		if _, err := updateV1ViaK8s(ctx, uid, res.Object, UpdateDashboardParams{Dashboard: res.Spec, Message: saveMessage}); err != nil {
			return dash, 0, saveRefusal(err, "dashboard")
		}
		return dash, id, nil
	}
	folderUID := ""
	if res.Meta != nil {
		folderUID = res.Meta.FolderUID
	}
	_, err = postSavedDashboard(ctx, res.Spec, folderUID, "dashboard")
	return dash, id, err
}

// postSavedDashboard writes a v1 dashboard with no overwrite, and gives its UID. notFound is the kind of target that a
// not-found answer names.
func postSavedDashboard(ctx context.Context, dashboard map[string]any, folderUID, notFound string) (string, error) {
	c := mcpgrafana.GrafanaClientFromContext(ctx)
	saved, err := c.Dashboards.PostDashboardWithParams(dashboards.NewPostDashboardParamsWithContext(ctx).WithBody(
		&models.SaveDashboardCommand{Dashboard: dashboard, FolderUID: folderUID, Message: saveMessage},
	))
	if err != nil {
		return "", saveRefusal(err, notFound)
	}
	if saved.Payload == nil || saved.Payload.UID == nil {
		return "", fmt.Errorf("writing the dashboard: the answer has no uid")
	}
	return *saved.Payload.UID, nil
}

// saveRefusal maps a refusal of Grafana to a tool error (save.38 to save.40), or wraps the cause (save.41). A conflict is
// known by the status of the body (v1) or the reason (v2), not by the HTTP status alone.
func saveRefusal(err error, kind string) error {
	var mismatch *dashboards.PostDashboardPreconditionFailed
	var bad *dashboards.PostDashboardBadRequest
	var k8s *mcpgrafana.KubernetesAPIError
	var coded interface{ IsCode(int) bool }
	switch {
	case errors.As(err, &mismatch) && mismatch.Payload != nil && mismatch.Payload.Status == "version-mismatch":
		return errSaveConflict
	case errors.As(err, &bad) && bad.Payload != nil && bad.Payload.Message != nil && strings.EqualFold(*bad.Payload.Message, "folder not found"):
		return errSaveNotFound("folder")
	case errors.As(err, &k8s):
		var status struct{ Reason string }
		_ = json.Unmarshal([]byte(k8s.Body), &status)
		if status.Reason == "Conflict" {
			return errSaveConflict
		}
		coded = statusCode(k8s.StatusCode)
	case !errors.As(err, &coded):
		return err
	}
	switch {
	case coded.IsCode(http.StatusUnauthorized), coded.IsCode(http.StatusForbidden):
		return errSaveForbidden
	case coded.IsCode(http.StatusNotFound):
		return errSaveNotFound(kind)
	case coded.IsCode(http.StatusConflict) && kind == "notebook":
		return errSaveNotebookConflict
	}
	return err
}

type statusCode int

func (s statusCode) IsCode(code int) bool { return int(s) == code }

// addSavedPanelV2 adds the panel to a v2 dashboard with a grid layout, and writes it with the resourceVersion of the
// read (save.37).
func addSavedPanelV2(ctx context.Context, uid string, res *dashboardResult, chart QueryDatasourceParams, core corePanel) (int, error) {
	layout := safeObject(res.Spec, "layout")
	if kind := safeString(layout, "kind"); kind != "GridLayout" {
		return 0, fmt.Errorf("save_chart adds a panel to a v2 dashboard with a GridLayout only, and this dashboard has a %s. The chart is not saved", cmp.Or(kind, "layout of no kind"))
	}
	dsType, err := chartDatasourceType(ctx, chart)
	if err != nil {
		return 0, err
	}

	id := 1
	if elements := collectElementsV2(res.Spec); len(elements) > 0 {
		id = safeInt(elements[len(elements)-1].Spec, "id") + 1
	}
	elements := safeObject(res.Spec, "elements")
	if elements == nil {
		elements = map[string]any{}
		res.Spec["elements"] = elements
	}
	name := fmt.Sprintf("panel-%d", id)
	for elements[name] != nil {
		name += "-saved"
	}
	elements[name] = savedV2Panel(chart, core, id, dsType)

	layoutSpec := safeObject(layout, "spec")
	if layoutSpec == nil {
		layoutSpec = map[string]any{}
		layout["spec"] = layoutSpec
	}
	items := safeArray(layoutSpec, "items")
	bottom := 0.0
	for _, it := range items {
		spec := safeObject(it.(map[string]any), "spec")
		bottom = max(bottom, safeFloat64(spec, "y")+safeFloat64(spec, "height"))
	}
	layoutSpec["items"] = append(items, savedV2GridItem(name, bottom))

	if _, err := updateDashboardV2(ctx, uid, res, UpdateDashboardParams{Message: saveMessage}); err != nil {
		return 0, saveRefusal(err, "dashboard")
	}
	return id, nil
}

// chartDatasourceType gives the type of the data source of the chart, which a v2 query names as its group.
func chartDatasourceType(ctx context.Context, chart QueryDatasourceParams) (string, error) {
	ds, err := datasource.ByUID(ctx, chart.DatasourceUID)
	if err != nil {
		return "", fmt.Errorf("reading the data source %s of the chart: %w", chart.DatasourceUID, err)
	}
	return ds.Type, nil
}

// savedV2GridItem is the grid layout item of the saved panel, at the left of row y.
func savedV2GridItem(name string, y float64) map[string]any {
	return map[string]any{"kind": "GridLayoutItem", "spec": map[string]any{
		"x": 0, "y": y, "width": savePanelWidth, "height": savePanelHeight,
		"element": map[string]any{"kind": "ElementReference", "name": name},
	}}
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
	return map[string]any{"kind": "Panel", "spec": map[string]any{
		"id": id, "title": safeString(core.panel, "title"), "description": "", "links": []any{},
		"data": map[string]any{"kind": "QueryGroup", "spec": map[string]any{
			"queries": queries, "transformations": []any{}, "queryOptions": map[string]any{},
		}},
		"vizConfig": map[string]any{
			"kind": "VizConfig", "group": core.panel["type"], "version": core.panel["pluginVersion"],
			"spec": map[string]any{"options": core.panel["options"], "fieldConfig": core.panel["fieldConfig"]},
		},
	}}
}

// maxPermissionsBytes limits the permissions answer. It lists every scope of the user, so a user with many dashboard
// or folder permissions gets a longer answer than a query result.
const maxPermissionsBytes = 32 << 20

// saveAccess reports if the user has dashboards:write or dashboards:create, and notebooks:write or notebooks:create,
// in any scope (tool.51). It reads the actions for each result, so no user gets the actions of another user. Both are
// false when it cannot read them.
func saveAccess(ctx context.Context) (dashboard, notebook bool) {
	client, baseURL, err := newDSQueryHTTPClient(ctx)
	if err != nil {
		return false, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/access-control/user/permissions", nil)
	if err != nil {
		return false, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		mcpgrafana.LoggerFromContext(ctx).DebugContext(ctx, "save_chart: cannot read the permissions of the user", "status", resp.StatusCode)
		return false, false
	}
	var actions map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxPermissionsBytes)).Decode(&actions); err != nil {
		mcpgrafana.LoggerFromContext(ctx).WarnContext(ctx, "save_chart: cannot read the permissions of the user", "error", err)
		return false, false
	}
	has := func(names ...string) bool {
		for _, n := range names {
			if _, ok := actions[n]; ok {
				return true
			}
		}
		return false
	}
	return has("dashboards:write", "dashboards:create"), has("notebooks:write", "notebooks:create")
}

// SaveChart saves to a dashboard or a notebook.
var SaveChart = newSaveChart(saveListing{dashboard: true, notebook: true})

// newSaveChart makes save_chart. On a server that does not list the notebook tools, it refuses a notebook target
// before any call to Grafana.
func newSaveChart(listed saveListing) mcpgrafana.Tool {
	save := func(ctx context.Context, args SaveChartParams) (*mcp.CallToolResult, error) {
		return saveChart(ctx, args, listed)
	}
	handler := save
	perms := []string{
		"dashboards:read", "dashboards:write", "dashboards:create", "datasources:read",
		"dashboard.grafana.app/dashboards:get", "dashboard.grafana.app/dashboards:update",
		"dashboard.grafana.app/dashboards:create",
	}
	if listed.notebook {
		perms = append(perms,
			"notebooks:read", "notebooks:write", "notebooks:create",
			"dashboard.grafana.app/notebooks:get", "dashboard.grafana.app/notebooks:update",
			"dashboard.grafana.app/notebooks:create",
		)
	} else {
		handler = func(ctx context.Context, args SaveChartParams) (*mcp.CallToolResult, error) {
			if args.NotebookUID != nil || args.NotebookTitle != nil {
				return nil, fmt.Errorf("this server does not save to notebooks: give dashboardUid or title")
			}
			return save(ctx, args)
		}
	}
	return mcpgrafana.MustTool(
		"save_chart",
		"Save a chart of the Grafana App to a Grafana dashboard or notebook as a new panel.",
		handler,
		mcpgrafana.WithTitleAnnotation("Save a chart to a dashboard or notebook"),
		mcpgrafana.WithReadOnlyHintAnnotation(false),
		mcpgrafana.WithDestructiveHintAnnotation(false),
		mcpgrafana.WithIdempotentHintAnnotation(false),
		mcpgrafana.WithOpenWorldHintAnnotation(false),
		mcpgrafana.RequiresPermissions(perms...),
	)
}
