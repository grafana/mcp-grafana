//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Source tests of save (viz-contract fixtures.21, fixtures.30 to fixtures.32, fixtures.38).

func TestSaveChartTimeRange(t *testing.T) {
	var meta struct{ Now int64 }
	var cases struct {
		Cases []struct {
			Description string
			Args        struct{ From, To json.RawMessage }
			Dashboard   struct{ From, To string }
			URL         struct{ From, To string }
		}
	}
	require.True(t, readFixtureJSON(t, "save-time-range", "meta.json", &meta))
	require.True(t, readFixtureJSON(t, "save-time-range", "time-range.json", &cases))
	for _, c := range cases.Cases {
		t.Run(c.Description, func(t *testing.T) {
			var from, to dsTime
			if c.Args.From != nil {
				require.NoError(t, json.Unmarshal(c.Args.From, &from))
			}
			if c.Args.To != nil {
				require.NoError(t, json.Unmarshal(c.Args.To, &to))
			}
			f, tt, err := resolveDSRange(from, to, time.UnixMilli(meta.Now))
			require.NoError(t, err)
			fromDash, fromURL := saveTimes(from, defaultDSFrom, f)
			toDash, toURL := saveTimes(to, defaultDSTo, tt)
			assert.Equal(t, c.Dashboard.From, fromDash)
			assert.Equal(t, c.Dashboard.To, toDash)
			assert.Equal(t, c.URL.From, fromURL)
			assert.Equal(t, c.URL.To, toURL)
		})
	}
}

func TestSaveChartCoreVersion(t *testing.T) {
	var cases struct {
		Cases []struct {
			Description string
			Version     *string
			Result      string
		}
	}
	require.True(t, readFixtureJSON(t, "core-panel", "core-version.json", &cases))
	for _, c := range cases.Cases {
		t.Run(c.Description, func(t *testing.T) {
			version := ""
			if c.Version != nil {
				version = *c.Version
			}
			err := checkCoreVersion(version)
			switch c.Result {
			case "allowed":
				assert.NoError(t, err)
			case "older":
				require.Error(t, err)
				assert.Contains(t, err.Error(), version)
				assert.Contains(t, err.Error(), coreVersion)
			case "not-known":
				require.Error(t, err)
				assert.Contains(t, err.Error(), "not known")
				assert.Contains(t, err.Error(), coreVersion)
			default:
				t.Fatalf("unknown result %q", c.Result)
			}
		})
	}
}

func TestSaveChartCorePanel(t *testing.T) {
	useFixtureChartOptions(t)
	var cases struct {
		Cases []struct {
			Description string
			Chart       string
			Panel       map[string]any
			Core        map[string]any
			Dropped     []string
		}
	}
	require.True(t, readFixtureJSON(t, "core-panel", "core-panel.json", &cases))
	for _, c := range cases.Cases {
		t.Run(c.Description, func(t *testing.T) {
			chart := QueryDatasourceParams{Type: dsChartType(c.Chart)}
			if title, ok := c.Panel["title"].(string); ok {
				title := dsTitle(title)
				chart.Title = &title
			}
			chart.Options, _ = c.Panel["options"].(map[string]any)
			chart.FieldConfig, _ = c.Panel["fieldConfig"].(map[string]any)
			got, err := coreSavePanel(chart)
			if c.Core == nil {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "no core Grafana panel")
				return
			}
			require.NoError(t, err)
			// The Source adds the data source and the queries of the chart to the saved panel itself.
			delete(c.Core, "datasource")
			delete(c.Core, "targets")
			assert.Equal(t, c.Core, saveRoundTrip(t, got.panel))
			assert.Equal(t, append([]string{}, c.Dropped...), got.dropped)
		})
	}
}

func saveRoundTrip(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(b, &out))
	return out
}

func TestSaveChartAvailable(t *testing.T) {
	var cases struct {
		Cases []struct {
			Description string
			Listed      bool
			Actions     map[string][]string
			Available   bool
		}
	}
	require.True(t, readFixtureJSON(t, "save-actions", "available.json", &cases))
	var args json.RawMessage
	var response struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	require.True(t, readFixtureJSON(t, "epoch-range", "args.json", &args))
	require.True(t, readFixtureJSON(t, "epoch-range", "response.json", &response))
	for _, c := range cases.Cases {
		t.Run(c.Description, func(t *testing.T) {
			grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/access-control/user/permissions" {
					if c.Actions == nil {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					_ = json.NewEncoder(w).Encode(c.Actions)
					return
				}
				w.WriteHeader(response.Status)
				_, _ = w.Write(response.Body)
			}))
			t.Cleanup(grafana.Close)
			ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
			got, err := newQueryDatasource(saveListing{dashboard: c.Listed}).Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
				Name: "query_datasource", Arguments: args,
			}})
			require.NoError(t, err)
			require.False(t, got.IsError)
			assert.Equal(t, dsSave{Available: c.Available, Dashboard: c.Available}, got.StructuredContent.(*QueryDatasourceResult).Save)
		})
	}
}

