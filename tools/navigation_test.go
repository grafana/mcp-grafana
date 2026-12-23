package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

// Helper function to create string pointers
func stringPtr(s string) *string {
	return &s
}

func newShortenTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return ts
}

func newShortenTestContext(apiURL, publicURL, apiKey string) context.Context {
	cfg := mcpgrafana.GrafanaConfig{URL: apiURL, APIKey: apiKey}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), cfg)
	if publicURL == "" {
		return ctx
	}
	return mcpgrafana.WithGrafanaClient(ctx, &mcpgrafana.GrafanaClient{PublicURL: publicURL})
}

func TestGenerateDeeplink(t *testing.T) {
	grafanaCfg := mcpgrafana.GrafanaConfig{
		URL: "http://localhost:3000",
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

	t.Run("Dashboard deeplink", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/abc123", result)
	})

	t.Run("Panel deeplink", func(t *testing.T) {
		panelID := 5
		params := GenerateDeeplinkParams{
			ResourceType: "panel",
			DashboardUID: stringPtr("dash-123"),
			PanelID:      &panelID,
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/dash-123?viewPanel=5", result)
	})

	t.Run("Explore deeplink basic", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType:  "explore",
			DatasourceUID: stringPtr("prometheus-uid"),
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Contains(t, result, "http://localhost:3000/explore?")
		assert.Contains(t, result, "schemaVersion=1")
		assert.Contains(t, result, "panes=")
		assert.Contains(t, result, "prometheus-uid")
	})

	t.Run("Explore deeplink with time range inside the pane", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType:  "explore",
			DatasourceUID: stringPtr("prometheus-uid"),
			TimeRange: &TimeRange{
				From: "now-1h",
				To:   "now",
			},
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)

		u, err := url.Parse(result)
		require.NoError(t, err)

		panesRaw := u.Query().Get("panes")
		require.NotEmpty(t, panesRaw)
		assert.Equal(t, "1", u.Query().Get("schemaVersion"))
		assert.Empty(t, u.Query().Get("left"), "the pre-10.2 left param must not be emitted")

		// Range must be inside the pane, not as top-level URL params.
		var panes map[string]map[string]any
		require.NoError(t, json.Unmarshal([]byte(panesRaw), &panes))
		require.Len(t, panes, 1)
		pane := panes["a"]
		require.NotNil(t, pane)
		assert.Equal(t, "prometheus-uid", pane["datasource"])
		assert.Equal(t, map[string]any{"from": "now-1h", "to": "now"}, pane["range"])
		assert.Empty(t, u.Query().Get("from"), "from should not be a top-level URL param for explore")
		assert.Empty(t, u.Query().Get("to"), "to should not be a top-level URL param for explore")

		// There must be exactly one `panes` param.
		assert.Len(t, u.Query()["panes"], 1)
	})

	t.Run("Explore deeplink with queries", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType:  "explore",
			DatasourceUID: stringPtr("prometheus-uid"),
			Queries: []map[string]interface{}{
				{"refId": "A", "expr": "up"},
			},
			TimeRange: &TimeRange{From: "now-1h", To: "now"},
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)

		u, err := url.Parse(result)
		require.NoError(t, err)

		var panes map[string]map[string]any
		require.NoError(t, json.Unmarshal([]byte(u.Query().Get("panes")), &panes))
		queries, ok := panes["a"]["queries"].([]any)
		require.True(t, ok)
		require.Len(t, queries, 1)
		q := queries[0].(map[string]any)
		assert.Equal(t, "A", q["refId"])
		assert.Equal(t, "up", q["expr"])
		// A query with no explicit datasource inherits the pane's uid, which
		// the pane query format expects.
		assert.Equal(t, map[string]any{"uid": "prometheus-uid"}, q["datasource"])
	})

	t.Run("Explore deeplink preserves a datasource-specific query model", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType:  "explore",
			DatasourceUID: stringPtr("gcp-uid"),
			Queries: []map[string]interface{}{
				{
					"refId":      "A",
					"queryType":  "promQL",
					"datasource": map[string]string{"type": "stackdriver", "uid": "gcp-uid"},
				},
			},
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		u, err := url.Parse(result)
		require.NoError(t, err)

		var panes map[string]map[string]any
		require.NoError(t, json.Unmarshal([]byte(u.Query().Get("panes")), &panes))
		q := panes["a"]["queries"].([]any)[0].(map[string]any)
		assert.Equal(t, "promQL", q["queryType"], "queryType must survive into the URL")
		assert.Equal(t, map[string]any{"type": "stackdriver", "uid": "gcp-uid"}, q["datasource"],
			"a caller-supplied datasource, including its plugin type, must be preserved")
	})

	t.Run("Explore deeplink replaces a null or empty query datasource", func(t *testing.T) {
		for name, ds := range map[string]interface{}{"null": nil, "empty": ""} {
			t.Run(name, func(t *testing.T) {
				params := GenerateDeeplinkParams{
					ResourceType:  "explore",
					DatasourceUID: stringPtr("prometheus-uid"),
					Queries: []map[string]interface{}{
						{"refId": "A", "datasource": ds},
					},
				}

				result, err := generateDeeplink(ctx, params)
				require.NoError(t, err)
				u, err := url.Parse(result)
				require.NoError(t, err)

				var panes map[string]map[string]any
				require.NoError(t, json.Unmarshal([]byte(u.Query().Get("panes")), &panes))
				q := panes["a"]["queries"].([]any)[0].(map[string]any)
				assert.Equal(t, map[string]any{"uid": "prometheus-uid"}, q["datasource"],
					"a null or empty datasource must be replaced, not propagated: Grafana would "+
						"resolve it to the default datasource and show the wrong data")
			})
		}
	})

	t.Run("With time range on dashboard", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
			TimeRange: &TimeRange{
				From: "now-1h",
				To:   "now",
			},
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Contains(t, result, "http://localhost:3000/d/abc123")
		assert.Contains(t, result, "from=now-1h")
		assert.Contains(t, result, "to=now")
	})

	t.Run("With additional query params", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
			QueryParams: map[string]StringOrSlice{
				"var-datasource": {"prometheus"},
				"refresh":        {"30s"},
			},
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Contains(t, result, "http://localhost:3000/d/abc123")
		assert.Contains(t, result, "var-datasource=prometheus")
		assert.Contains(t, result, "refresh=30s")
	})

	t.Run("Query params accept a string or an array per key", func(t *testing.T) {
		var params GenerateDeeplinkParams
		require.NoError(t, json.Unmarshal([]byte(`{
			"resourceType": "dashboard",
			"dashboardUid": "abc123",
			"queryParams": {"var-instance": ["server1", "server2"], "refresh": "30s", "var-unset": []}
		}`), &params))

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/abc123?refresh=30s&var-instance=server1&var-instance=server2", result)
	})

	t.Run("Query params with only empty arrays add nothing", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
			QueryParams:  map[string]StringOrSlice{"var-unset": {}},
		}

		result, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/abc123", result)
	})

	t.Run("Uses public URL from GrafanaClient when available", func(t *testing.T) {
		// Set up context with both config URL and a GrafanaClient with a public URL
		cfg := mcpgrafana.GrafanaConfig{
			URL: "http://internal-grafana:3000",
		}
		ctxWithPublicURL := mcpgrafana.WithGrafanaConfig(context.Background(), cfg)
		ctxWithPublicURL = mcpgrafana.WithGrafanaClient(ctxWithPublicURL, &mcpgrafana.GrafanaClient{
			PublicURL: "https://grafana.example.com",
		})

		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
		}

		result, err := generateDeeplink(ctxWithPublicURL, params)
		require.NoError(t, err)
		assert.Equal(t, "https://grafana.example.com/d/abc123", result)
	})

	t.Run("Trailing slash on base URL does not produce double slash", func(t *testing.T) {
		// Embedders (e.g. the hosted Cloud MCP server) set PublicURL directly
		// from a stack URL that may end in "/".
		withPublic := mcpgrafana.WithGrafanaClient(
			mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: "http://internal:3000"}),
			&mcpgrafana.GrafanaClient{PublicURL: "https://example.grafana.net/"},
		)
		withConfig := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: "https://example.grafana.net/"})

		for name, ctx := range map[string]context.Context{"public URL": withPublic, "config URL": withConfig} {
			t.Run(name, func(t *testing.T) {
				panelID := 1
				result, err := generateDeeplink(ctx, GenerateDeeplinkParams{
					ResourceType: "panel",
					DashboardUID: stringPtr("abc123"),
					PanelID:      &panelID,
				})
				require.NoError(t, err)
				assert.Equal(t, "https://example.grafana.net/d/abc123?viewPanel=1", result)

				result, err = generateDeeplink(ctx, GenerateDeeplinkParams{
					ResourceType:  "explore",
					DatasourceUID: stringPtr("ds1"),
				})
				require.NoError(t, err)
				assert.True(t, strings.HasPrefix(result, "https://example.grafana.net/explore?"), result)
			})
		}
	})

	t.Run("Falls back to config URL when public URL is empty", func(t *testing.T) {
		cfg := mcpgrafana.GrafanaConfig{
			URL: "http://localhost:3000",
		}
		ctxWithEmptyPublicURL := mcpgrafana.WithGrafanaConfig(context.Background(), cfg)
		ctxWithEmptyPublicURL = mcpgrafana.WithGrafanaClient(ctxWithEmptyPublicURL, &mcpgrafana.GrafanaClient{
			PublicURL: "",
		})

		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
		}

		result, err := generateDeeplink(ctxWithEmptyPublicURL, params)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/abc123", result)
	})

	t.Run("Falls back to config URL when no GrafanaClient in context", func(t *testing.T) {
		cfg := mcpgrafana.GrafanaConfig{
			URL: "http://localhost:3000",
		}
		ctxNoClient := mcpgrafana.WithGrafanaConfig(context.Background(), cfg)

		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
		}

		result, err := generateDeeplink(ctxNoClient, params)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/abc123", result)
	})

	t.Run("Error cases", func(t *testing.T) {
		emptyGrafanaCfg := mcpgrafana.GrafanaConfig{
			URL: "",
		}
		emptyCtx := mcpgrafana.WithGrafanaConfig(context.Background(), emptyGrafanaCfg)
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
		}
		_, err := generateDeeplink(emptyCtx, params)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "grafana url not configured")

		params.ResourceType = "unsupported"
		_, err = generateDeeplink(ctx, params)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported resource type")

		// Test missing dashboardUid for dashboard
		params = GenerateDeeplinkParams{
			ResourceType: "dashboard",
		}
		_, err = generateDeeplink(ctx, params)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "either dashboardUid or provisioningPreview must be set")

		// Test missing dashboardUid for panel
		params = GenerateDeeplinkParams{
			ResourceType: "panel",
		}
		_, err = generateDeeplink(ctx, params)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "either dashboardUid or provisioningPreview must be set")

		// Test missing panelId for panel
		params = GenerateDeeplinkParams{
			ResourceType: "panel",
			DashboardUID: stringPtr("dash-123"),
		}
		_, err = generateDeeplink(ctx, params)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "panelId is required")

		// Test missing datasourceUid for explore
		params = GenerateDeeplinkParams{
			ResourceType: "explore",
		}
		_, err = generateDeeplink(ctx, params)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "datasourceUid is required")
	})

	t.Run("Provisioning preview dashboard deeplink", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			ProvisioningPreview: &DeeplinkProvisioningPreview{
				Repo: "git-global",
				Path: "otel-migration/compare.json",
				Ref:  "madaraszg/otel-migration-dashboard",
			},
		}

		deeplink, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/dashboard/provisioning/git-global/preview/otel-migration/compare.json?ref=madaraszg%2Fotel-migration-dashboard", deeplink)
	})

	t.Run("Provisioning preview panel deeplink", func(t *testing.T) {
		panelID := 5
		params := GenerateDeeplinkParams{
			ResourceType: "panel",
			ProvisioningPreview: &DeeplinkProvisioningPreview{
				Repo: "git-global",
				Path: "otel-migration/compare.json",
				Ref:  "feature-branch",
			},
			PanelID: &panelID,
		}

		deeplink, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		assert.Contains(t, deeplink, "/dashboard/provisioning/git-global/preview/otel-migration/compare.json")
		assert.Contains(t, deeplink, "ref=feature-branch")
		assert.Contains(t, deeplink, "viewPanel=5")
	})

	t.Run("Provisioning preview with pull request URL", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			ProvisioningPreview: &DeeplinkProvisioningPreview{
				Repo:           "git-global",
				Path:           "folder/dash.json",
				Ref:            "pr-branch",
				PullRequestURL: "https://github.com/example/repo/pull/42",
			},
		}

		deeplink, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		u, err := url.Parse(deeplink)
		require.NoError(t, err)
		assert.Equal(t, "/dashboard/provisioning/git-global/preview/folder/dash.json", u.Path)
		assert.Equal(t, "pr-branch", u.Query().Get("ref"))
		assert.Equal(t, "https://github.com/example/repo/pull/42", u.Query().Get("pull_request_url"))
	})

	t.Run("Provisioning preview escapes spaces in path", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			ProvisioningPreview: &DeeplinkProvisioningPreview{
				Repo: "git-global",
				Path: "folder name/dash file.json",
			},
		}

		deeplink, err := generateDeeplink(ctx, params)
		require.NoError(t, err)
		// Spaces are percent-encoded but the structural / separators are preserved.
		assert.Contains(t, deeplink, "/dashboard/provisioning/git-global/preview/folder%20name/dash%20file.json")
	})

	t.Run("Dashboard requires uid or provisioning preview", func(t *testing.T) {
		params := GenerateDeeplinkParams{ResourceType: "dashboard"}
		_, err := generateDeeplink(ctx, params)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "either dashboardUid or provisioningPreview must be set")
	})

	t.Run("Dashboard rejects empty dashboardUid", func(t *testing.T) {
		params := GenerateDeeplinkParams{ResourceType: "dashboard", DashboardUID: stringPtr("")}
		_, err := generateDeeplink(ctx, params)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "either dashboardUid or provisioningPreview must be set")
	})

	t.Run("Dashboard rejects both uid and provisioning preview", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
			ProvisioningPreview: &DeeplinkProvisioningPreview{
				Repo: "git-global",
				Path: "x.json",
			},
		}
		_, err := generateDeeplink(ctx, params)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mutually exclusive")
	})

	t.Run("Provisioning preview rejects traversal segments", func(t *testing.T) {
		cases := []struct {
			name string
			repo string
			path string
			want string
		}{
			{"repo with slash", "a/b", "x.json", "must not contain path separators"},
			{"repo is ..", "..", "x.json", "must not be a relative-directory reference"},
			{"path with ..", "ok", "a/../b.json", "must not contain relative-directory segments"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := generateDeeplink(ctx, GenerateDeeplinkParams{
					ResourceType:        "dashboard",
					ProvisioningPreview: &DeeplinkProvisioningPreview{Repo: tc.repo, Path: tc.path},
				})
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.want)
			})
		}
	})

	t.Run("Provisioning preview requires repo and path", func(t *testing.T) {
		params := GenerateDeeplinkParams{
			ResourceType:        "dashboard",
			ProvisioningPreview: &DeeplinkProvisioningPreview{Repo: "git-global"},
		}
		_, err := generateDeeplink(ctx, params)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "path is required")
	})
}

