//go:build unit

package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
)

func intPtr(i int) *int {
	return &i
}

func TestStringOrSlice_UnmarshalJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected StringOrSlice
		wantErr  bool
	}{
		{
			name:     "Single string value",
			input:    `"prometheus"`,
			expected: StringOrSlice{"prometheus"},
		},
		{
			name:     "Array with single value",
			input:    `["prometheus"]`,
			expected: StringOrSlice{"prometheus"},
		},
		{
			name:     "Array with multiple values",
			input:    `["server1", "server2", "server3"]`,
			expected: StringOrSlice{"server1", "server2", "server3"},
		},
		{
			name:     "Empty array",
			input:    `[]`,
			expected: StringOrSlice{},
		},
		{
			name:    "Invalid type (number)",
			input:   `42`,
			wantErr: true,
		},
		{
			name:    "Invalid type (object)",
			input:   `{"key": "value"}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var result StringOrSlice
			err := json.Unmarshal([]byte(tt.input), &result)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestStringOrSlice_MarshalJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    StringOrSlice
		expected string
	}{
		{
			name:     "Single value marshals as string",
			input:    StringOrSlice{"prometheus"},
			expected: `"prometheus"`,
		},
		{
			name:     "Multiple values marshal as array",
			input:    StringOrSlice{"server1", "server2"},
			expected: `["server1","server2"]`,
		},
		{
			name:     "Empty slice marshals as empty array",
			input:    StringOrSlice{},
			expected: `[]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := json.Marshal(tt.input)
			require.NoError(t, err)
			assert.JSONEq(t, tt.expected, string(result))
		})
	}
}

func TestGetPanelImageParams_UnmarshalVariables(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected map[string]StringOrSlice
	}{
		{
			name:  "Single string values (backward compatible)",
			input: `{"dashboardUid": "abc", "variables": {"var-datasource": "prometheus", "var-host": "server01"}}`,
			expected: map[string]StringOrSlice{
				"var-datasource": {"prometheus"},
				"var-host":       {"server01"},
			},
		},
		{
			name:  "Multi-value array",
			input: `{"dashboardUid": "abc", "variables": {"var-instance": ["172.16.31.129", "172.16.32.99"]}}`,
			expected: map[string]StringOrSlice{
				"var-instance": {"172.16.31.129", "172.16.32.99"},
			},
		},
		{
			name:  "Mixed single and multi-value",
			input: `{"dashboardUid": "abc", "variables": {"var-datasource": "prometheus", "var-instance": ["server1", "server2"]}}`,
			expected: map[string]StringOrSlice{
				"var-datasource": {"prometheus"},
				"var-instance":   {"server1", "server2"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var params GetPanelImageParams
			err := json.Unmarshal([]byte(tt.input), &params)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, params.Variables)
		})
	}
}