// fakeSaveGrafana answers a save as Grafana does (fixtures.32). read and write are the answers of grafana.json, and
// read "rows" gives a dashboard of the old rows layout. With v2, the dashboard that exists is stored with the v2
// schema, and the Source reads and writes it with the Kubernetes API. With k8sV1, it is stored with the v1 schema and
// read with the Kubernetes API, as Grafana 12.3 and newer serve it. With schemaV2, the server requires the v2 schema
// for new dashboards (--dashboard-schema). settings, when set, is the answer of the draft mode setting read, and with
// it the Source has a Kubernetes client; when nil, the read is not found, as on a Grafana without the feature. With
// draft, the k8sV1 dashboard is a draft, and with provisioned, a provisioning tool manages it.
type fakeSaveGrafana struct {
	read, write        string
	v2, k8sV1          bool
	draft, provisioned bool
	schemaV2           bool
	version            string
	settings           *lifecycleSettings
	// notebook is the answer of the notebooks API: "" for ok, or forbidden, not-found or conflict.
	notebook string

	mu      sync.Mutex
	written map[string]any
	writes  int
}

const saveTestUID = "save-target"

func (f *fakeSaveGrafana) serve(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		answer := func(status int, body any) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(body)
		}
		k8sStatus := func(code int, reason string) {
			answer(code, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": reason, "code": code})
		}
		decode := func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.writes++
			f.written = map[string]any{}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&f.written))
		}
		path := r.URL.Path
		if f.settings != nil && f.settings.serve(w, r, nil) {
			return
		}
		switch {
		case strings.Contains(path, "/notebooks"):
			f.serveNotebook(w, r, decode, answer)
		case path == "/api/frontend/settings":
			answer(200, map[string]any{"namespace": "default", "buildInfo": map[string]any{"version": f.version}})
		case path == "/api/datasources/uid/lgtm-prometheus":
			answer(200, map[string]any{"uid": "lgtm-prometheus", "type": "prometheus", "name": "Prometheus"})
		case path == "/apis/"+dashboardAPIGroup:
			answer(200, map[string]any{"versions": []map[string]any{{"version": "v1beta1"}, {"version": "v2beta1"}}})
		case strings.HasPrefix(path, "/apis/"+dashboardAPIGroup+"/v1beta1/") && r.Method == http.MethodGet:
			switch f.read {
			case "forbidden":
				k8sStatus(403, "Forbidden")
			case "not-found":
				k8sStatus(404, "NotFound")
			default:
				if f.k8sV1 {
					// The k8s API keeps the uid and the version in the metadata, not in the spec.
					spec := saveV1Dashboard()
					delete(spec, "uid")
					delete(spec, "version")
					metadata := map[string]any{"name": saveTestUID, "generation": 3, "resourceVersion": "17",
						"annotations": map[string]any{annoKeyFolder: "ops", annoKeyMessage: "an earlier save"}}
					if f.draft {
						metadata["labels"] = map[string]any{labelKeyLifecycle: labelLifecycleDraft, "team": "web"}
					}
					if f.provisioned {
						metadata["annotations"].(map[string]any)["grafana.app/managedBy"] = "classic-file-provisioning"
					}
					answer(200, map[string]any{"apiVersion": dashboardAPIGroup + "/v1beta1", "kind": "Dashboard", "metadata": metadata, "spec": spec})
					return
				}
				answer(200, map[string]any{"metadata": map[string]any{"name": saveTestUID}, "spec": map[string]any{"title": "HTTP overview"},
					"status": map[string]any{"conversion": map[string]any{"storedVersion": "v2beta1"}}})
			}
		case strings.HasPrefix(path, "/apis/"+dashboardAPIGroup+"/v1beta1/") && r.Method == http.MethodPost:
			decode()
			switch f.write {
			case "forbidden":
				k8sStatus(403, "Forbidden")
			case "not-found":
				k8sStatus(404, "NotFound")
			default:
				created := maps.Clone(f.written)
				created["metadata"] = map[string]any{"name": "new-draft-uid", "generation": 1}
				answer(201, created)
			}
		case strings.HasPrefix(path, "/apis/"+dashboardAPIGroup+"/v1beta1/") && r.Method == http.MethodPut:
			decode()
			switch f.write {
			case "conflict":
				k8sStatus(409, "Conflict")
			case "forbidden":
				k8sStatus(403, "Forbidden")
			case "not-found":
				k8sStatus(404, "NotFound")
			default:
				answer(200, f.written)
			}
		case strings.HasPrefix(path, "/apis/"+dashboardAPIGroup+"/v2beta1/") && r.Method == http.MethodGet:
			// With k8sV1, the v2 view of a v1 dashboard: a grid layout, which a v1 write does not lose.
			answer(200, saveV2Dashboard())
		case strings.HasPrefix(path, "/apis/"+dashboardAPIGroup+"/v2beta1/") && r.Method == http.MethodPost:
			decode()
			if f.write == "not-found" {
				// Grafana answers a missing folder of a new dashboard with a 404 NotFound of the folder.
				k8sStatus(404, "NotFound")
				return
			}
			created := maps.Clone(f.written)
			created["metadata"] = map[string]any{"name": "new-v2-uid", "generation": 1}
			answer(201, created)
		case strings.HasPrefix(path, "/apis/"+dashboardAPIGroup+"/v2beta1/") && r.Method == http.MethodPut:
			decode()
			switch f.write {
			case "conflict":
				k8sStatus(409, "Conflict")
			case "forbidden":
				k8sStatus(403, "Forbidden")
			case "not-found":
				k8sStatus(404, "NotFound")
			default:
				answer(200, f.written)
			}
		case strings.HasPrefix(path, "/api/dashboards/uid/"):
			switch f.read {
			case "forbidden":
				answer(403, map[string]any{"message": "Access denied"})
			case "not-found":
				answer(404, map[string]any{"message": "Dashboard not found", "status": "not-found"})
			case "rows":
				answer(200, map[string]any{"dashboard": map[string]any{"uid": saveTestUID, "title": "Old", "version": 1, "schemaVersion": 14,
					"rows": []any{map[string]any{"panels": []any{map[string]any{"id": 1, "type": "graph", "span": 12}}}}}, "meta": map[string]any{}})
			default:
				answer(200, map[string]any{"dashboard": saveV1Dashboard(), "meta": map[string]any{"folderUid": "ops"}})
			}
		case path == "/api/dashboards/db" && r.Method == http.MethodPost:
			decode()
			switch f.write {
			case "conflict":
				answer(412, map[string]any{"status": "version-mismatch", "message": "The dashboard has been changed by someone else"})
			case "forbidden":
				answer(403, map[string]any{"message": "Access denied"})
			case "not-found":
				answer(400, map[string]any{"message": "folder not found"})
			default:
				uid := saveTestUID
				if dash, _ := f.written["dashboard"].(map[string]any); dash["uid"] == nil {
					uid = "new-uid"
				}
				answer(200, map[string]any{"id": 1, "uid": uid, "url": "/d/" + uid, "status": "success", "version": 4, "slug": "s"})
			}
		default:
			answer(404, map[string]any{"message": "not found: " + path})
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func saveV1Dashboard() map[string]any {
	return map[string]any{
		"uid": saveTestUID, "title": "HTTP overview", "version": 3,
		"panels": []any{
			map[string]any{"id": 2, "type": "timeseries", "gridPos": map[string]any{"x": 0, "y": 0, "w": 12, "h": 8}},
			map[string]any{"id": 3, "type": "row", "collapsed": true, "gridPos": map[string]any{"x": 0, "y": 8, "w": 24, "h": 1},
				"panels": []any{map[string]any{"id": 6, "type": "stat", "gridPos": map[string]any{"x": 0, "y": 9, "w": 6, "h": 4}}}},
		},
	}
}

func saveV2Dashboard() map[string]any {
	return map[string]any{
		"apiVersion": dashboardAPIGroup + "/v2beta1", "kind": "Dashboard",
		"metadata": map[string]any{"name": saveTestUID, "resourceVersion": "42"},
		"spec": map[string]any{
			"title":    "HTTP overview",
			"elements": map[string]any{"panel-4": map[string]any{"kind": "Panel", "spec": map[string]any{"id": 4, "title": "Up"}}},
			"layout": map[string]any{"kind": "GridLayout", "spec": map[string]any{"items": []any{
				map[string]any{"kind": "GridLayoutItem", "spec": map[string]any{"x": 0, "y": 0, "width": 24, "height": 10,
					"element": map[string]any{"kind": "ElementReference", "name": "panel-4"}}},
			}}},
		},
	}
}

func callSaveChart(t *testing.T, f *fakeSaveGrafana, args json.RawMessage) *mcp.CallToolResult {
	t.Helper()
	isolateFrontendSettings(t)
	server := f.serve(t)
	config := mcpgrafana.GrafanaConfig{URL: server.URL}
	if f.schemaV2 {
		config.DashboardSchema = mcpgrafana.DashboardSchemaV2
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), config)
	ctx = mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, server.URL, "test-api-key", nil))
	if f.v2 || f.k8sV1 || f.schemaV2 || f.settings != nil {
		ctx = mcpgrafana.WithKubernetesClient(ctx, &mcpgrafana.KubernetesClient{BaseURL: server.URL, HTTPClient: server.Client()})
	}
	got, err := SaveChart.Handler(ctx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: SaveChart.Tool.Name, Arguments: args}})
	require.NoError(t, err)
	return got
}