func TestShortenURL(t *testing.T) {
	const longDashboardURL = "https://grafana.example.com/d/test"

	t.Run("Success", func(t *testing.T) {
		var capturedPath string
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/api/short-urls", r.URL.Path)
			require.Equal(t, "application/json", r.Header.Get("Content-Type"))

			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			capturedPath = body["path"]

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"abc123","url":"https://grafana.example.com/goto/abc123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "https://grafana.example.com", "")

		result, err := shortenURL(ctx, "https://grafana.example.com/explore?left=%7B%22datasource%22%3A%22abc%22%7D")
		require.NoError(t, err)
		assert.Equal(t, "https://grafana.example.com/goto/abc123", result)
		assert.Equal(t, "explore?left=%7B%22datasource%22%3A%22abc%22%7D", capturedPath)
	})

	t.Run("Includes auth headers", func(t *testing.T) {
		var capturedAuth string
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"abc123","url":"https://grafana.example.com/goto/abc123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "", "glsa_test_token")

		_, err := shortenURL(ctx, longDashboardURL)
		require.NoError(t, err)
		assert.Equal(t, "Bearer glsa_test_token", capturedAuth)
	})

	t.Run("Rejects invalid URL", func(t *testing.T) {
		ctx := newShortenTestContext("http://localhost:3000", "", "")
		_, err := shortenURL(ctx, "http://%zz")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid url")
	})

	t.Run("No grafana URL configured", func(t *testing.T) {
		ctx := newShortenTestContext("", "", "")
		_, err := shortenURL(ctx, longDashboardURL)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "grafana url not configured")
	})

	t.Run("Relative short URL response", func(t *testing.T) {
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"abc123","url":"/goto/abc123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "", "")

		result, err := shortenURL(ctx, longDashboardURL)
		require.NoError(t, err)
		assert.Equal(t, ts.URL+"/goto/abc123", result)
	})

	t.Run("Uses API URL for shorten request and Public URL for relative return", func(t *testing.T) {
		var requestHost string
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestHost = r.Host
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"abc123","url":"/goto/abc123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "https://grafana.public.example.com", "")

		result, err := shortenURL(ctx, "https://grafana.public.example.com/d/test")
		require.NoError(t, err)
		assert.Contains(t, requestHost, "127.0.0.1")
		assert.Equal(t, "https://grafana.public.example.com/goto/abc123", result)
	})

	t.Run("Rebases absolute short URL response to Public URL host", func(t *testing.T) {
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"abc123","url":"http://internal-grafana:3000/goto/abc123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "https://grafana.public.example.com", "")

		result, err := shortenURL(ctx, "https://grafana.public.example.com/d/test")
		require.NoError(t, err)
		assert.Equal(t, "https://grafana.public.example.com/goto/abc123", result)
	})

	t.Run("Non-2xx response returns error", func(t *testing.T) {
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"boom"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "", "")

		_, err := shortenURL(ctx, longDashboardURL)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "create short url failed with status 500")
	})

	t.Run("Missing url field in response returns error", func(t *testing.T) {
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"abc123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "", "")

		_, err := shortenURL(ctx, longDashboardURL)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing url field")
	})

	t.Run("Strips sub-path prefix so /goto does not double it", func(t *testing.T) {
		var capturedPath string
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			capturedPath = body["path"]

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"sub123","url":"https://grafana.example.com/grafana/goto/sub123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "https://grafana.example.com/grafana", "")

		result, err := shortenURL(ctx, "https://grafana.example.com/grafana/d/dash1?from=now-3h&to=now")
		require.NoError(t, err)
		assert.Equal(t, "d/dash1?from=now-3h&to=now", capturedPath)
		assert.Equal(t, "https://grafana.example.com/grafana/goto/sub123", result)
	})
}