func TestBuildRenderURL(t *testing.T) {
	tests := []struct {
		name        string
		baseURL     string
		orgID       int64
		args        GetPanelImageParams
		contains    []string
		notContains []string
		expectError bool
	}{
		{
			name:    "Basic dashboard render",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
			},
			contains: []string{
				"http://localhost:3000/render/d/abc123",
				"width=1200",
				"height=900",
				"scale=1",
				"kiosk=true",
			},
		},
		{
			name:    "Explore render uses explore path with pane state",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				Explore: &RenderExplore{
					DatasourceUID: "prom-uid",
					Queries:       []map[string]interface{}{{"refId": "A", "expr": "up"}},
				},
				TimeRange: &RenderTimeRange{From: "now-1h", To: "now"},
				Variables: map[string]StringOrSlice{"var-x": {"ignored"}},
			},
			contains: []string{
				"http://localhost:3000/render/explore?",
				"schemaVersion=1",
				"panes=",
				"prom-uid",
				"kiosk=true",
				"forcePollingMode=true",
				"height=1000",
			},
			notContains: []string{
				"/render/d",
				"var-x",
				"from=now-1h",
			},
		},
		{
			name:    "Explore render passes custom dimensions",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				Explore: &RenderExplore{DatasourceUID: "prom-uid"},
				Width:   intPtr(400),
				Height:  intPtr(200),
				Scale:   intPtr(2),
			},
			contains: []string{
				"http://localhost:3000/render/explore?",
				"width=400",
				"height=200",
				"scale=2",
			},
			notContains: []string{
				"height=1000",
			},
		},
		{
			name:    "Explore requires datasourceUid",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				Explore: &RenderExplore{},
			},
			expectError: true,
		},
		{
			name:    "Explore rejects panelId",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				Explore: &RenderExplore{DatasourceUID: "prom-uid"},
				PanelID: intPtr(1),
			},
			expectError: true,
		},
		{
			name:    "Explore and dashboardUid are mutually exclusive",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				Explore:      &RenderExplore{DatasourceUID: "prom-uid"},
			},
			expectError: true,
		},
		{
			name:    "Panel render with custom dimensions uses d-solo path",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				PanelID:      intPtr(5),
				Width:        intPtr(800),
				Height:       intPtr(600),
			},
			contains: []string{
				"http://localhost:3000/render/d-solo/abc123",
				"panelId=5",
				"width=800",
				"height=600",
			},
			notContains: []string{
				"/render/d/abc123",
				"viewPanel=",
			},
		},
		{
			name:    "With time range",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				TimeRange: &RenderTimeRange{
					From: "now-1h",
					To:   "now",
				},
			},
			contains: []string{
				"from=now-1h",
				"to=now",
			},
		},
		{
			name:    "RFC3339 time range is sent as epoch millis",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				PanelID:      intPtr(1),
				TimeRange: &RenderTimeRange{
					From: "2024-01-01T00:00:00Z",
					To:   "2024-01-01T12:00:00Z",
				},
			},
			contains: []string{
				"from=1704067200000",
				"to=1704110400000",
			},
			notContains: []string{"2024-01-01T"},
		},
		{
			name:    "Date-only to resolves to end of day",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				TimeRange:    &RenderTimeRange{From: "2024-01-01", To: "2024-01-01"},
			},
			contains: []string{
				"from=1704067200000",
				"to=1704153599999",
			},
		},
		{
			name:    "Relative and epoch times pass through",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				TimeRange:    &RenderTimeRange{From: "now-6h", To: "1704110400000"},
			},
			contains: []string{
				"from=now-6h",
				"to=1704110400000",
			},
		},
		{
			name:    "Provisioning preview converts RFC3339 time range",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{Repo: "repo", Path: "dash.json"},
				TimeRange: &RenderTimeRange{
					From: "2024-01-01T00:00:00Z",
					To:   "2024-01-01T12:00:00Z",
				},
			},
			contains: []string{
				"/render/dashboard/provisioning/repo/preview/dash.json",
				"from=1704067200000",
				"to=1704110400000",
			},
		},
		{
			name:    "With theme",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				Theme:        stringPtr("light"),
			},
			contains: []string{
				"theme=light",
			},
		},
		{
			name:    "With single-value variables",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				Variables: map[string]StringOrSlice{
					"var-datasource": {"prometheus"},
					"var-host":       {"server01"},
				},
			},
			contains: []string{
				"var-datasource=prometheus",
				"var-host=server01",
			},
		},
		{
			name:    "With multi-value variables",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				Variables: map[string]StringOrSlice{
					"var-instance": {"172.16.31.129", "172.16.32.99"},
				},
			},
			contains: []string{
				"var-instance=172.16.31.129",
				"var-instance=172.16.32.99",
			},
		},
		{
			name:    "With scale",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				Scale:        intPtr(2),
			},
			contains: []string{
				"scale=2",
			},
		},
		{
			name:    "With org ID",
			baseURL: "http://localhost:3000",
			orgID:   2,
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				PanelID:      intPtr(5),
			},
			contains: []string{
				"targetOrgId=2",
			},
		},
		{
			name:    "URL with trailing slash",
			baseURL: "http://localhost:3000/",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
			},
			contains: []string{
				"http://localhost:3000/render/d/abc123",
			},
		},
		{
			name:    "Provisioning preview renders the preview path with ref",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "folder/dashboard.json",
					Ref:  "feature-branch",
				},
			},
			contains: []string{
				"http://localhost:3000/render/dashboard/provisioning/my-repo/preview/folder/dashboard.json",
				"ref=feature-branch",
				"kiosk=true",
			},
			notContains: []string{
				"/render/d/",
				"/render/d-solo/",
			},
		},
		{
			name:    "Provisioning preview without ref omits the ref query param",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "dashboard.json",
				},
			},
			contains: []string{
				"http://localhost:3000/render/dashboard/provisioning/my-repo/preview/dashboard.json",
			},
			notContains: []string{
				"ref=",
			},
		},
		{
			name:    "Provisioning preview escapes special characters in repo and path",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "repo with space",
					Path: "folder/dash?name#frag.json",
				},
			},
			contains: []string{
				"/render/dashboard/provisioning/repo%20with%20space/preview/folder/dash%3Fname%23frag.json",
			},
			notContains: []string{
				"repo with space",
				"dash?name",
				"#frag",
			},
		},
		{
			// url.URL{}.EscapedPath() and url.PathEscape diverge on a few
			// characters that are legal in a path but not in a single segment
			// — notably `;` and `,`. The render URL should encode them the
			// same way navigation/provisioning do (PathEscape semantics) for
			// the single-segment repo slug.
			name:    "Provisioning preview encodes segment-only-reserved chars in repo slug",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "a;b,c",
					Path: "dash.json",
				},
			},
			contains: []string{
				"/render/dashboard/provisioning/a%3Bb%2Cc/preview/dash.json",
			},
			notContains: []string{
				"/provisioning/a;b,c/",
			},
		},
		{
			name:    "Provisioning preview with panel ID uses viewPanel (not d-solo)",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "dashboard.json",
					Ref:  "feature-branch",
				},
				PanelID: intPtr(7),
			},
			contains: []string{
				"http://localhost:3000/render/dashboard/provisioning/my-repo/preview/dashboard.json",
				"viewPanel=7",
			},
			notContains: []string{
				"panelId=",
				"/render/d-solo/",
			},
		},
		{
			name:        "Error: neither dashboardUid nor provisioningPreview",
			baseURL:     "http://localhost:3000",
			args:        GetPanelImageParams{},
			expectError: true,
		},
		{
			name:    "Error: both dashboardUid and provisioningPreview",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "dashboard.json",
				},
			},
			expectError: true,
		},
		{
			name:    "Error: provisioningPreview missing repo",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Path: "dashboard.json",
				},
			},
			expectError: true,
		},
		{
			name:    "Error: provisioningPreview missing path",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
				},
			},
			expectError: true,
		},
		{
			name:    "Error: provisioningPreview repo with slash",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "evil/../../d",
					Path: "dashboard.json",
				},
			},
			expectError: true,
		},
		{
			name:    "Error: provisioningPreview repo with backslash",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: `evil\..\d`,
					Path: "dashboard.json",
				},
			},
			expectError: true,
		},
		{
			name:    "Error: provisioningPreview repo equals ..",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "..",
					Path: "dashboard.json",
				},
			},
			expectError: true,
		},
		{
			name:    "Error: provisioningPreview path with .. segment",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "folder/../../etc/passwd",
				},
			},
			expectError: true,
		},
		{
			name:    "Error: provisioningPreview path is exactly ..",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "..",
				},
			},
			expectError: true,
		},
		{
			// targetOrgId (not orgId): orgId would make the renderer's frontend
			// persist an org switch via /api/user/using; targetOrgId scopes the
			// org to this single render.
			name:    "targetOrgId is added to the render URL when set",
			baseURL: "http://localhost:3000",
			orgID:   2,
			args: GetPanelImageParams{
				DashboardUID: "abc123",
			},
			contains: []string{
				"http://localhost:3000/render/d/abc123",
				"targetOrgId=2",
			},
		},
		{
			name:    "no org param when unset (default org)",
			baseURL: "http://localhost:3000",
			args: GetPanelImageParams{
				DashboardUID: "abc123",
			},
			notContains: []string{
				"targetOrgId",
				"orgId",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := buildRenderURL(tt.baseURL, tt.orgID, tt.args)
			if tt.expectError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			for _, expected := range tt.contains {
				assert.Contains(t, result, expected)
			}
			for _, unexpected := range tt.notContains {
				assert.NotContains(t, result, unexpected)
			}
		})
	}
}