func saveResultText(r *mcp.CallToolResult) string { return r.Content[0].(*mcp.TextContent).Text }

// TestSaveChartErrors runs the sets of fixtures.31, with a v1 and a v2 dashboard when the set reads one.
func TestSaveChartErrors(t *testing.T) {
	useFixtureChartOptions(t)
	for _, dir := range []string{"save-conflict", "save-forbidden", "save-forbidden-read", "save-not-found", "save-not-found-folder", "save-invalid-options"} {
		var args json.RawMessage
		var answers struct{ Read, Write string }
		var want struct {
			IsError bool              `json:"isError"`
			Content []mcp.TextContent `json:"content"`
		}
		require.True(t, readFixtureJSON(t, dir, "save-args.json", &args))
		require.True(t, readFixtureJSON(t, dir, "save-result.json", &want))
		readFixtureJSON(t, dir, "grafana.json", &answers)
		var target struct {
			Chart json.RawMessage `json:"chart"`
		}
		require.NoError(t, json.Unmarshal(args, &target))
		for _, v2 := range []bool{false, true} {
			if v2 && answers.Read == "" {
				continue
			}
			name := dir + "/v1"
			if v2 {
				name = dir + "/v2"
			}
			t.Run(name, func(t *testing.T) {
				f := &fakeSaveGrafana{read: answers.Read, write: answers.Write, v2: v2, version: coreVersion}
				got := callSaveChart(t, f, args)
				require.True(t, got.IsError, saveResultText(got))
				assert.Equal(t, want.Content[0].Text, saveResultText(got))
				if answers.Write == "" {
					assert.Zero(t, f.writes, "the Source makes no write")
				}
			})
		}
	}
}

