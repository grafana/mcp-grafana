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

const lifecycleSettingsPath = "/apis/dashboardlifecycle.grafana.app/v0alpha1/namespaces/default/lifecyclesettings/default"

// lifecycleSettings is how a fake Grafana answers the draft mode setting read.
type lifecycleSettings struct {
	status int    // HTTP status; 0 means 200
	body   string // response body for a 200
}

var (
	draftModeOn  = lifecycleSettings{body: `{"spec":{"draftMode":true}}`}
	draftModeOff = lifecycleSettings{body: `{"spec":{"draftMode":false}}`}
	// draftModeAbsent is OSS, or a Grafana without the feature.
	draftModeAbsent = lifecycleSettings{status: http.StatusNotFound}
)

// serve answers r if it is the setting read, counting it in reads, and
// reports whether it did.
func (s lifecycleSettings) serve(w http.ResponseWriter, r *http.Request, reads *int) bool {
	if r.URL.Path != lifecycleSettingsPath {
		return false
	}
	if reads != nil {
		*reads++
	}
	if s.status != 0 && s.status != http.StatusOK {
		w.WriteHeader(s.status)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(s.body))
	return true
}

// k8sTestCtx gives a context with a Kubernetes client for ts, in namespace "default".
func k8sTestCtx(ts *httptest.Server) context.Context {
	k8s := &mcpgrafana.KubernetesClient{BaseURL: ts.URL, HTTPClient: ts.Client()}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})
	return mcpgrafana.WithKubernetesClient(ctx, k8s)
}

func TestDraftModeEnabled(t *testing.T) {
	tests := map[string]struct {
		settings lifecycleSettings
		want     bool
	}{
		"on":               {draftModeOn, true},
		"off":              {draftModeOff, false},
		"not served":       {draftModeAbsent, false},
		"server error":     {lifecycleSettings{status: http.StatusInternalServerError}, false},
		"forbidden":        {lifecycleSettings{status: http.StatusForbidden}, false},
		"no spec":          {lifecycleSettings{body: `{}`}, false},
		"draftMode string": {lifecycleSettings{body: `{"spec":{"draftMode":"true"}}`}, false},
		"not json":         {lifecycleSettings{body: `nope`}, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
				if !tc.settings.serve(w, r, nil) {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusTeapot)
				}
			}))
			defer ts.Close()

			assert.Equal(t, tc.want, draftModeEnabled(k8sTestCtx(ts)))
		})
	}
}

func TestDraftModeEnabled_NoKubernetesClient(t *testing.T) {
	assert.False(t, draftModeEnabled(context.Background()))
}

// TestDraftModeEnabled_ReadsEveryTime guards against caching the setting: an
// org admin can switch draft mode while the client lives on.
func TestDraftModeEnabled_ReadsEveryTime(t *testing.T) {
	settings := draftModeOff
	reads := 0
	ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		settings.serve(w, r, &reads)
	}))
	defer ts.Close()
	ctx := k8sTestCtx(ts)

	assert.False(t, draftModeEnabled(ctx))
	settings = draftModeOn
	assert.True(t, draftModeEnabled(ctx))
	assert.Equal(t, 2, reads)
}

// v2CreateServer fakes a Grafana that serves v2beta1 and has no dashboard
// "u1", recording the metadata of the dashboard it is asked to create.
func v2CreateServer(t *testing.T, settings lifecycleSettings, created *map[string]interface{}) *httptest.Server {
	return httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
		if serveDashboardDiscovery(w, r, "v1beta1", "v2beta1") || settings.serve(w, r, nil) {
			return
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/v2beta1/namespaces/default/dashboards") {
			var body map[string]interface{}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			*created = safeObject(body, "metadata")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
}

func TestCreateOrUpdateDashboardV2_DraftLabelOnCreate(t *testing.T) {
	tests := map[string]struct {
		settings  lifecycleSettings
		wantDraft bool
	}{
		"draft mode on":      {draftModeOn, true},
		"draft mode off":     {draftModeOff, false},
		"draft mode absent":  {draftModeAbsent, false},
		"setting read fails": {lifecycleSettings{status: http.StatusInternalServerError}, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var created map[string]interface{}
			ts := v2CreateServer(t, tc.settings, &created)
			defer ts.Close()

			_, err := createOrUpdateDashboardV2(k8sTestCtx(ts), UpdateDashboardParams{
				Dashboard: map[string]interface{}{"uid": "u1", "title": "t", "elements": map[string]interface{}{}},
			})
			require.NoError(t, err)
			require.NotNil(t, created, "the dashboard should be created")
			if tc.wantDraft {
				assert.Equal(t, map[string]interface{}{labelKeyLifecycle: labelLifecycleDraft}, created["labels"])
			} else {
				assert.NotContains(t, created, "labels", "a published dashboard carries no labels")
			}
		})
	}
}