func TestBuildRenderURLEscapesDashboardUID(t *testing.T) {
	for _, panelID := range []*int{nil, intPtr(2)} {
		got, err := buildRenderURL("http://localhost:3000", 0, GetPanelImageParams{DashboardUID: "a/b?x=1#c", PanelID: panelID})
		require.NoError(t, err)
		u, err := url.Parse(got)
		require.NoError(t, err)
		route := "/render/d/"
		if panelID != nil {
			route = "/render/d-solo/"
		}
		require.Equal(t, route+"a%2Fb%3Fx=1%23c", u.EscapedPath())
		require.Empty(t, u.Query().Get("x"))
		require.Equal(t, "true", u.Query().Get("kiosk"))
	}

	for _, uid := range []string{".", ".."} {
		_, err := buildRenderURL("http://localhost:3000", 0, GetPanelImageParams{DashboardUID: uid})
		require.Error(t, err)
	}
}

func TestBuildRenderURLDimensions(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		args                 GetPanelImageParams
		width, height, scale string
	}{
		{"panel defaults", GetPanelImageParams{DashboardUID: "abc", PanelID: intPtr(1)}, "1000", "750", "1"},
		{"dashboard defaults", GetPanelImageParams{DashboardUID: "abc"}, "1200", "900", "1"},
		{"preview panel", GetPanelImageParams{ProvisioningPreview: &ProvisioningPreview{Repo: "repo", Path: "d.json"}, PanelID: intPtr(1)}, "1000", "750", "1"},
		{"preview dashboard", GetPanelImageParams{ProvisioningPreview: &ProvisioningPreview{Repo: "repo", Path: "d.json"}}, "1200", "900", "1"},
		{"explore", GetPanelImageParams{Explore: &RenderExplore{DatasourceUID: "prom"}}, "1000", "1000", "1"},
		{"width only", GetPanelImageParams{DashboardUID: "abc", PanelID: intPtr(1), Width: intPtr(800)}, "800", "750", "1"},
		{"height only", GetPanelImageParams{DashboardUID: "abc", Height: intPtr(600)}, "1200", "600", "1"},
		{"scale only", GetPanelImageParams{DashboardUID: "abc", Scale: intPtr(2)}, "1200", "900", "2"},
		{"scale caps default width", GetPanelImageParams{DashboardUID: "abc", Scale: intPtr(3)}, "1000", "900", "3"},
		{"all overrides", GetPanelImageParams{DashboardUID: "abc", Width: intPtr(1400), Height: intPtr(600), Scale: intPtr(2)}, "1400", "600", "2"},
		{"full page", GetPanelImageParams{DashboardUID: "abc", Height: intPtr(-1), Scale: intPtr(3)}, "1000", "-1", "3"},
		{"large dimensions", GetPanelImageParams{DashboardUID: "abc", Width: intPtr(100000), Height: intPtr(100000)}, "3000", "3000", "1"},
		{"large scaled dimensions", GetPanelImageParams{DashboardUID: "abc", Width: intPtr(3000), Height: intPtr(3000), Scale: intPtr(2)}, "1500", "1500", "2"},
		{"scale below minimum", GetPanelImageParams{DashboardUID: "abc", Scale: intPtr(0)}, "1200", "900", "1"},
		{"negative scale", GetPanelImageParams{DashboardUID: "abc", Scale: intPtr(-5)}, "1200", "900", "1"},
		{"scale above maximum", GetPanelImageParams{DashboardUID: "abc", Scale: intPtr(5)}, "1000", "900", "3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := buildRenderURL("http://localhost:3000", 0, tc.args)
			require.NoError(t, err)
			parsed, err := url.Parse(u)
			require.NoError(t, err)
			assert.Equal(t, tc.width, parsed.Query().Get("width"))
			assert.Equal(t, tc.height, parsed.Query().Get("height"))
			assert.Equal(t, tc.scale, parsed.Query().Get("scale"))
		})
	}
	for _, args := range []GetPanelImageParams{
		{DashboardUID: "abc", Width: intPtr(0)},
		{DashboardUID: "abc", Width: intPtr(-1)},
		{DashboardUID: "abc", Height: intPtr(0)},
		{DashboardUID: "abc", Height: intPtr(-2)},
	} {
		_, err := buildRenderURL("http://localhost:3000", 0, args)
		require.Error(t, err)
	}
}