func saveArgs(t *testing.T, target map[string]any, chart map[string]any) json.RawMessage {
	t.Helper()
	args := map[string]any{"chart": chart}
	maps.Copy(args, target)
	b, err := json.Marshal(args)
	require.NoError(t, err)
	return b
}

func saveTestChart() map[string]any {
	return map[string]any{
		"datasourceUid": "lgtm-prometheus", "type": "timeseries", "title": "HTTP requests", "unit": "reqps",
		"from": "now-15m", "to": "now",
		"queries": []any{map[string]any{"refId": "A", "expr": "sum(rate(http_requests_total[5m]))", "legendFormat": "{{handler}}"}},
	}
}

func TestSaveChartNewDashboard(t *testing.T) {
	f := &fakeSaveGrafana{version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"title": "HTTP   requests", "folderUid": "ops"}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))

	result := got.StructuredContent.(SaveChartResult)
	assert.Equal(t, "new-uid", result.Dashboard.UID)
	assert.Equal(t, "HTTP   requests", result.Dashboard.Title)
	assert.True(t, strings.HasSuffix(result.Dashboard.URL, "/d/new-uid?from=now-15m&to=now"), result.Dashboard.URL)
	assert.Equal(t, savePanel{ID: 1, Type: "timeseries"}, result.Panel)
	assert.Empty(t, result.Dropped)
	assert.Equal(t, "Saved timeseries as panel 1 (timeseries) of the dashboard new-uid.\nTitle: HTTP requests\nURL: "+result.Dashboard.URL, saveResultText(got))

	assert.Equal(t, "ops", f.written["folderUid"])
	assert.NotEqual(t, true, f.written["overwrite"])
	dash := f.written["dashboard"].(map[string]any)
	assert.Equal(t, map[string]any{"from": "now-15m", "to": "now"}, dash["time"])
	panel := dash["panels"].([]any)[0].(map[string]any)
	assert.Equal(t, "timeseries", panel["type"])
	assert.Equal(t, coreVersion, panel["pluginVersion"])
	assert.Equal(t, "HTTP requests", panel["title"])
	// The defaults also have the default of each chart option of the Renderer that has a place (save.3).
	fieldConfig := panel["fieldConfig"].(map[string]any)
	assert.Equal(t, "reqps", fieldConfig["defaults"].(map[string]any)["unit"])
	assert.Equal(t, []any{}, fieldConfig["overrides"])
	assert.Equal(t, map[string]any{"uid": "lgtm-prometheus"}, panel["datasource"])
	target := panel["targets"].([]any)[0].(map[string]any)
	assert.Equal(t, "sum(rate(http_requests_total[5m]))", target["expr"])
	assert.Equal(t, map[string]any{"uid": "lgtm-prometheus"}, target["datasource"])
	assert.NotContains(t, panel, "timeFrom", "a saved panel follows the time range of its dashboard (save.21)")
}