// TestCreateOrUpdateDashboardV2_GrantsPermissionsAtRoot checks that a v2
// dashboard created at the root asks for default permissions, so the Editor
// that creates it can open it. One created in a folder inherits the folder's.
func TestCreateOrUpdateDashboardV2_GrantsPermissionsAtRoot(t *testing.T) {
	tests := map[string]struct {
		folderUID string
		want      map[string]interface{}
	}{
		"root":   {"", map[string]interface{}{annoKeyGrantPermissions: "default"}},
		"folder": {"f1", map[string]interface{}{annoKeyFolder: "f1"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var created map[string]interface{}
			ts := v2CreateServer(t, draftModeOff, &created)
			defer ts.Close()

			_, err := createOrUpdateDashboardV2(k8sTestCtx(ts), UpdateDashboardParams{
				Dashboard: map[string]interface{}{"uid": "u1", "title": "t", "elements": map[string]interface{}{}},
				FolderUID: tc.folderUID,
			})
			require.NoError(t, err)
			require.NotNil(t, created, "the dashboard should be created")
			assert.Equal(t, tc.want, created["annotations"])
		})
	}
}

// TestCreateOrUpdateDashboardV2_UpdateKeepsLabels checks that replacing a v2
// dashboard sends its stored labels back, so a draft stays a draft and a
// published dashboard stays published, and that it doesn't read the setting.
func TestCreateOrUpdateDashboardV2_UpdateKeepsLabels(t *testing.T) {
	for name, stored := range map[string]map[string]interface{}{
		"draft":     {labelKeyLifecycle: labelLifecycleDraft},
		"published": nil,
	} {
		t.Run(name, func(t *testing.T) {
			metadata := map[string]interface{}{"name": "u1", "resourceVersion": "3"}
			if stored != nil {
				metadata["labels"] = stored
			}
			var put map[string]interface{}
			reads := 0
			ts := httptest.NewServer(withFrontendSettings("default", func(w http.ResponseWriter, r *http.Request) {
				if serveDashboardDiscovery(w, r, "v1beta1", "v2beta1") || draftModeOn.serve(w, r, &reads) {
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/v1beta1/"):
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"apiVersion": "dashboard.grafana.app/v1beta1",
						"metadata":   metadata,
						"spec":       map[string]interface{}{"title": "old"},
						"status":     map[string]interface{}{"conversion": map[string]interface{}{"storedVersion": "v2beta1"}},
					})
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/v2beta1/"):
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"apiVersion": "dashboard.grafana.app/v2beta1",
						"metadata":   metadata,
						"spec":       map[string]interface{}{"title": "old", "elements": map[string]interface{}{}},
					})
				case r.Method == http.MethodPut:
					require.NoError(t, json.NewDecoder(r.Body).Decode(&put))
					_ = json.NewEncoder(w).Encode(put)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer ts.Close()

			_, err := createOrUpdateDashboardV2(k8sTestCtx(ts), UpdateDashboardParams{
				Dashboard: map[string]interface{}{"uid": "u1", "title": "new", "elements": map[string]interface{}{}},
				Overwrite: true,
			})
			require.NoError(t, err)
			require.NotNil(t, put, "the dashboard should be updated")
			if stored != nil {
				assert.Equal(t, stored, safeObject(put, "metadata")["labels"])
			} else {
				assert.NotContains(t, safeObject(put, "metadata"), "labels")
			}
			assert.Zero(t, reads, "an update must not read the draft mode setting")
		})
	}
}