func TestGetPanelImageResponseLimit(t *testing.T) {
	for _, size := range []int{int(defaultResponseLimitBytes) - 1, int(defaultResponseLimitBytes), int(defaultResponseLimitBytes) + 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data := make([]byte, size)
				copy(data, testPNGData)
				_, _ = w.Write(data)
			}))
			defer server.Close()
			ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: server.URL})
			result, err := getPanelImage(ctx, GetPanelImageParams{DashboardUID: "abc"})
			if size > int(defaultResponseLimitBytes) {
				require.ErrorContains(t, err, "exceeds maximum size")
				require.ErrorIs(t, err, errResponseBodyTooLarge)
				require.ErrorContains(t, err, "try a smaller width, height or scale")
				require.NotContains(t, err.Error(), "narrowing your query")
				require.Nil(t, result)
			} else {
				require.NoError(t, err)
				require.Len(t, result.Content[0].(*mcp.ImageContent).Data, size)
			}
		})
	}
}

// The deeplink carries no org, so it is only emitted when it would open in the
// org the image was rendered from. `?orgId=N` would persist an org switch onto
// the viewer's user record via Grafana's OrgRedirect middleware, so a link that
// cannot be shown to resolve correctly is dropped instead.
func TestRenderLimits(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		assert.Equal(t, 60*time.Second, renderTimeout(GetPanelImageParams{}))
		assert.Equal(t, 60*time.Second, renderTimeout(GetPanelImageParams{Timeout: intPtr(0)}))
		assert.Equal(t, 30*time.Second, renderTimeout(GetPanelImageParams{Timeout: intPtr(30)}))
		assert.Equal(t, 120*time.Second, renderTimeout(GetPanelImageParams{Timeout: intPtr(1 << 62)}))
	})

	t.Run("dimensions", func(t *testing.T) {
		u, err := buildRenderURL("http://localhost:3000", 0, GetPanelImageParams{
			DashboardUID: "abc123",
			Width:        intPtr(100000),
			Height:       intPtr(100000),
		})
		require.NoError(t, err)
		assert.Contains(t, u, "width=3000")
		assert.Contains(t, u, "height=3000")

		// height=-1 (full page) is passed through unchanged.
		u, err = buildRenderURL("http://localhost:3000", 0, GetPanelImageParams{
			DashboardUID: "abc123",
			Height:       intPtr(-1),
		})
		require.NoError(t, err)
		assert.Contains(t, u, "height=-1")
	})
}