func TestGenerateDeeplink_Shorten(t *testing.T) {
	t.Run("Returns shortened URL when shortening succeeds", func(t *testing.T) {
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/api/short-urls", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"uid":"abc123","url":"https://grafana.example.com/goto/abc123"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "https://grafana.example.com", "")

		result, err := generateDeeplink(ctx, GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
			Shorten:      true,
		})
		require.NoError(t, err)
		assert.Equal(t, "https://grafana.example.com/goto/abc123", result)
	})

	t.Run("Returns error with long URL when shortening fails", func(t *testing.T) {
		ts := newShortenTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"forbidden"}`))
		}))

		ctx := newShortenTestContext(ts.URL, "https://grafana.example.com", "")

		result, err := generateDeeplink(ctx, GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
			Shorten:      true,
		})
		require.Error(t, err)
		assert.Empty(t, result)
		assert.Contains(t, err.Error(), "failed to shorten deeplink")
		assert.Contains(t, err.Error(), "https://grafana.example.com/d/abc123")
		assert.Contains(t, err.Error(), "status 403")
	})

	t.Run("Read-only mode ignores shorten and returns long URL", func(t *testing.T) {
		ctx := newShortenTestContext("http://localhost:3000", "", "")

		result, err := generateDeeplinkReadOnly(ctx, GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("abc123"),
			Shorten:      true,
		})
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/abc123", result)
	})
}

// TestGenerateDeeplink_RejectsMalformedBaseURL_ClientWithEmptyPublicURL
// exercises the fall-through path where a GrafanaClient is attached but its
// PublicURL is empty (/api/frontend/settings returned an empty or malformed
// appUrl). generateDeeplink then reads config.URL, which may itself be
// malformed. Without this guard, the malformed URL flows into the returned
// deeplink (e.g. "http://%gg/d/abc123") with no error signal. Post-fix:
// ValidateGrafanaURL catches the malformed baseURL and returns a structured
// error wrapping ErrInvalidGrafanaURL.
func TestGenerateDeeplink_RejectsMalformedBaseURL_ClientWithEmptyPublicURL(t *testing.T) {
	grafanaCfg := mcpgrafana.GrafanaConfig{
		URL: "http://%gg",
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

	// Zero-value GrafanaClient: generateDeeplink only reads gc.PublicURL
	// (empty), which is the code path we want to exercise. The test does
	// not invoke any method on the client, so a zero value is equivalent to
	// a real client whose fetchPublicURL call returned empty.
	ctx = mcpgrafana.WithGrafanaClient(ctx, &mcpgrafana.GrafanaClient{})

	params := GenerateDeeplinkParams{
		ResourceType: "dashboard",
		DashboardUID: stringPtr("abc123"),
	}

	_, err := generateDeeplink(ctx, params)
	require.Error(t, err)
	assert.True(t, errors.Is(err, mcpgrafana.ErrInvalidGrafanaURL),
		"expected error to wrap ErrInvalidGrafanaURL, got: %v", err)
	assert.Contains(t, err.Error(), "invalid",
		"error message must include 'invalid' for operator/LLM readability; got %q", err.Error())
}

// TestGenerateDeeplink_RejectsMalformedBaseURL_NoClient covers the same bug
// class but without any GrafanaClient attached to the context. Proves the
// ValidateGrafanaURL guard fires on config.URL alone.
func TestGenerateDeeplink_RejectsMalformedBaseURL_NoClient(t *testing.T) {
	grafanaCfg := mcpgrafana.GrafanaConfig{
		URL: "http://%gg",
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

	params := GenerateDeeplinkParams{
		ResourceType: "dashboard",
		DashboardUID: stringPtr("abc123"),
	}

	_, err := generateDeeplink(ctx, params)
	require.Error(t, err)
	assert.True(t, errors.Is(err, mcpgrafana.ErrInvalidGrafanaURL),
		"expected error to wrap ErrInvalidGrafanaURL, got: %v", err)
	assert.Contains(t, err.Error(), "invalid",
		"error message must include 'invalid' for operator/LLM readability; got %q", err.Error())
}

func TestToGrafanaTimeParam(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
		end      bool
	}{
		{"relative now-1h", "now-1h", "now-1h", false},
		{"relative now", "now", "now", false},
		{"epoch milliseconds", "1777380300000", "1777380300000", false},
		{"epoch nanoseconds start rounds down", "1777380300123456789", "1777380300123", false},
		{"epoch nanoseconds end rounds up", "1777380300123456789", "1777380300124", true},
		{"epoch nanoseconds end on a whole millisecond", "1777380300123000000", "1777380300123", true},
		{"epoch nanoseconds before 1970", "-100000000000000000", "-100000000000", false},
		{"below nanosecond cutoff stays milliseconds", "99999999999999999", "99999999999999999", true},
		{"ISO 8601 UTC", "2026-04-28T12:45:00Z", "1777380300000", false},
		{"ISO 8601 with offset", "2026-04-28T13:45:00+01:00", "1777380300000", false},
		{"ISO 8601 with ms", "2026-04-28T12:45:00.000Z", "1777380300000", false},
		{"date-only start", "2026-04-28", "1777334400000", false},
		{"date-only end resolves to end of day", "2026-04-28", "1777420799999", true},
		{"naive datetime as UTC", "2026-04-28T12:45:00", "1777380300000", false},
		{"naive datetime with fraction as UTC", "2026-04-28T12:45:00.500", "1777380300500", false},
		{"unrecognized format passthrough", "yesterday", "yesterday", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, toGrafanaTimeParam(tt.input, tt.end))
		})
	}
}

func TestGenerateDeeplink_ISO8601TimeRange(t *testing.T) {
	grafanaCfg := mcpgrafana.GrafanaConfig{
		URL: "http://localhost:3000",
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

	panelID := 8
	params := GenerateDeeplinkParams{
		ResourceType: "panel",
		DashboardUID: stringPtr("dash-123"),
		PanelID:      &panelID,
		TimeRange: &TimeRange{
			From: "2026-04-28T12:45:00Z",
			To:   "2026-04-28T13:15:00Z",
		},
	}

	result, err := generateDeeplink(ctx, params)
	require.NoError(t, err)
	assert.Contains(t, result, "from=1777380300000")
	assert.Contains(t, result, "to=1777382100000")
	assert.NotContains(t, result, "2026-04-28")
}

func TestGenerateDeeplink_ExploreISO8601TimeRange(t *testing.T) {
	grafanaCfg := mcpgrafana.GrafanaConfig{
		URL: "http://localhost:3000",
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

	params := GenerateDeeplinkParams{
		ResourceType:  "explore",
		DatasourceUID: stringPtr("prometheus-uid"),
		TimeRange: &TimeRange{
			From: "2026-04-28T12:45:00Z",
			To:   "2026-04-28T13:15:00Z",
		},
	}

	result, err := generateDeeplink(ctx, params)
	require.NoError(t, err)
	assert.Contains(t, result, "1777380300000")
	assert.Contains(t, result, "1777382100000")
	assert.NotContains(t, result, "2026-04-28")
}

func TestGenerateDeeplink_ExploreUnixNanoTimeRange(t *testing.T) {
	grafanaCfg := mcpgrafana.GrafanaConfig{
		URL: "http://localhost:3000",
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

	// Timestamps as query_loki_logs returns them.
	params := GenerateDeeplinkParams{
		ResourceType:  "explore",
		DatasourceUID: stringPtr("loki-uid"),
		TimeRange: &TimeRange{
			From: "1777380300123456789",
			To:   "1777382100123456789",
		},
	}

	result, err := generateDeeplink(ctx, params)
	require.NoError(t, err)
	decoded, err := url.QueryUnescape(result)
	require.NoError(t, err)
	assert.Contains(t, decoded, `"from":"1777380300123"`)
	assert.Contains(t, decoded, `"to":"1777382100124"`)
}

func TestSupportsExplorePanes(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    bool
	}{
		{"10.2.0", true},
		{"10.2.3", true},
		{"10.3.0", true},
		{"11.0.0", true},
		{"12.1.0", true},
		{"10.1.9", false},
		{"10.0.0", false},
		{"9.5.21", false},
		{"9.0.0", false},
		{"10.2.0-64123pre", true},
		{"10.1.0-64123pre", false},
		{"v11.0.0", true},
		{"10", false},
		{"11", true},
		// Unknown versions keep the pane format: GrafanaVersion fails soft, so
		// an unreadable settings endpoint must not downgrade every link.
		{"", true},
		{"unknown", true},
		{"10.x", true},
	} {
		t.Run(tc.version, func(t *testing.T) {
			assert.Equal(t, tc.want, supportsExplorePanes(tc.version))
		})
	}
}

// newVersionedGrafanaContext returns a context pointing at a Grafana whose
// frontend settings report the given version. The version is cached per URL,
// and a new server can reuse the port of a closed one, so the cache is reset.
func newVersionedGrafanaContext(t *testing.T, version string) context.Context {
	t.Helper()
	isolateFrontendSettings(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/frontend/settings" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"buildInfo": {"version": "` + version + `"}}`))
	}))
	t.Cleanup(ts.Close)
	return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})
}