// v1Grafana fakes a Grafana that serves dashboards only at v1beta1, holding
// at most one dashboard. It records every write, legacy or Kubernetes.
type v1Grafana struct {
	t        *testing.T
	settings lifecycleSettings
	stored   map[string]interface{} // the stored object, or nil for none
	reads    int                    // draft mode setting reads

	legacySaves []map[string]interface{} // POST /api/dashboards/db bodies
	k8sWrites   []k8sWrite
}

type k8sWrite struct {
	method string
	path   string
	query  string
	body   map[string]interface{}
}

func (g *v1Grafana) handler(w http.ResponseWriter, r *http.Request) {
	if serveDashboardDiscovery(w, r, "v1beta1") || g.settings.serve(w, r, &g.reads) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	const collection = "/apis/dashboard.grafana.app/v1beta1/namespaces/default/dashboards"
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/dashboards/db":
		var cmd map[string]interface{}
		require.NoError(g.t, json.NewDecoder(r.Body).Decode(&cmd))
		g.legacySaves = append(g.legacySaves, cmd)
		_, _ = w.Write([]byte(`{"uid":"legacy","status":"success","version":1}`))
	case r.Method == http.MethodGet && g.stored != nil && r.URL.Path == collection+"/"+k8sNestedString(g.stored, "metadata", "name"):
		_ = json.NewEncoder(w).Encode(g.stored)
	case r.Method == http.MethodPost && r.URL.Path == collection,
		r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, collection+"/"):
		var body map[string]interface{}
		require.NoError(g.t, json.NewDecoder(r.Body).Decode(&body))
		g.k8sWrites = append(g.k8sWrites, k8sWrite{r.Method, r.URL.Path, r.URL.RawQuery, body})
		if k8sNestedString(body, "metadata", "name") == "" {
			safeObject(body, "metadata")["name"] = "generated"
		}
		_ = json.NewEncoder(w).Encode(body)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// start serves g and gives a context with both API clients for it.
func (g *v1Grafana) start(t *testing.T) context.Context {
	g.t = t
	ts := httptest.NewServer(withFrontendSettings("default", g.handler))
	t.Cleanup(ts.Close)
	ctx := k8sTestCtx(ts)
	return mcpgrafana.WithGrafanaClient(ctx, mcpgrafana.NewGrafanaClient(ctx, ts.URL, "test-api-key", nil))
}

// storedV1 builds a stored v1 dashboard object named u1 at generation 4.
func storedV1(labels map[string]interface{}) map[string]interface{} {
	metadata := map[string]interface{}{
		"name":            "u1",
		"resourceVersion": "17",
		"generation":      float64(4),
		"annotations": map[string]interface{}{
			annoKeyFolder:  "f1",
			annoKeyMessage: "an earlier save",
		},
	}
	if labels != nil {
		metadata["labels"] = labels
	}
	return map[string]interface{}{
		"apiVersion": "dashboard.grafana.app/v1beta1",
		"kind":       "Dashboard",
		"metadata":   metadata,
		"spec":       map[string]interface{}{"title": "old", "panels": []interface{}{}, "schemaVersion": float64(41)},
	}
}

var draftLabels = map[string]interface{}{labelKeyLifecycle: labelLifecycleDraft}

func TestSaveV1_CreateWhileDraftModeOn(t *testing.T) {
	for name, body := range map[string]map[string]interface{}{
		"with uid":    {"uid": "u1", "id": float64(9), "title": "New", "panels": []interface{}{}},
		"without uid": {"title": "New", "panels": []interface{}{}},
	} {
		t.Run(name, func(t *testing.T) {
			g := &v1Grafana{settings: draftModeOn}
			ctx := g.start(t)

			res, err := updateDashboardContent(ctx, UpdateDashboardParams{Dashboard: body, Message: "first"})
			require.NoError(t, err)

			assert.Empty(t, g.legacySaves, "the legacy save can't create a draft")
			require.Len(t, g.k8sWrites, 1)
			write := g.k8sWrites[0]
			assert.Equal(t, http.MethodPost, write.method)
			assert.Equal(t, "fieldValidation=Ignore", write.query)
			metadata := safeObject(write.body, "metadata")
			assert.Equal(t, draftLabels, metadata["labels"])
			assert.Equal(t, map[string]interface{}{
				annoKeyMessage:          "first",
				annoKeyGrantPermissions: "default",
			}, metadata["annotations"])
			assert.NotContains(t, safeObject(write.body, "spec"), "id")
			if uid, _ := body["uid"].(string); uid != "" {
				assert.Equal(t, uid, metadata["name"])
				assert.Equal(t, uid, *res.UID)
			} else {
				assert.Equal(t, "d", metadata["generateName"])
				assert.Equal(t, "generated", *res.UID)
			}
			assert.Equal(t, "New", *res.Title)
		})
	}
}