func TestDeeplinkResolvesInRenderOrg(t *testing.T) {
	// userOrg serves /api/user reporting the identity's stored org. That value is
	// deliberately not request-scoped in Grafana, so it is what a browser session
	// would land in regardless of GRAFANA_ORG_ID or X-Grafana-Org-Id.
	userOrg := func(t *testing.T, orgID int64, status int) context.Context {
		t.Helper()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/user" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"orgId":%d}`, orgID)
		}))
		t.Cleanup(ts.Close)
		return mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: ts.URL})
	}

	t.Run("no org selected: link agrees without a lookup", func(t *testing.T) {
		// No server at all, proving the zero case short-circuits.
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: "http://127.0.0.1:1"})
		assert.True(t, deeplinkResolvesInRenderOrg(ctx, 0))
	})

	t.Run("render org matches the viewer's org", func(t *testing.T) {
		assert.True(t, deeplinkResolvesInRenderOrg(userOrg(t, 2, http.StatusOK), 2))
	})

	t.Run("render org differs from the viewer's org", func(t *testing.T) {
		assert.False(t, deeplinkResolvesInRenderOrg(userOrg(t, 1, http.StatusOK), 2))
	})

	t.Run("lookup failure omits the link", func(t *testing.T) {
		assert.False(t, deeplinkResolvesInRenderOrg(userOrg(t, 0, http.StatusForbidden), 2))
	})

	t.Run("negative org is treated as unset, like the render path", func(t *testing.T) {
		// OrgIDRoundTripper and buildRenderURL both require > 0, so nothing was
		// sent to the renderer and the identity's own org was used.
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), mcpgrafana.GrafanaConfig{URL: "http://127.0.0.1:1"})
		assert.True(t, deeplinkResolvesInRenderOrg(ctx, -5))
	})
}

// The deeplink must never carry orgId, whatever else it encodes.
func TestBuildDashboardDeeplinkOmitsOrg(t *testing.T) {
	panelID := 7
	got, err := buildDashboardDeeplink("http://localhost:3000", GetPanelImageParams{
		DashboardUID: "abc123",
		PanelID:      &panelID,
	})
	require.NoError(t, err)
	assert.Contains(t, got, "/d/abc123")
	assert.Contains(t, got, "viewPanel=7")
	assert.NotContains(t, got, "orgId")
	assert.NotContains(t, got, "targetOrgId")
}

// A 1x1 PNG returned by the test renderer.
var testPNGData = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, // PNG signature
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52, // IHDR chunk
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
	0xDE, 0x00, 0x00, 0x00, 0x0C, 0x49, 0x44, 0x41,
	0x54, 0x08, 0xD7, 0x63, 0xF8, 0xFF, 0xFF, 0x3F,
	0x00, 0x05, 0xFE, 0x02, 0xFE, 0xDC, 0xCC, 0x59,
	0xE7, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E,
	0x44, 0xAE, 0x42, 0x60, 0x82, // IEND chunk
}

