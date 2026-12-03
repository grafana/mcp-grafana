package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// saveChartToNotebook saves the chart as a v2 Panel element at the end of a notebook, the element kind the Grafana
// notebook page writes for a panel.
func saveChartToNotebook(ctx context.Context, args SaveChartParams, chart QueryDatasourceParams, core corePanel, fromNB, toNB, fromURL, toURL string) (*mcp.CallToolResult, error) {
	dsType, err := chartDatasourceType(ctx, chart)
	if err != nil {
		return nil, err
	}

	var nb saveDashboard
	panelID := 1
	if args.NotebookUID != nil {
		nb, panelID, err = addNotebookPanel(ctx, *args.NotebookUID, chart, core, dsType)
	} else {
		nb, err = createSavedNotebook(ctx, string(*args.NotebookTitle), chart, core, dsType, fromNB, toNB)
	}
	if err != nil {
		return nil, err
	}

	if link := notebookPageURL(notebookPageBaseURL(ctx), nb.UID); link != "" {
		nb.URL = link + "?from=" + fromURL + "&to=" + toURL
	}
	result := SaveChartResult{Notebook: nb, Panel: savePanel{ID: panelID, Type: core.panel["type"].(string)}, Dropped: core.dropped}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: saveText(string(chart.Type), result)}},
		StructuredContent: result,
	}, nil
}

// createSavedNotebook creates a notebook that holds only the chart, with the time range of the chart.
func createSavedNotebook(ctx context.Context, title string, chart QueryDatasourceParams, core corePanel, dsType, from, to string) (saveDashboard, error) {
	spec, err := newNotebookSpec(title, []string{}, nil)
	if err != nil {
		return saveDashboard{}, err
	}
	spec.TimeSettings.From, spec.TimeSettings.To = from, to
	spec.Elements["panel-1"] = savedV2Panel(chart, core, 1, dsType)
	spec.Layout.Spec.Cells = append(spec.Layout.Spec.Cells, notebookPanelItem("panel-1"))

	body, err := notebooksRequest(ctx, http.MethodPost, "", nil, map[string]any{
		"apiVersion": notebooksAPIVersion,
		"kind":       notebooksKind,
		"metadata":   map[string]any{"generateName": "notebook-"},
		"spec":       spec,
	}, "notebooks:create")
	if err != nil {
		return saveDashboard{}, saveRefusal(err, "notebook")
	}
	var created notebookResource
	if err := json.Unmarshal(body, &created); err != nil || created.Metadata.Name == "" {
		return saveDashboard{}, fmt.Errorf("writing the notebook: the answer has no name")
	}
	return saveDashboard{UID: created.Metadata.Name, Title: title}, nil
}

// addNotebookPanel appends the chart to a notebook. The write sends the metadata it read, so Grafana refuses it with
// a conflict when the notebook changed in between.
func addNotebookPanel(ctx context.Context, uid string, chart QueryDatasourceParams, core corePanel, dsType string) (saveDashboard, int, error) {
	body, err := notebooksRequest(ctx, http.MethodGet, uid, nil, nil, "notebooks:read")
	if err != nil {
		return saveDashboard{}, 0, saveRefusal(err, "notebook")
	}
	var current struct {
		Metadata json.RawMessage `json:"metadata"`
		Spec     map[string]any  `json:"spec"`
	}
	if err := json.Unmarshal(body, &current); err != nil || current.Spec == nil {
		return saveDashboard{}, 0, fmt.Errorf("reading the notebook %s: the answer has no spec", uid)
	}
	if err := validateNotebookSpec(current.Spec); err != nil {
		return saveDashboard{}, 0, fmt.Errorf("the notebook %s cannot take the chart: %w. The chart is not saved", uid, err)
	}

	elements := safeObject(current.Spec, "elements")
	if elements == nil {
		elements = map[string]any{}
		current.Spec["elements"] = elements
	}
	id := 1
	for _, el := range elements {
		if m, ok := el.(map[string]any); ok && safeString(m, "kind") == "Panel" {
			id = max(id, safeInt(safeObject(m, "spec"), "id")+1)
		}
	}
	name := fmt.Sprintf("panel-%d", id)
	for elements[name] != nil {
		name += "-saved"
	}
	elements[name] = savedV2Panel(chart, core, id, dsType)

	layout := safeObject(current.Spec, "layout")
	layoutSpec := safeObject(layout, "spec")
	if layoutSpec == nil {
		layoutSpec = map[string]any{}
		layout["spec"] = layoutSpec
	}
	layoutSpec["cells"] = append(safeArray(layoutSpec, "cells"), notebookPanelItem(name))

	if _, err := notebooksRequest(ctx, http.MethodPut, uid, nil, map[string]any{
		"apiVersion": notebooksAPIVersion,
		"kind":       notebooksKind,
		"metadata":   current.Metadata,
		"spec":       current.Spec,
	}, "notebooks:write"); err != nil {
		return saveDashboard{}, 0, saveRefusal(err, "notebook")
	}
	return saveDashboard{UID: uid, Title: safeString(current.Spec, "title")}, id, nil
}

func notebookPanelItem(name string) notebookLayoutItem {
	item := notebookLayoutItem{Kind: "NotebookLayoutItem"}
	item.Spec.Element.Kind = "ElementReference"
	item.Spec.Element.Name = name
	item.Spec.Source = "user"
	return item
}
