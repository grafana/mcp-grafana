package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

const testFilesPrefix = "/apis/provisioning.grafana.app/v0alpha1/namespaces/default/repositories/repo-1/files/"

type gitSyncRequest struct {
	Method string
	Path   string
	Query  map[string]string
	Body   map[string]interface{}
}

// newGitSyncServer serves dashboard discovery, the given dashboards and
// folders by name, and records every files API call and dashboard write.
// extraVersions are added to the served dashboard API versions (e.g. v2beta1).
func newGitSyncServer(t *testing.T, dashboards, folders map[string]map[string]interface{}, extraVersions ...string) (context.Context, *[]gitSyncRequest) {
	t.Helper()
	var calls []gitSyncRequest
	versions := []map[string]interface{}{{"version": "v0alpha1"}, {"version": "v1beta1"}}
	for _, v := range extraVersions {
		versions = append(versions, map[string]interface{}{"version": v})
	}
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case p == "/apis/"+dashboardAPIGroup:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"versions": versions,
			})
		case r.Method == http.MethodGet && p == strings.TrimSuffix(testFilesPrefix, "/files/"):
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"metadata": map[string]interface{}{"name": "repo-1"},
				"spec":     map[string]interface{}{"type": "git", "git": map[string]interface{}{"branch": "main"}},
			})
		case strings.HasPrefix(p, testFilesPrefix):
			call := gitSyncRequest{Method: r.Method, Path: strings.TrimPrefix(p, testFilesPrefix), Query: map[string]string{}}
			for k := range r.URL.Query() {
				call.Query[k] = r.URL.Query().Get(k)
			}
			_ = json.NewDecoder(r.Body).Decode(&call.Body)
			calls = append(calls, call)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"kind": "ResourceWrapper"})
		case r.Method == http.MethodGet && strings.HasPrefix(p, "/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards/"):
			if obj, ok := dashboards[p[strings.LastIndex(p, "/")+1:]]; ok {
				_ = json.NewEncoder(w).Encode(obj)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && strings.HasPrefix(p, "/apis/folder.grafana.app/v1beta1/namespaces/default/folders/"):
			if obj, ok := folders[p[strings.LastIndex(p, "/")+1:]]; ok {
				_ = json.NewEncoder(w).Encode(obj)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			calls = append(calls, gitSyncRequest{Method: r.Method, Path: p})
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(ts.Close)

	k8s := &mcpgrafana.KubernetesClient{BaseURL: ts.URL, HTTPClient: ts.Client()}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})
	return mcpgrafana.WithKubernetesClient(ctx, k8s), &calls
}

func k8sObject(kind, name string, annotations map[string]interface{}, spec map[string]interface{}) map[string]interface{} {
	group := dashboardAPIGroup
	if kind == "Folder" {
		group = folderAPIGroup
	}
	return map[string]interface{}{
		"apiVersion": group + "/v1beta1",
		"kind":       kind,
		"metadata":   map[string]interface{}{"name": name, "annotations": annotations},
		"spec":       spec,
	}
}

func repoManaged(sourcePath string) map[string]interface{} {
	return map[string]interface{}{
		"grafana.app/folder":     "f-synced",
		"grafana.app/managedBy":  "repo",
		"grafana.app/managerId":  "repo-1",
		"grafana.app/sourcePath": sourcePath,
	}
}

func TestUpdateDashboard_PatchOnRepoManagedDashboardCommitsFile(t *testing.T) {
	for _, tc := range []struct{ ref, sentRef string }{
		{"", ""},
		{"mcp/edit", "mcp/edit"},
		{"main", ""}, // the configured branch: an ordinary live commit
	} {
		ref := tc.ref
		t.Run("ref="+ref, func(t *testing.T) {
			ctx, calls := newGitSyncServer(t, map[string]map[string]interface{}{
				"d1": k8sObject("Dashboard", "d1", repoManaged("team/d1.json"), map[string]interface{}{"title": "Old", "id": 7, "version": 3, "panels": []interface{}{}}),
			}, nil)

			res, err := updateDashboard(ctx, UpdateDashboardParams{
				UID:        "d1",
				Operations: []PatchOperation{{Op: "replace", Path: "$.title", Value: "New"}},
				Message:    "rename",
				Ref:        ref,
			})
			require.NoError(t, err)

			require.Len(t, *calls, 1, "only the files API is written to")
			call := (*calls)[0]
			assert.Equal(t, http.MethodPut, call.Method)
			assert.Equal(t, "team/d1.json", call.Path)
			assert.Equal(t, "rename", call.Query["message"])
			assert.Equal(t, tc.sentRef, call.Query["ref"])
			assert.Equal(t, "dashboard.grafana.app/v1beta1", call.Body["apiVersion"])
			assert.Equal(t, map[string]interface{}{"name": "d1"}, call.Body["metadata"])
			spec := call.Body["spec"].(map[string]interface{})
			assert.Equal(t, "New", spec["title"])
			assert.NotContains(t, spec, "id")
			assert.NotContains(t, spec, "version")
			assert.Equal(t, "d1", *res.UID)
			if tc.sentRef != "" {
				assert.Contains(t, *res.Status, "merged")
				assert.Nil(t, res.URL, "a review-branch commit has no live dashboard to link to")
			} else {
				assert.Equal(t, statusSuccess, *res.Status)
			}
		})
	}
}