// While the org has draft mode on, a new v1 dashboard is created through the Kubernetes API with the draft label,
// because the legacy save can't set labels.
func TestSaveChartNewDashboardDraftMode(t *testing.T) {
	for name, tc := range map[string]struct {
		target     map[string]any
		folder     any
		permission any
	}{
		"in a folder": {target: map[string]any{"title": "HTTP requests", "folderUid": "ops"}, folder: "ops"},
		"at the root": {target: map[string]any{"title": "HTTP requests"}, permission: "default"},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeSaveGrafana{settings: &draftModeOn, version: "12.3.0"}
			got := callSaveChart(t, f, saveArgs(t, tc.target, saveTestChart()))
			require.False(t, got.IsError, saveResultText(got))
			result := got.StructuredContent.(SaveChartResult)
			assert.Equal(t, "new-draft-uid", result.Dashboard.UID)
			assert.True(t, strings.HasSuffix(result.Dashboard.URL, "/d/new-draft-uid?from=now-15m&to=now"), result.Dashboard.URL)
			assert.Equal(t, 1, f.writes, "one write, through the Kubernetes API only")
			require.Contains(t, f.written, "metadata", "the write went through the Kubernetes API")

			metadata := f.written["metadata"].(map[string]any)
			assert.Equal(t, map[string]any{labelKeyLifecycle: labelLifecycleDraft}, metadata["labels"])
			assert.Equal(t, "d", metadata["generateName"], "Grafana names the dashboard, as the legacy save picks a uid")
			assert.NotContains(t, metadata, "name")
			annotations := metadata["annotations"].(map[string]any)
			assert.Equal(t, tc.folder, annotations[annoKeyFolder])
			assert.Equal(t, tc.permission, annotations[annoKeyGrantPermissions])
			assert.Equal(t, saveMessage, annotations[annoKeyMessage])
			spec := f.written["spec"].(map[string]any)
			assert.Equal(t, "HTTP requests", spec["title"])
			assert.Equal(t, map[string]any{"from": "now-15m", "to": "now"}, spec["time"])
			require.Len(t, spec["panels"].([]any), 1)
		})
	}
}

// A draft created in a missing folder is the save-not-found refusal of the folder, as a legacy create is.
func TestSaveChartNewDashboardDraftModeRefusals(t *testing.T) {
	for write, want := range map[string]string{
		"not-found": errSaveNotFound("folder").Error(),
		"forbidden": errSaveForbidden.Error(),
	} {
		t.Run(write, func(t *testing.T) {
			f := &fakeSaveGrafana{settings: &draftModeOn, write: write, version: "12.3.0"}
			got := callSaveChart(t, f, saveArgs(t, map[string]any{"title": "HTTP requests", "folderUid": "gone"}, saveTestChart()))
			require.True(t, got.IsError)
			assert.Equal(t, want, saveResultText(got))
			assert.Contains(t, f.written, "metadata", "the refused write went through the Kubernetes API")
		})
	}
}

// With draft mode off or not served, a new dashboard is published through the legacy save, even with a Kubernetes
// client.
func TestSaveChartNewDashboardNoDraftMode(t *testing.T) {
	for name, settings := range map[string]lifecycleSettings{"off": draftModeOff, "not served": draftModeAbsent} {
		t.Run(name, func(t *testing.T) {
			f := &fakeSaveGrafana{settings: &settings, version: "12.3.0"}
			got := callSaveChart(t, f, saveArgs(t, map[string]any{"title": "HTTP requests"}, saveTestChart()))
			require.False(t, got.IsError, saveResultText(got))
			assert.Equal(t, "new-uid", got.StructuredContent.(SaveChartResult).Dashboard.UID)
			assert.Contains(t, f.written, "dashboard", "the write is a legacy save command")
			assert.NotContains(t, f.written, "metadata")
		})
	}
}

func TestSaveChartExistingV1Dashboard(t *testing.T) {
	f := &fakeSaveGrafana{read: "ok", write: "ok", version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))
	result := got.StructuredContent.(SaveChartResult)
	assert.Equal(t, saveDashboard{UID: saveTestUID, Title: "HTTP overview", URL: result.Dashboard.URL}, result.Dashboard)
	assert.Equal(t, 7, result.Panel.ID, "the id after the largest id, also in a collapsed row")

	assert.NotEqual(t, true, f.written["overwrite"], "a save never writes with overwrite (save.37)")
	assert.Equal(t, "ops", f.written["folderUid"], "the dashboard stays in its folder")
	dash := f.written["dashboard"].(map[string]any)
	assert.EqualValues(t, 3, dash["version"], "the write has the version of the read")
	assert.Nil(t, dash["time"], "a save does not change the time range of the dashboard (save.22)")
	panels := dash["panels"].([]any)
	require.Len(t, panels, 3, "a save only adds (save.36)")
	added := panels[2].(map[string]any)
	assert.EqualValues(t, 7, added["id"])
	assert.Equal(t, map[string]any{"x": 0.0, "y": 13.0, "w": 12.0, "h": 8.0}, added["gridPos"])
}