func TestGenerateDeeplink_ExploreFormatByGrafanaVersion(t *testing.T) {
	params := GenerateDeeplinkParams{
		ResourceType:  "explore",
		DatasourceUID: stringPtr("prometheus-uid"),
		Queries: []map[string]interface{}{
			{"refId": "A", "expr": "up"},
		},
		TimeRange: &TimeRange{From: "now-1h", To: "now"},
	}

	t.Run("10.2 and later use panes", func(t *testing.T) {
		result, err := generateDeeplink(newVersionedGrafanaContext(t, "12.1.0"), params)
		require.NoError(t, err)

		u, err := url.Parse(result)
		require.NoError(t, err)
		assert.Empty(t, u.Query().Get("left"))
		assert.Equal(t, "1", u.Query().Get("schemaVersion"))

		var panes map[string]map[string]any
		require.NoError(t, json.Unmarshal([]byte(u.Query().Get("panes")), &panes))
		assert.Equal(t, "prometheus-uid", panes["a"]["datasource"])
		assert.Equal(t, map[string]any{"from": "now-1h", "to": "now"}, panes["a"]["range"])
	})

	t.Run("before 10.2 falls back to left", func(t *testing.T) {
		result, err := generateDeeplink(newVersionedGrafanaContext(t, "9.5.21"), params)
		require.NoError(t, err)

		u, err := url.Parse(result)
		require.NoError(t, err)
		assert.Empty(t, u.Query().Get("panes"))
		assert.Empty(t, u.Query().Get("schemaVersion"))

		var left map[string]any
		require.NoError(t, json.Unmarshal([]byte(u.Query().Get("left")), &left))
		assert.Equal(t, "prometheus-uid", left["datasource"])
		assert.Equal(t, map[string]any{"from": "now-1h", "to": "now"}, left["range"])

		queries, ok := left["queries"].([]any)
		require.True(t, ok)
		require.Len(t, queries, 1)
		// The legacy format takes queries verbatim: Grafana 9 resolves them
		// against the top-level datasource.
		assert.Equal(t, map[string]any{"refId": "A", "expr": "up"}, queries[0])
	})
}