func TestSaveV1_CreateInFolderGetsNoGrant(t *testing.T) {
	g := &v1Grafana{settings: draftModeOn}
	ctx := g.start(t)

	_, err := updateDashboardContent(ctx, UpdateDashboardParams{
		Dashboard: map[string]interface{}{"uid": "u1", "title": "New", "panels": []interface{}{}},
		FolderUID: "f2",
	})
	require.NoError(t, err)
	require.Len(t, g.k8sWrites, 1)
	assert.Equal(t, map[string]interface{}{annoKeyFolder: "f2"},
		safeObject(g.k8sWrites[0].body, "metadata")["annotations"],
		"a nested dashboard inherits its folder's permissions, as in the legacy save")
}

// TestSaveV1_LegacyWhenNoDraftIsInvolved pins the unchanged behaviour: the
// legacy save is used whenever it can't publish a draft.
func TestSaveV1_LegacyWhenNoDraftIsInvolved(t *testing.T) {
	tests := map[string]struct {
		settings  lifecycleSettings
		stored    map[string]interface{}
		body      map[string]interface{}
		wantReads int
	}{
		"create, draft mode off":    {draftModeOff, nil, map[string]interface{}{"uid": "u1", "title": "t"}, 1},
		"create, draft mode absent": {draftModeAbsent, nil, map[string]interface{}{"title": "t"}, 1},
		"create, setting read fails": {
			lifecycleSettings{status: http.StatusInternalServerError}, nil, map[string]interface{}{"title": "t"}, 1,
		},
		"update a published dashboard, draft mode on": {
			draftModeOn, storedV1(nil), map[string]interface{}{"uid": "u1", "title": "t", "version": float64(4)}, 0,
		},
		"id without uid, draft mode off": {draftModeOff, nil, map[string]interface{}{"id": float64(9), "title": "t"}, 1},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			g := &v1Grafana{settings: tc.settings, stored: tc.stored}
			ctx := g.start(t)

			_, err := updateDashboardContent(ctx, UpdateDashboardParams{Dashboard: tc.body})
			require.NoError(t, err)
			assert.Len(t, g.legacySaves, 1)
			assert.Empty(t, g.k8sWrites)
			assert.Equal(t, tc.wantReads, g.reads)
		})
	}
}

// TestSaveV1_ReplaceDraft checks that a full-JSON save of a stored draft keeps
// it a draft whatever the setting says, and doesn't read the setting. With no
// folderUid the draft stays in its folder.
func TestSaveV1_ReplaceDraft(t *testing.T) {
	for name, settings := range map[string]lifecycleSettings{
		"draft mode on":      draftModeOn,
		"draft mode off":     draftModeOff,
		"setting read fails": {status: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			g := &v1Grafana{settings: settings, stored: storedV1(draftLabels)}
			ctx := g.start(t)

			res, err := updateDashboardContent(ctx, UpdateDashboardParams{
				Dashboard: map[string]interface{}{"uid": "u1", "title": "New", "panels": []interface{}{}, "version": float64(4)},
			})
			require.NoError(t, err)

			assert.Empty(t, g.legacySaves, "the legacy save would publish the draft")
			assert.Zero(t, g.reads, "an update must not read the draft mode setting")
			require.Len(t, g.k8sWrites, 1)
			write := g.k8sWrites[0]
			assert.Equal(t, http.MethodPut, write.method)
			assert.True(t, strings.HasSuffix(write.path, "/dashboards/u1"))
			assert.Equal(t, "fieldValidation=Ignore", write.query)
			metadata := safeObject(write.body, "metadata")
			assert.Equal(t, draftLabels, metadata["labels"])
			assert.Equal(t, "17", metadata["resourceVersion"])
			assert.Equal(t, map[string]interface{}{annoKeyFolder: "f1"}, metadata["annotations"],
				"no folderUid keeps the draft in its folder, and the earlier message is dropped")
			assert.Equal(t, "New", safeObject(write.body, "spec")["title"])
			assert.Equal(t, "u1", *res.UID)
		})
	}
}