func TestGetPanelImage(t *testing.T) {
	t.Run("Successful image render", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Contains(t, r.URL.Path, "/render/d/test-dash")
			assert.Equal(t, "1200", r.URL.Query().Get("width"))
			assert.Equal(t, "900", r.URL.Query().Get("height"))
			assert.Equal(t, "1", r.URL.Query().Get("scale"))

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		result, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.NoError(t, err)
		require.NotNil(t, result)
		require.Len(t, result.Content, 2)

		// Check image content
		imageContent, ok := result.Content[0].(*mcp.ImageContent)
		require.True(t, ok, "first content item should be ImageContent")
		assert.Equal(t, "image/png", imageContent.MIMEType)
		decoded := imageContent.Data
		assert.Equal(t, testPNGData, decoded)

		// Check deeplink content
		textContent, ok := result.Content[1].(*mcp.TextContent)
		require.True(t, ok, "second content item should be TextContent")
		assert.Equal(t, server.URL+"/d/test-dash", textContent.Text)
		assertDeeplinkMeta(t, textContent)
		assert.Equal(t, map[string]any{"deeplink": server.URL + "/d/test-dash"}, result.StructuredContent)
	})

	t.Run("Panel image with specific panel ID uses d-solo path and panelId param", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Contains(t, r.URL.Path, "/render/d-solo/test-dash")
			assert.Equal(t, "5", r.URL.Query().Get("panelId"))

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		panelID := 5
		result, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
			PanelID:      &panelID,
		})

		require.NoError(t, err)
		require.NotNil(t, result)
		require.Len(t, result.Content, 2)

		textContent, ok := result.Content[1].(*mcp.TextContent)
		require.True(t, ok)
		assert.Equal(t, server.URL+"/d/test-dash?viewPanel=5", textContent.Text)
		assertDeeplinkMeta(t, textContent)
	})

	t.Run("Provisioning preview deeplink uses /dashboard/provisioning route", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{URL: server.URL, APIKey: "test-api-key"}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		t.Run("full dashboard, no ref", func(t *testing.T) {
			result, err := getPanelImage(ctx, GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "folder/dashboard.json",
				},
			})
			require.NoError(t, err)
			require.Len(t, result.Content, 2)

			text, ok := result.Content[1].(*mcp.TextContent)
			require.True(t, ok)
			assert.Equal(t,
				server.URL+"/dashboard/provisioning/my-repo/preview/folder/dashboard.json",
				text.Text,
			)
			assertDeeplinkMeta(t, text)
		})

		t.Run("specific panel with ref", func(t *testing.T) {
			panelID := 7
			result, err := getPanelImage(ctx, GetPanelImageParams{
				ProvisioningPreview: &ProvisioningPreview{
					Repo: "my-repo",
					Path: "dashboard.json",
					Ref:  "feature/branch",
				},
				PanelID: &panelID,
			})
			require.NoError(t, err)
			require.Len(t, result.Content, 2)

			text, ok := result.Content[1].(*mcp.TextContent)
			require.True(t, ok)
			parsed, err := url.Parse(text.Text)
			require.NoError(t, err)
			assert.Equal(t,
				"/dashboard/provisioning/my-repo/preview/dashboard.json",
				parsed.Path,
			)
			assert.Equal(t, "feature/branch", parsed.Query().Get("ref"))
			assert.Equal(t, "7", parsed.Query().Get("viewPanel"))
			assertDeeplinkMeta(t, text)
		})
	})

	t.Run("Deeplink prefers public Grafana URL over config URL", func(t *testing.T) {
		// httptest server stands in for the internal endpoint; PublicURL is
		// what the user's browser reaches.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		const publicURL = "https://grafana.example.com"

		grafanaCfg := mcpgrafana.GrafanaConfig{URL: server.URL, APIKey: "test-api-key"}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)
		ctx = mcpgrafana.WithGrafanaClient(ctx, &mcpgrafana.GrafanaClient{PublicURL: publicURL})

		result, err := getPanelImage(ctx, GetPanelImageParams{DashboardUID: "test-dash"})
		require.NoError(t, err)
		require.Len(t, result.Content, 2)

		text, ok := result.Content[1].(*mcp.TextContent)
		require.True(t, ok)
		assert.Equal(t, publicURL+"/d/test-dash", text.Text)
		assertDeeplinkMeta(t, text)
	})

	t.Run("Deeplink mirrors render time range", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{URL: server.URL, APIKey: "test-api-key"}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		result, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
			TimeRange: &RenderTimeRange{
				From: "now-6h",
				To:   "now",
			},
		})
		require.NoError(t, err)
		require.Len(t, result.Content, 2)

		text, ok := result.Content[1].(*mcp.TextContent)
		require.True(t, ok)
		parsed, err := url.Parse(text.Text)
		require.NoError(t, err)
		assert.Equal(t, "/d/test-dash", parsed.Path)
		assert.Equal(t, "now-6h", parsed.Query().Get("from"))
		assert.Equal(t, "now", parsed.Query().Get("to"))
	})

	t.Run("Deeplink converts RFC3339 time range to epoch ms", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{URL: server.URL, APIKey: "test-api-key"}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		const fromRFC = "2026-04-28T12:45:00Z"
		const toRFC = "2026-04-28T13:00:00Z"
		fromTime, err := time.Parse(time.RFC3339, fromRFC)
		require.NoError(t, err)
		toTime, err := time.Parse(time.RFC3339, toRFC)
		require.NoError(t, err)

		result, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
			TimeRange: &RenderTimeRange{
				From: fromRFC,
				To:   toRFC,
			},
		})
		require.NoError(t, err)
		require.Len(t, result.Content, 2)

		text, ok := result.Content[1].(*mcp.TextContent)
		require.True(t, ok)
		parsed, err := url.Parse(text.Text)
		require.NoError(t, err)
		assert.Equal(t, strconv.FormatInt(fromTime.UnixMilli(), 10), parsed.Query().Get("from"))
		assert.Equal(t, strconv.FormatInt(toTime.UnixMilli(), 10), parsed.Query().Get("to"))
	})

	t.Run("Deeplink mirrors dashboard variables", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{URL: server.URL, APIKey: "test-api-key"}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		result, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
			Variables: map[string]StringOrSlice{
				"var-env":      {"prod"},
				"var-instance": {"172.16.31.129", "172.16.32.99"},
			},
		})
		require.NoError(t, err)
		require.Len(t, result.Content, 2)

		text, ok := result.Content[1].(*mcp.TextContent)
		require.True(t, ok)
		parsed, err := url.Parse(text.Text)
		require.NoError(t, err)
		assert.Equal(t, "/d/test-dash", parsed.Path)
		assert.Equal(t, "prod", parsed.Query().Get("var-env"))
		assert.ElementsMatch(t,
			[]string{"172.16.31.129", "172.16.32.99"},
			parsed.Query()["var-instance"],
		)
	})

	t.Run("Authentication header with API key", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "Bearer test-api-key", r.Header.Get("Authorization"))

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.NoError(t, err)
	})

	t.Run("Rejects a login page after a redirect", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/login" {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "sign-in page fixture")
		}))
		defer server.Close()

		ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: server.URL})
		result, err := getPanelImage(ctx, GetPanelImageParams{DashboardUID: "test-dash"})
		require.ErrorContains(t, err, "expected a PNG image")
		assert.NotContains(t, err.Error(), "sign-in page fixture")
		assert.Nil(t, result)
	})

	t.Run("Accepts a PNG from a gateway redirect", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "image/*", r.Header.Get("Accept"))
			if r.URL.Path != "/image" {
				http.Redirect(w, r, "/image", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{URL: server.URL})
		result, err := getPanelImage(ctx, GetPanelImageParams{DashboardUID: "test-dash"})
		require.NoError(t, err)
		assert.Equal(t, testPNGData, result.Content[0].(*mcp.ImageContent).Data)
	})

	t.Run("Image renderer not available returns helpful error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("Not Found"))
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "image renderer not available")
		assert.Contains(t, err.Error(), "Grafana Image Renderer service")
	})

	t.Run("Server error returns error message", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("Internal Server Error"))
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "HTTP 500")
	})

	t.Run("Missing Grafana URL returns error", func(t *testing.T) {
		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL: "",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.Error(t, err)
		assert.Contains(t, err.Error(), "grafana URL not configured")
	})

	t.Run("With time range parameters", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "now-1h", r.URL.Query().Get("from"))
			assert.Equal(t, "now", r.URL.Query().Get("to"))

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
			TimeRange: &RenderTimeRange{
				From: "now-1h",
				To:   "now",
			},
		})

		require.NoError(t, err)
	})

	t.Run("With dashboard variables", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "prometheus", r.URL.Query().Get("var-datasource"))

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
			Variables: map[string]StringOrSlice{
				"var-datasource": {"prometheus"},
			},
		})

		require.NoError(t, err)
	})

	for _, key := range []string{"region", "var-", "orgId"} {
		t.Run("Rejects invalid variable "+key, func(t *testing.T) {
			calls := 0
			ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{
				URL: "http://grafana.test",
				BaseTransport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					calls++
					return nil, fmt.Errorf("unexpected HTTP request")
				}),
			})
			_, err := getPanelImage(ctx, GetPanelImageParams{
				DashboardUID: "test-dash",
				Variables:    map[string]StringOrSlice{key: {"west"}},
			})
			assert.ErrorContains(t, err, "invalid dashboard variable")
			assert.Zero(t, calls)
		})
	}

	t.Run("With multi-value dashboard variables", func(t *testing.T) {
		want := []string{"172.16.31.129", "172.16.32.99"}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Multi-value variables should appear as multiple query params
			values := r.URL.Query()["var-instance"]
			assert.Equal(t, want, values)

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		result, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
			Variables:    map[string]StringOrSlice{"var-instance": want},
		})
		require.NoError(t, err)
		require.Len(t, result.Content, 2)
		link, ok := result.Content[1].(*mcp.TextContent)
		require.True(t, ok)
		u, err := url.Parse(link.Text)
		require.NoError(t, err)
		assert.Equal(t, want, u.Query()["var-instance"])
	})

	t.Run("Org ID header is set when configured", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "2", r.Header.Get("X-Grafana-Org-Id"))

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
			OrgID:  2,
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.NoError(t, err)
	})

	t.Run("BaseTransport is used when configured", func(t *testing.T) {
		var baseTransportUsed bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
			BaseTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				baseTransportUsed = true
				return http.DefaultTransport.RoundTrip(req)
			}),
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.NoError(t, err)
		assert.True(t, baseTransportUsed, "expected BaseTransport to be used as the innermost transport layer")
	})

	t.Run("User-Agent header is set", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Contains(t, r.Header.Get("User-Agent"), "mcp-grafana/")

			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(testPNGData)
		}))
		defer server.Close()

		grafanaCfg := mcpgrafana.GrafanaConfig{
			URL:    server.URL,
			APIKey: "test-api-key",
		}
		ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

		_, err := getPanelImage(ctx, GetPanelImageParams{
			DashboardUID: "test-dash",
		})

		require.NoError(t, err)
	})
}