func TestGenerateDeeplink_EscapesDashboardUID(t *testing.T) {
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: "http://localhost:3000"})

	t.Run("dashboard", func(t *testing.T) {
		got, err := generateDeeplink(ctx, GenerateDeeplinkParams{
			ResourceType: "dashboard",
			DashboardUID: stringPtr("a/b?c#d"),
		})
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/a%2Fb%3Fc%23d", got)
	})

	t.Run("panel", func(t *testing.T) {
		panelID := 2
		got, err := generateDeeplink(ctx, GenerateDeeplinkParams{
			ResourceType: "panel",
			DashboardUID: stringPtr("a?b"),
			PanelID:      &panelID,
		})
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:3000/d/a%3Fb?viewPanel=2", got)
	})

	t.Run("dot segments rejected", func(t *testing.T) {
		for _, uid := range []string{".", ".."} {
			_, err := generateDeeplink(ctx, GenerateDeeplinkParams{
				ResourceType: "dashboard",
				DashboardUID: stringPtr(uid),
			})
			require.Error(t, err, uid)
			assert.Contains(t, err.Error(), "invalid dashboardUid")
		}
	})
}

func TestGenerateDeeplink_QueryParamsSchemaMatchesPanelImageVariables(t *testing.T) {
	property := func(tool mcpgrafana.Tool, name string) json.RawMessage {
		raw, err := json.Marshal(tool.Tool.InputSchema)
		require.NoError(t, err)
		var schema struct {
			Properties map[string]struct {
				AdditionalProperties json.RawMessage `json:"additionalProperties"`
			} `json:"properties"`
		}
		require.NoError(t, json.Unmarshal(raw, &schema))
		return schema.Properties[name].AdditionalProperties
	}

	want := `{"oneOf": [{"type": "string"}, {"type": "array", "items": {"type": "string"}}]}`
	for _, tool := range []mcpgrafana.Tool{GenerateDeeplink, GenerateDeeplinkReadOnly} {
		assert.JSONEq(t, want, string(property(tool, "queryParams")))
	}
	assert.JSONEq(t, want, string(property(GetPanelImage, "variables")))
}