func TestSaveV1_ReplaceDraftVersionCheck(t *testing.T) {
	tests := map[string]struct {
		version   interface{}
		overwrite bool
		wantErr   bool
	}{
		"current version":          {float64(4), false, false},
		"stale version":            {float64(3), false, true},
		"no version":               {nil, false, true},
		"stale version, overwrite": {float64(3), true, false},
		"no version, overwrite":    {nil, true, false},
		"fractional version":       {4.5, false, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			g := &v1Grafana{settings: draftModeOn, stored: storedV1(draftLabels)}
			ctx := g.start(t)
			body := map[string]interface{}{"uid": "u1", "title": "New", "panels": []interface{}{}}
			if tc.version != nil {
				body["version"] = tc.version
			}

			_, err := updateDashboardContent(ctx, UpdateDashboardParams{Dashboard: body, Overwrite: tc.overwrite})
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "changed since it was read")
				assert.Empty(t, g.k8sWrites)
			} else {
				require.NoError(t, err)
				assert.Len(t, g.k8sWrites, 1)
			}
			assert.Empty(t, g.legacySaves)
		})
	}
}

func TestSaveV1_MoveAndMessageOnDraft(t *testing.T) {
	g := &v1Grafana{settings: draftModeOn, stored: storedV1(draftLabels)}
	ctx := g.start(t)

	_, err := updateDashboardContent(ctx, UpdateDashboardParams{
		Dashboard: map[string]interface{}{"uid": "u1", "title": "New", "panels": []interface{}{}},
		FolderUID: "f2",
		Message:   "moved",
		Overwrite: true,
	})
	require.NoError(t, err)
	require.Len(t, g.k8sWrites, 1)
	assert.Equal(t, map[string]interface{}{annoKeyFolder: "f2", annoKeyMessage: "moved"},
		safeObject(g.k8sWrites[0].body, "metadata")["annotations"])
}