// A dashboard stored as v1 and read with the Kubernetes API keeps its uid and version in the metadata. The write still
// names the dashboard, so Grafana does not create a second one.
func TestSaveChartExistingV1DashboardViaK8s(t *testing.T) {
	f := &fakeSaveGrafana{read: "ok", write: "ok", k8sV1: true, version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))
	assert.Equal(t, saveTestUID, got.StructuredContent.(SaveChartResult).Dashboard.UID)
	dash := f.written["dashboard"].(map[string]any)
	assert.Equal(t, saveTestUID, dash["uid"])
	assert.EqualValues(t, 3, dash["version"], "the write has the version of the read")
	assert.NotEqual(t, true, f.written["overwrite"])
	assert.Len(t, dash["panels"].([]any), 3)
}

// A v1 draft is written back through the Kubernetes API from its stored object, so it stays a draft in its folder.
// The legacy save would drop the label and publish it.
func TestSaveChartExistingV1Draft(t *testing.T) {
	f := &fakeSaveGrafana{read: "ok", write: "ok", k8sV1: true, draft: true, version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))
	result := got.StructuredContent.(SaveChartResult)
	assert.Equal(t, saveTestUID, result.Dashboard.UID)
	assert.Equal(t, "HTTP overview", result.Dashboard.Title)
	assert.Equal(t, 7, result.Panel.ID)
	assert.Equal(t, 1, f.writes, "one write, through the Kubernetes API only")
	require.Contains(t, f.written, "metadata", "the write went through the Kubernetes API")

	metadata := f.written["metadata"].(map[string]any)
	assert.Equal(t, saveTestUID, metadata["name"])
	assert.Equal(t, "17", metadata["resourceVersion"], "the write has the resourceVersion of the read (save.37)")
	assert.Equal(t, map[string]any{labelKeyLifecycle: labelLifecycleDraft, "team": "web"}, metadata["labels"])
	annotations := metadata["annotations"].(map[string]any)
	assert.Equal(t, "ops", annotations[annoKeyFolder], "the dashboard stays in its folder")
	assert.Equal(t, saveMessage, annotations[annoKeyMessage])
	spec := f.written["spec"].(map[string]any)
	assert.Equal(t, saveTestUID, spec["uid"])
	panels := spec["panels"].([]any)
	require.Len(t, panels, 3, "a save only adds (save.36)")
	assert.EqualValues(t, 7, panels[2].(map[string]any)["id"])
}

// A refusal of the Kubernetes API is the tool error of states.json that a legacy refusal is.
func TestSaveChartExistingV1DraftRefusals(t *testing.T) {
	for write, want := range map[string]string{
		"conflict":  errSaveConflict.Error(),
		"forbidden": errSaveForbidden.Error(),
		"not-found": errSaveNotFound("dashboard").Error(),
	} {
		t.Run(write, func(t *testing.T) {
			f := &fakeSaveGrafana{read: "ok", write: write, k8sV1: true, draft: true, version: "12.3.0"}
			got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
			require.True(t, got.IsError)
			assert.Equal(t, want, saveResultText(got))
			assert.Contains(t, f.written, "metadata", "the refused write went through the Kubernetes API")
		})
	}
}

// The legacy save refuses a provisioned dashboard and the Kubernetes API doesn't, so a provisioned draft is refused
// before any write.
func TestSaveChartProvisionedV1Draft(t *testing.T) {
	f := &fakeSaveGrafana{read: "ok", write: "ok", k8sV1: true, draft: true, provisioned: true, version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
	require.True(t, got.IsError)
	assert.Contains(t, saveResultText(got), "Cannot save provisioned dashboard")
	assert.Zero(t, f.writes)
}

// A published dashboard stays published: with draft mode on, it is still written with the legacy save.
func TestSaveChartExistingV1PublishedDraftMode(t *testing.T) {
	f := &fakeSaveGrafana{read: "ok", write: "ok", k8sV1: true, settings: &draftModeOn, version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))
	assert.Contains(t, f.written, "dashboard", "the write is a legacy save command")
	assert.NotContains(t, f.written, "metadata")
	assert.Equal(t, "ops", f.written["folderUid"])
	assert.NotEqual(t, true, f.written["overwrite"])
}

