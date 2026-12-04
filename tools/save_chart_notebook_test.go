//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serveNotebook answers the notebooks API for fakeSaveGrafana. The notebook that exists holds a markdown cell and a
// panel with id 3.
func (f *fakeSaveGrafana) serveNotebook(w http.ResponseWriter, r *http.Request, decode func(), answer func(int, any)) {
	status := func(code int) { answer(code, map[string]any{"kind": "Status", "code": code}) }
	switch r.Method {
	case http.MethodGet:
		switch f.notebook {
		case "forbidden":
			status(http.StatusForbidden)
		case "not-found":
			status(http.StatusNotFound)
		default:
			answer(200, saveNotebook())
		}
	case http.MethodPost:
		decode()
		if f.notebook == "forbidden" {
			status(http.StatusForbidden)
			return
		}
		created := maps.Clone(f.written)
		created["metadata"] = map[string]any{"name": "new-nb"}
		answer(201, created)
	case http.MethodPut:
		decode()
		if f.notebook == "conflict" {
			status(http.StatusConflict)
			return
		}
		answer(200, f.written)
	}
}

func saveNotebook() map[string]any {
	nb := notebooksTestResource("nb-1", "Investigation", []string{}, 1)
	spec := nb["spec"].(map[string]any)
	spec["elements"].(map[string]any)["panel-3"] = map[string]any{"kind": "Panel", "spec": map[string]any{"id": 3}}
	layout := spec["layout"].(map[string]any)["spec"].(map[string]any)
	layout["cells"] = append(layout["cells"].([]any), map[string]any{"kind": "NotebookLayoutItem", "spec": map[string]any{
		"element": map[string]any{"kind": "ElementReference", "name": "panel-3"}, "source": "user"}})
	return nb
}

func TestSaveChartNewNotebook(t *testing.T) {
	f := &fakeSaveGrafana{version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"notebookTitle": "Latency"}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))

	result := got.StructuredContent.(SaveChartResult)
	assert.Zero(t, result.Dashboard)
	assert.Equal(t, "new-nb", result.Notebook.UID)
	assert.Equal(t, "Latency", result.Notebook.Title)
	assert.True(t, strings.HasSuffix(result.Notebook.URL, "/notebooks/new-nb?from=now-15m&to=now"), result.Notebook.URL)
	assert.Equal(t, savePanel{ID: 1, Type: "timeseries"}, result.Panel)
	assert.True(t, strings.HasPrefix(saveResultText(got), "Saved timeseries as panel 1 (timeseries) of the notebook new-nb."))

	spec := f.written["spec"].(map[string]any)
	assert.Equal(t, "Latency", spec["title"])
	assert.Equal(t, "now-15m", spec["timeSettings"].(map[string]any)["from"])
	panel := spec["elements"].(map[string]any)["panel-1"].(map[string]any)
	assert.Equal(t, "Panel", panel["kind"])
	viz := panel["spec"].(map[string]any)["vizConfig"].(map[string]any)
	assert.Equal(t, "timeseries", viz["group"])
	query := panel["spec"].(map[string]any)["data"].(map[string]any)["spec"].(map[string]any)["queries"].([]any)[0].(map[string]any)
	dq := query["spec"].(map[string]any)["query"].(map[string]any)
	assert.Equal(t, "prometheus", dq["group"])
	assert.Equal(t, map[string]any{"name": "lgtm-prometheus"}, dq["datasource"])
	cells := spec["layout"].(map[string]any)["spec"].(map[string]any)["cells"].([]any)
	require.Len(t, cells, 1)
	assert.Equal(t, "panel-1", cells[0].(map[string]any)["spec"].(map[string]any)["element"].(map[string]any)["name"])
}

func TestSaveChartExistingNotebook(t *testing.T) {
	f := &fakeSaveGrafana{version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"notebookUid": "nb-1"}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))

	result := got.StructuredContent.(SaveChartResult)
	assert.Equal(t, "nb-1", result.Notebook.UID)
	assert.Equal(t, "Investigation", result.Notebook.Title)
	assert.Equal(t, 4, result.Panel.ID, "the id after the largest panel id")

	meta := f.written["metadata"].(map[string]any)
	assert.Equal(t, "42", meta["resourceVersion"], "the write sends the version it read")
	assert.Equal(t, map[string]any{"team": "sre"}, meta["labels"])
	spec := f.written["spec"].(map[string]any)
	cells := spec["layout"].(map[string]any)["spec"].(map[string]any)["cells"].([]any)
	require.Len(t, cells, 3, "the chart goes after the cells there are")
	assert.Equal(t, "panel-4", cells[2].(map[string]any)["spec"].(map[string]any)["element"].(map[string]any)["name"])
	assert.Contains(t, spec["elements"], "markdown", "the cells there are stay")
}