// The org reaches this tool through GrafanaConfig, set by OrgIDOverrideMiddleware
// from a per-call orgId or carried from the connection. The render must be scoped
// to it, and the deeplink withheld when it is not where the viewer would land.
func TestGetPanelImageOrgIDOmitDeeplink(t *testing.T) {
	grafanaCfg := mcpgrafana.GrafanaConfig{
		URL:    "http://grafana.test",
		APIKey: "test-api-key",
		OrgID:  2,
		BaseTransport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			// /api/user is the deeplink gate's viewer-org lookup; report org 1 so
			// it differs from the render org and the link is withheld.
			if req.URL.Path == "/api/user" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"orgId":1}`)),
					Request:    req,
				}, nil
			}

			assert.Equal(t, "2", req.Header.Get("X-Grafana-Org-Id"))
			assert.Equal(t, "2", req.URL.Query().Get("targetOrgId"))
			assert.Empty(t, req.URL.Query().Get("orgId"))

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewReader(testPNGData)),
				Request:    req,
			}, nil
		}),
	}
	ctx := mcpgrafana.WithGrafanaConfig(context.Background(), grafanaCfg)

	result, err := getPanelImage(ctx, GetPanelImageParams{
		DashboardUID: "test-dash",
	})

	require.NoError(t, err)
	require.Len(t, result.Content, 1)
	image, ok := result.Content[0].(*mcp.ImageContent)
	require.True(t, ok, "only content item should be ImageContent")
	decoded := image.Data
	assert.Equal(t, testPNGData, decoded)
}

func TestGetPanelImageToolMeta(t *testing.T) {
	tool := GetPanelImage.Tool
	require.NotNil(t, tool.Meta, "get_panel_image should have _meta for MCP Apps")
	require.NotNil(t, tool.Meta)

	ui, ok := tool.Meta["ui"].(map[string]any)
	require.True(t, ok, "expected _meta.ui to be a map")
	assert.Equal(t, mcpgrafana.PanelViewerResourceURI, ui["resourceUri"])
}

// assertDeeplinkMeta checks the `_meta.ui.kind = "deeplink"` marker the
// panel viewer uses to detect the deeplink content item.
func assertDeeplinkMeta(t *testing.T, c *mcp.TextContent) {
	t.Helper()
	require.NotNil(t, c.Meta)
	ui, ok := c.Meta["ui"].(map[string]any)
	require.True(t, ok, "expected _meta.ui to be a map, got %T", c.Meta["ui"])
	assert.Equal(t, mcpgrafana.UIContentKindDeeplink, ui["kind"])
}

func TestBuildDashboardDeeplinkExplore(t *testing.T) {
	link, err := buildDashboardDeeplink("http://grafana.example/", GetPanelImageParams{
		Explore:   &RenderExplore{DatasourceUID: "prom-uid"},
		TimeRange: &RenderTimeRange{From: "now-1h", To: "now"},
	})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(link, "http://grafana.example/explore?"), link)
	assert.Contains(t, link, "panes=")
}