func TestUpdateDashboard_V2IntoRepoManagedFolder(t *testing.T) {
	folders := map[string]map[string]interface{}{
		"f-synced": k8sObject("Folder", "f-synced", repoManaged("team"), map[string]interface{}{"title": "team"}),
	}
	ctx, calls := newGitSyncServer(t, nil, folders, "v2beta1")

	// A sparse v2 body: no links, tags, variables, or panel transformations.
	_, err := updateDashboardContent(ctx, UpdateDashboardParams{
		Dashboard: map[string]interface{}{
			"title": "V2",
			"elements": map[string]interface{}{
				"p1": map[string]interface{}{"kind": "Panel", "spec": map[string]interface{}{
					"id":    float64(1),
					"title": "Up",
					"data":  map[string]interface{}{"kind": "QueryGroup", "spec": map[string]interface{}{"queries": []interface{}{}}},
				}},
			},
			"layout": map[string]interface{}{"kind": "GridLayout", "spec": map[string]interface{}{"items": []interface{}{}}},
		},
		FolderUID: "f-synced",
	})
	require.NoError(t, err)

	require.Len(t, *calls, 1)
	call := (*calls)[0]
	assert.Equal(t, http.MethodPost, call.Method)
	assert.Equal(t, "dashboard.grafana.app/v2beta1", call.Body["apiVersion"])
	spec := call.Body["spec"].(map[string]interface{})
	for _, k := range []string{"links", "tags", "variables"} {
		assert.Equal(t, []interface{}{}, spec[k], "spec.%s is filled", k)
	}
	panel := spec["elements"].(map[string]interface{})["p1"].(map[string]interface{})["spec"].(map[string]interface{})
	data := panel["data"].(map[string]interface{})["spec"].(map[string]interface{})
	assert.Equal(t, []interface{}{}, data["transformations"], "panel transformations are filled")
}

func TestUpdateDashboard_NewV1IntoRepoFolderRespectsV2Schema(t *testing.T) {
	folders := map[string]map[string]interface{}{
		"f-synced": k8sObject("Folder", "f-synced", repoManaged("team"), map[string]interface{}{"title": "team"}),
	}
	ctx, calls := newGitSyncServer(t, nil, folders, "v2beta1")
	cfg := mcpgrafana.GrafanaConfigFromContext(ctx)
	cfg.DashboardSchema = mcpgrafana.DashboardSchemaV2
	ctx = mcpgrafana.WithGrafanaConfig(ctx, cfg)

	_, err := updateDashboardContent(ctx, UpdateDashboardParams{
		Dashboard: map[string]interface{}{"title": "New", "panels": []interface{}{}},
		FolderUID: "f-synced",
	})
	require.ErrorContains(t, err, "requires new dashboards to use dashboard schema v2")
	assert.Empty(t, *calls, "nothing is committed")
}

func TestSaveDashboardToRepo_AppliedWithErrors(t *testing.T) {
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPartialContent)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"kind": "ResourceWrapper", "errors": []string{"spec.panels: invalid"}})
	}))
	t.Cleanup(ts.Close)
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})

	res, err := saveDashboardToRepo(ctx, http.MethodPut, repoSource{Repo: "repo-1", Path: "team/d1.json"}, "v1beta1", "d1",
		map[string]interface{}{"title": "D1"}, UpdateDashboardParams{})
	require.ErrorContains(t, err, "spec.panels: invalid")
	assert.Contains(t, err.Error(), "was committed")
	assert.Nil(t, res)
}