func TestSaveChartNotebookRefusals(t *testing.T) {
	for _, c := range []struct {
		name, notebook string
		target         map[string]any
		want           string
	}{
		{name: "conflict", notebook: "conflict", target: map[string]any{"notebookUid": "nb-1"}, want: "save-conflict: The notebook changed"},
		{name: "forbidden read", notebook: "forbidden", target: map[string]any{"notebookUid": "nb-1"}, want: "save-forbidden:"},
		{name: "forbidden create", notebook: "forbidden", target: map[string]any{"notebookTitle": "T"}, want: "save-forbidden:"},
		{name: "not found", notebook: "not-found", target: map[string]any{"notebookUid": "nb-1"}, want: "save-not-found: The notebook"},
		{name: "two targets", target: map[string]any{"notebookUid": "nb-1", "title": "T"}, want: "only one target"},
		{name: "folder with notebook", target: map[string]any{"notebookTitle": "T", "folderUid": "f"}, want: "folderUid needs title"},
		{name: "blank title", target: map[string]any{"notebookTitle": " "}, want: "notebookTitle must have"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := callSaveChart(t, &fakeSaveGrafana{version: "12.3.0", notebook: c.notebook}, saveArgs(t, c.target, saveTestChart()))
			require.True(t, got.IsError)
			assert.Contains(t, saveResultText(got), c.want)
		})
	}
}

func TestSaveChartResultJSON(t *testing.T) {
	b, err := json.Marshal(SaveChartResult{Notebook: saveDashboard{UID: "n", Title: "N"}, Dropped: []string{}})
	require.NoError(t, err)
	assert.NotContains(t, string(b), `"dashboard"`, "a notebook save has no dashboard")
	assert.Contains(t, string(b), `"notebook":{"uid":"n","title":"N"}`)
}

func TestSaveChartNotebookListing(t *testing.T) {
	all := []string{"rendering", "dsquery", "notebooks"}
	assert.True(t, notebookSaveListed(Resolve(Policy{Categories: all}).Tools))
	assert.False(t, notebookSaveListed(Resolve(Policy{Categories: all[:2]}).Tools), "no notebooks category, no notebook target")
	assert.False(t, notebookSaveListed(Resolve(Policy{Categories: all, Deny: []string{UpdateNotebook.Tool.Name}}).Tools))
}

func TestSaveAccessNotebook(t *testing.T) {
	for _, c := range []struct {
		actions        []string
		dash, notebook bool
	}{
		{actions: []string{"notebooks:create"}, notebook: true},
		{actions: []string{"notebooks:write", "dashboards:write"}, dash: true, notebook: true},
		{actions: []string{"notebooks:read"}},
	} {
		grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actions := map[string][]string{}
			for _, a := range c.actions {
				actions[a] = []string{"*"}
			}
			_ = json.NewEncoder(w).Encode(actions)
		}))
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
		dash, nb := saveAccess(ctx)
		grafana.Close()
		assert.Equal(t, c.dash, dash, c.actions)
		assert.Equal(t, c.notebook, nb, c.actions)
	}
}

// A save_chart call with a notebook target is refused before any call to Grafana when the server does not list the
// notebook tools, whatever the App was told.
func TestSaveChart_NotebookTargetNeedsNotebookTools(t *testing.T) {
	all := []string{"rendering", "dsquery", "notebooks"}
	for name, p := range map[string]Policy{
		"notebooks disabled":     {Categories: []string{"rendering", "dsquery"}},
		"update_notebook denied": {Categories: all, Deny: []string{UpdateNotebook.Tool.Name}},
		"create_notebook denied": {Categories: all, Deny: []string{CreateNotebook.Tool.Name}},
	} {
		t.Run(name, func(t *testing.T) {
			var save *mcpgrafana.Tool
			for _, tool := range Resolve(p).Tools {
				if tool.Tool.Name == SaveChart.Tool.Name {
					save = &tool
				}
			}
			require.NotNil(t, save, "save_chart is listed for dashboards")
			perms, _ := mcpgrafana.ToolRequiredPermissions(save.Tool)
			assert.NotContains(t, perms, "notebooks:write")

			calls := 0
			grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
			t.Cleanup(grafana.Close)
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
			for _, target := range []map[string]any{{"notebookUid": "nb-1"}, {"notebookTitle": "New"}} {
				got, err := save.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
					Name: save.Tool.Name, Arguments: saveArgs(t, target, saveTestChart()),
				}})
				if err == nil {
					require.True(t, got.IsError)
					assert.Contains(t, saveResultText(got), "does not save to notebooks")
				}
			}
			assert.Zero(t, calls, "a refused notebook target makes no call to Grafana")
		})
	}
}
