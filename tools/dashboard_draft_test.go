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