func TestUpdateDashboard_RefOutsideRepoIsRejected(t *testing.T) {
	unmanaged := map[string]interface{}{"grafana.app/folder": "f-mine"}

	t.Run("patch", func(t *testing.T) {
		ctx, calls := newGitSyncServer(t, map[string]map[string]interface{}{
			"d2": k8sObject("Dashboard", "d2", unmanaged, map[string]interface{}{"title": "Mine", "panels": []interface{}{}}),
		}, nil)
		_, err := updateDashboard(ctx, UpdateDashboardParams{
			UID:        "d2",
			Operations: []PatchOperation{{Op: "replace", Path: "$.title", Value: "New"}},
			Ref:        "mcp/edit",
		})
		require.ErrorContains(t, err, "omit 'ref'")
		assert.Empty(t, *calls, "nothing is written")
	})

	t.Run("full JSON", func(t *testing.T) {
		ctx, calls := newGitSyncServer(t, nil, nil)
		_, err := updateDashboard(ctx, UpdateDashboardParams{
			Dashboard: map[string]interface{}{"uid": "x", "title": "X", "panels": []interface{}{}},
			Ref:       "mcp/edit",
		})
		require.ErrorContains(t, err, "omit 'ref'")
		assert.Empty(t, *calls, "nothing is written")
	})
}

func TestSaveFullJSONToRepoIfManaged_DiscoveryError(t *testing.T) {
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(ts.Close)
	k8s := &mcpgrafana.KubernetesClient{BaseURL: ts.URL, HTTPClient: ts.Client()}
	ctx := mcpgrafana.WithKubernetesClient(mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL}), k8s)

	t.Run("new v1 dashboard without uid keeps the regular save path", func(t *testing.T) {
		res, handled, err := saveFullJSONToRepoIfManaged(ctx, UpdateDashboardParams{
			Dashboard: map[string]interface{}{"title": "New", "panels": []interface{}{}},
		})
		require.NoError(t, err)
		assert.False(t, handled)
		assert.Nil(t, res)
	})

	t.Run("dashboard with uid still fails closed", func(t *testing.T) {
		_, _, err := saveFullJSONToRepoIfManaged(ctx, UpdateDashboardParams{
			Dashboard: map[string]interface{}{"uid": "x", "title": "X", "panels": []interface{}{}},
		})
		require.ErrorContains(t, err, "capability")
	})
}

func TestUpdateDashboard_FullJSONIntoRepoManagedFolder(t *testing.T) {
	folders := map[string]map[string]interface{}{
		"f-synced": k8sObject("Folder", "f-synced", repoManaged("team"), map[string]interface{}{"title": "team"}),
	}
	unmanaged := map[string]interface{}{"grafana.app/folder": "f-mine"}

	t.Run("new dashboard is created as a file in the folder", func(t *testing.T) {
		ctx, calls := newGitSyncServer(t, nil, folders)
		_, err := updateDashboardContent(ctx, UpdateDashboardParams{
			Dashboard: map[string]interface{}{"uid": "new-1", "title": "New", "panels": []interface{}{}},
			FolderUID: "f-synced",
		})
		require.NoError(t, err)
		require.Len(t, *calls, 1)
		assert.Equal(t, http.MethodPost, (*calls)[0].Method)
		assert.Equal(t, "team/new-1.json", (*calls)[0].Path)
		assert.Equal(t, `Create dashboard "New"`, (*calls)[0].Query["message"])
	})

	t.Run("existing unmanaged dashboard is refused with the fix", func(t *testing.T) {
		ctx, calls := newGitSyncServer(t, map[string]map[string]interface{}{
			"mine": k8sObject("Dashboard", "mine", unmanaged, map[string]interface{}{"title": "Mine", "panels": []interface{}{}}),
		}, folders)
		_, err := updateDashboardContent(ctx, UpdateDashboardParams{
			Dashboard: map[string]interface{}{"uid": "mine", "title": "Mine", "panels": []interface{}{}},
			FolderUID: "f-synced",
			Overwrite: true,
		})
		require.ErrorContains(t, err, "Delete the existing dashboard first")
		assert.Empty(t, *calls)
	})

	t.Run("unmanaged folder keeps the regular save path", func(t *testing.T) {
		ctx, _ := newGitSyncServer(t, nil, folders)
		res, handled, err := saveFullJSONToRepoIfManaged(ctx, UpdateDashboardParams{
			Dashboard: map[string]interface{}{"uid": "x", "title": "X", "panels": []interface{}{}},
			FolderUID: "f-mine",
		})
		require.NoError(t, err)
		assert.False(t, handled)
		assert.Nil(t, res)
	})
}