func TestSaveChartLegacyRows(t *testing.T) {
	f := &fakeSaveGrafana{read: "rows", write: "ok", version: "12.3.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
	require.True(t, got.IsError)
	assert.Contains(t, saveResultText(got), "old rows layout")
	assert.Zero(t, f.writes)
}

// A v2 create into a missing folder is the save-not-found refusal of the folder, as a v1 create is.
func TestSaveChartNewDashboardSchemaV2MissingFolder(t *testing.T) {
	f := &fakeSaveGrafana{schemaV2: true, write: "not-found", version: "13.0.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"title": "HTTP requests", "folderUid": "gone"}, saveTestChart()))
	require.True(t, got.IsError)
	assert.Equal(t, errSaveNotFound("folder").Error(), saveResultText(got))
}

// With --dashboard-schema v2, a new dashboard has the v2 schema, as update_dashboard requires.
func TestSaveChartNewDashboardSchemaV2(t *testing.T) {
	f := &fakeSaveGrafana{schemaV2: true, version: "13.0.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"title": "HTTP requests", "folderUid": "ops"}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))
	result := got.StructuredContent.(SaveChartResult)
	assert.Equal(t, "new-v2-uid", result.Dashboard.UID)
	assert.Equal(t, savePanel{ID: 1, Type: "timeseries"}, result.Panel)

	assert.Equal(t, "ops", f.written["metadata"].(map[string]any)["annotations"].(map[string]any)[annoKeyFolder])
	spec := f.written["spec"].(map[string]any)
	assert.NotContains(t, spec, "panels")
	assert.Equal(t, map[string]any{"from": "now-15m", "to": "now"}, spec["timeSettings"])
	panel := spec["elements"].(map[string]any)["panel-1"].(map[string]any)["spec"].(map[string]any)
	assert.Equal(t, "timeseries", panel["vizConfig"].(map[string]any)["group"])
	item := spec["layout"].(map[string]any)["spec"].(map[string]any)["items"].([]any)[0].(map[string]any)["spec"].(map[string]any)
	assert.Equal(t, "panel-1", item["element"].(map[string]any)["name"])
}

func TestSaveChartExistingV2Dashboard(t *testing.T) {
	f := &fakeSaveGrafana{read: "ok", write: "ok", v2: true, version: "13.0.0"}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"dashboardUid": saveTestUID}, saveTestChart()))
	require.False(t, got.IsError, saveResultText(got))
	result := got.StructuredContent.(SaveChartResult)
	assert.Equal(t, savePanel{ID: 5, Type: "timeseries"}, result.Panel)
	assert.Equal(t, "HTTP overview", result.Dashboard.Title)

	assert.Equal(t, "42", f.written["metadata"].(map[string]any)["resourceVersion"], "the write has the resourceVersion of the read")
	spec := f.written["spec"].(map[string]any)
	elements := spec["elements"].(map[string]any)
	require.Len(t, elements, 2)
	panel := elements["panel-5"].(map[string]any)["spec"].(map[string]any)
	viz := panel["vizConfig"].(map[string]any)
	assert.Equal(t, "timeseries", viz["group"])
	assert.Equal(t, coreVersion, viz["version"])
	query := panel["data"].(map[string]any)["spec"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"].(map[string]any)
	assert.Equal(t, "A", query["refId"])
	inner := query["query"].(map[string]any)
	assert.Equal(t, "prometheus", inner["group"])
	assert.Equal(t, map[string]any{"name": "lgtm-prometheus"}, inner["datasource"])
	items := spec["layout"].(map[string]any)["spec"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)
	item := items[1].(map[string]any)["spec"].(map[string]any)
	assert.EqualValues(t, 10, item["y"])
	assert.Equal(t, "panel-5", item["element"].(map[string]any)["name"])
}

func TestSaveChartRefusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		target  map[string]any
		chart   func(map[string]any)
		want    string
	}{
		{name: "older Grafana", version: "11.4.0", target: map[string]any{"title": "T"}, want: "version 11.4.0"},
		{name: "unknown version", version: "", target: map[string]any{"title": "T"}, want: "not known"},
		{name: "no core panel", version: "12.3.0", target: map[string]any{"title": "T"}, chart: func(c map[string]any) { c["type"] = "boxplot" }, want: "boxplot has no core Grafana panel"},
		{name: "no core panel, before the options (save.60)", version: "12.3.0", target: map[string]any{"title": "T"}, chart: func(c map[string]any) {
			c["type"], c["options"] = "sankey", map[string]any{"notAnOption": 1}
		}, want: "sankey has no core Grafana panel"},
		{name: "two targets", version: "12.3.0", target: map[string]any{"title": "T", "dashboardUid": "x"}, want: "only one target"},
		{name: "no target", version: "12.3.0", target: map[string]any{}, want: "give dashboardUid"},
		{name: "folder of a dashboard that exists", version: "12.3.0", target: map[string]any{"dashboardUid": "x", "folderUid": "f"}, want: "folderUid needs title"},
		{name: "no data source", version: "12.3.0", target: map[string]any{"title": "T"}, chart: func(c map[string]any) { delete(c, "datasourceUid") }, want: "chart: datasourceUid is required"},
		{name: "unknown type", version: "12.3.0", target: map[string]any{"title": "T"}, chart: func(c map[string]any) { c["type"] = "nope" }, want: "chart: type must be one of"},
		{name: "no type", version: "12.3.0", target: map[string]any{"title": "T"}, chart: func(c map[string]any) { delete(c, "type") }, want: "type is required"},
		{name: "empty preset", version: "12.3.0", target: map[string]any{"title": "T"}, chart: func(c map[string]any) { c["preset"] = "" }, want: "preset must be a non-empty string"},
		{name: "unknown key", version: "12.3.0", target: map[string]any{"title": "T"}, chart: func(c map[string]any) { c["panel"] = map[string]any{} }, want: "unknown field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chart := saveTestChart()
			if tc.chart != nil {
				tc.chart(chart)
			}
			f := &fakeSaveGrafana{version: tc.version}
			got := callSaveChart(t, f, saveArgs(t, tc.target, chart))
			require.True(t, got.IsError)
			assert.Contains(t, saveResultText(got), tc.want)
			assert.False(t, strings.HasPrefix(saveResultText(got), "save-"), "a refusal has no code of states.json (save.41)")
			assert.NotContains(t, saveResultText(got), "chart: chart:")
			assert.Zero(t, f.writes)
		})
	}
}