// TestSaveV1_NoFolderKeepsFolder checks that a full-JSON save with no folderUid
// keeps a dashboard in its folder, draft or not, as with patches.
func TestSaveV1_NoFolderKeepsFolder(t *testing.T) {
	body := func() map[string]interface{} {
		return map[string]interface{}{"uid": "u1", "title": "New", "panels": []interface{}{}}
	}

	t.Run("published dashboard", func(t *testing.T) {
		g := &v1Grafana{settings: draftModeOn, stored: storedV1(nil)}
		ctx := g.start(t)

		_, err := updateDashboardContent(ctx, UpdateDashboardParams{Dashboard: body(), Overwrite: true})
		require.NoError(t, err)
		require.Len(t, g.legacySaves, 1)
		assert.Equal(t, "f1", g.legacySaves[0]["folderUid"], "no folderUid keeps the dashboard in its folder")
	})

	t.Run("draft", func(t *testing.T) {
		g := &v1Grafana{settings: draftModeOn, stored: storedV1(draftLabels)}
		ctx := g.start(t)

		res, err := updateDashboardContent(ctx, UpdateDashboardParams{Dashboard: body(), Overwrite: true})
		require.NoError(t, err)
		require.Len(t, g.k8sWrites, 1)
		annotations, _ := safeObject(g.k8sWrites[0].body, "metadata")["annotations"].(map[string]interface{})
		assert.Equal(t, "f1", annotations[annoKeyFolder])
		assert.Equal(t, "f1", res.FolderUID)
	})

	t.Run("Grafana without the Kubernetes dashboard API", func(t *testing.T) {
		var saved map[string]interface{}
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/dashboards/uid/u1":
				_, _ = w.Write([]byte(`{"dashboard":{"uid":"u1","title":"old"},"meta":{"folderUid":"f1"}}`))
			case r.Method == http.MethodPost && r.URL.Path == "/api/dashboards/db":
				require.NoError(t, json.NewDecoder(r.Body).Decode(&saved))
				_, _ = w.Write([]byte(`{"uid":"u1","status":"success","version":2}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer ts.Close()
		ctx := mcpgrafana.WithGrafanaClient(context.Background(), mcpgrafana.NewGrafanaClient(context.Background(), ts.URL, "test-api-key", nil))

		_, err := updateDashboardContent(ctx, UpdateDashboardParams{Dashboard: body(), Overwrite: true})
		require.NoError(t, err)
		assert.Equal(t, "f1", saved["folderUid"])
	})
}

func TestSaveV1_IDWithoutUIDRefusedWhileDraftModeOn(t *testing.T) {
	g := &v1Grafana{settings: draftModeOn}
	ctx := g.start(t)

	_, err := updateDashboardContent(ctx, UpdateDashboardParams{
		Dashboard: map[string]interface{}{"id": float64(9), "title": "t"},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uid")
	assert.Empty(t, g.legacySaves)
	assert.Empty(t, g.k8sWrites)
}

func TestPatchV1(t *testing.T) {
	ops := []PatchOperation{{Op: "replace", Path: "$.title", Value: "Patched"}}

	t.Run("draft is saved through the Kubernetes API", func(t *testing.T) {
		g := &v1Grafana{settings: draftModeOff, stored: storedV1(draftLabels)}
		ctx := g.start(t)

		res, err := updateDashboardContent(ctx, UpdateDashboardParams{UID: "u1", Operations: ops, Message: "patched"})
		require.NoError(t, err)

		assert.Empty(t, g.legacySaves, "the legacy save would publish the draft")
		assert.Zero(t, g.reads)
		require.Len(t, g.k8sWrites, 1)
		write := g.k8sWrites[0]
		assert.Equal(t, http.MethodPut, write.method)
		assert.Equal(t, "fieldValidation=Ignore", write.query)
		metadata := safeObject(write.body, "metadata")
		assert.Equal(t, draftLabels, metadata["labels"])
		assert.Equal(t, "17", metadata["resourceVersion"])
		assert.Equal(t, map[string]interface{}{annoKeyFolder: "f1", annoKeyMessage: "patched"}, metadata["annotations"])
		spec := safeObject(write.body, "spec")
		assert.Equal(t, "Patched", spec["title"])
		assert.Equal(t, float64(41), spec["schemaVersion"], "the rest of the stored spec is kept")
		assert.Equal(t, "u1", *res.UID)
	})

	t.Run("published dashboard uses the legacy save", func(t *testing.T) {
		g := &v1Grafana{settings: draftModeOn, stored: storedV1(nil)}
		ctx := g.start(t)

		_, err := updateDashboardContent(ctx, UpdateDashboardParams{UID: "u1", Operations: ops})
		require.NoError(t, err)
		require.Len(t, g.legacySaves, 1)
		assert.Equal(t, "Patched", safeObject(g.legacySaves[0], "dashboard")["title"])
		assert.Empty(t, g.k8sWrites)
		assert.Zero(t, g.reads)
	})
}

func TestSaveV1_ProvisionedDraftRefused(t *testing.T) {
	stored := storedV1(draftLabels)
	safeObject(safeObject(stored, "metadata"), "annotations")["grafana.app/managedBy"] = "classic-file-provisioning"
	ops := []PatchOperation{{Op: "replace", Path: "$.title", Value: "x"}}
	for name, args := range map[string]UpdateDashboardParams{
		"full JSON": {Dashboard: map[string]interface{}{"uid": "u1", "title": "x", "panels": []interface{}{}}, Overwrite: true},
		"patch":     {UID: "u1", Operations: ops},
	} {
		t.Run(name, func(t *testing.T) {
			g := &v1Grafana{settings: draftModeOn, stored: stored}
			ctx := g.start(t)

			_, err := updateDashboardContent(ctx, args)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "Cannot save provisioned dashboard")
			assert.Empty(t, g.k8sWrites)
			assert.Empty(t, g.legacySaves)
		})
	}
}