// A user with many dashboard or folder permissions gets a permissions answer longer than a query result.
func TestSaveChartAvailableLongPermissions(t *testing.T) {
	scopes := make([]string, 60_000)
	for i := range scopes {
		scopes[i] = fmt.Sprintf("dashboards:uid:dashboard-%06d", i)
	}
	actions := map[string][]string{"dashboards:read": scopes, "dashboards:write": scopes}
	grafana := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(actions)
	}))
	t.Cleanup(grafana.Close)
	body, err := json.Marshal(actions)
	require.NoError(t, err)
	require.Greater(t, len(body), maxDSResultBytes)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: grafana.URL})
	dash, _ := saveAccess(ctx)
	assert.True(t, dash)
}

func TestSaveChartListing(t *testing.T) {
	listed := func(p Policy) (bool, bool) {
		sel := Resolve(p)
		save := false
		for _, tool := range sel.Tools {
			save = save || tool.Tool.Name == SaveChart.Tool.Name
		}
		return save, sel.vizRenderer
	}
	all := []string{"rendering", "dsquery"}
	save, renderer := listed(Policy{Categories: all})
	assert.True(t, save)
	assert.True(t, renderer)
	save, _ = listed(Policy{Categories: all, ReadOnly: true, Allow: []string{QueryDatasource.Tool.Name}})
	assert.False(t, save, "--disable-write removes save_chart (save.26)")
	save, _ = listed(Policy{Categories: []string{"dsquery"}})
	assert.False(t, save, "no render_grafana_app, no save_chart")
	save, _ = listed(Policy{Categories: all, Deny: []string{SaveChart.Tool.Name}})
	assert.False(t, save)
}

// A new v2 dashboard, or a draft, is created through the Kubernetes API, so on-behalf-of tokens need its create action.
func TestSaveChart_DeclaresDashboardPermissions(t *testing.T) {
	perms, ok := mcpgrafana.ToolRequiredPermissions(SaveChart.Tool)
	require.True(t, ok)
	assert.Subset(t, perms, []string{
		"dashboards:read", "dashboards:write", "dashboards:create",
		"dashboard.grafana.app/dashboards:get", "dashboard.grafana.app/dashboards:update",
		"dashboard.grafana.app/dashboards:create",
	})
}

// A notebook save reads, writes or creates a notebook, so on-behalf-of tokens need those actions too.
func TestSaveChart_DeclaresNotebookPermissions(t *testing.T) {
	perms, ok := mcpgrafana.ToolRequiredPermissions(SaveChart.Tool)
	require.True(t, ok)
	assert.Subset(t, perms, []string{
		"notebooks:read", "notebooks:write", "notebooks:create",
		"dashboard.grafana.app/notebooks:get", "dashboard.grafana.app/notebooks:update",
		"dashboard.grafana.app/notebooks:create",
	})
}

// The saved core panel carries the resolved values, not a reference to the renderer preset (save.83).
func TestSaveChartPreset(t *testing.T) {
	useFixtureChartOptions(t)
	chart := saveTestChart()
	chart["preset"] = "connected"
	chart["options"] = map[string]any{"lineWidth": 2}
	chart["fieldConfig"] = map[string]any{"defaults": map[string]any{"custom": map[string]any{"spanNulls": false}}}
	f := &fakeSaveGrafana{version: coreVersion}
	got := callSaveChart(t, f, saveArgs(t, map[string]any{"title": "T"}, chart))
	require.False(t, got.IsError, saveResultText(got))
	dash := f.written["dashboard"].(map[string]any)
	panel := dash["panels"].([]any)[0].(map[string]any)
	assert.NotContains(t, panel, "preset")
	defaults := panel["fieldConfig"].(map[string]any)["defaults"].(map[string]any)
	assert.EqualValues(t, 0, defaults["decimals"])
	custom := defaults["custom"].(map[string]any)
	assert.EqualValues(t, 2, custom["lineWidth"])
	assert.Equal(t, false, custom["spanNulls"])
	assert.Equal(t, []string{"options.animation.enabled"}, got.StructuredContent.(SaveChartResult).Dropped)
}
