package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestExplicitAppRegistration(t *testing.T) {
	for _, tc := range []struct {
		name    string
		config  disabledTools
		sources []string
	}{
		{"metrics", disabledTools{enabledTools: "prometheus,rendering"}, nil},
		{"trace", disabledTools{enabledTools: "tempo,rendering"}, []string{"get_tempo_trace"}},
		{"both", disabledTools{enabledTools: "tempo,prometheus,rendering"}, []string{"get_tempo_trace"}},
		{"read only", disabledTools{enabledTools: "tempo,prometheus,rendering", write: true}, []string{"get_tempo_trace"}},
		{"query disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", query: true}, nil},
		{"tempo disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", tempo: true}, nil},
		{"prometheus disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", prometheus: true}, []string{"get_tempo_trace"}},
		{"sources disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", tempo: true, prometheus: true}, nil},
		{"rendering disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", rendering: true}, nil},
		{"data only", disabledTools{enabledTools: "tempo,prometheus"}, nil},
		{"no sources", disabledTools{enabledTools: "rendering"}, nil},
		{"dsquery", disabledTools{enabledTools: "rendering,dsquery"}, []string{"query_datasource"}},
		{"dsquery with others", disabledTools{enabledTools: "prometheus,rendering,dsquery"}, []string{"query_datasource"}},
		{"dsquery disabled", disabledTools{enabledTools: "rendering,dsquery", dsquery: true}, nil},
		{"dsquery read only", disabledTools{enabledTools: "rendering,dsquery", write: true}, []string{"query_datasource"}},
		{"dsquery read only, enable-query", disabledTools{enabledTools: "rendering,dsquery", write: true, enableQuery: true}, []string{"query_datasource"}},
		{"dsquery read only, enable-write-tools", disabledTools{enabledTools: "rendering,dsquery", write: true, writeToolOverrides: "query_datasource"}, []string{"query_datasource"}},
		{"dsquery query disabled", disabledTools{enabledTools: "rendering,dsquery", query: true}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			tc.config.processTools(s)
			result, err := connectTestClient(t, s).ListTools(t.Context(), nil)
			require.NoError(t, err)
			registered := map[string]*mcp.Tool{}
			for _, tool := range result.Tools {
				registered[tool.Name] = tool
			}
			for _, name := range []string{"query_prometheus", "get_tempo_trace", "query_datasource"} {
				if source := registered[name]; source != nil {
					require.NotContains(t, source.Meta, "ui")
				}
			}
			renderer := registered["render_grafana_app"]
			if len(tc.sources) == 0 {
				require.Nil(t, renderer)
				return
			}
			require.NotNil(t, renderer)
			require.Equal(t, mcpgrafana.GrafanaAppResourceURI, renderer.Meta["ui"].(map[string]any)["resourceUri"])
			var schema struct {
				Properties map[string]struct {
					Enum []string `json:"enum"`
				} `json:"properties"`
			}
			body, err := json.Marshal(renderer.InputSchema)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(body, &schema))
			require.ElementsMatch(t, tc.sources, schema.Properties["toolName"].Enum)
		})
	}
}

func TestAppToolHintsFollowItsSources(t *testing.T) {
	for _, tc := range []struct {
		name     string
		config   disabledTools
		readOnly bool
	}{
		{"read-only sources", disabledTools{enabledTools: "tempo,rendering"}, true},
		{"a mutating source", disabledTools{enabledTools: "prometheus,rendering,dsquery"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			tc.config.processTools(s)
			result, err := connectTestClient(t, s).ListTools(t.Context(), nil)
			require.NoError(t, err)
			var viewer *mcp.Tool
			for _, tool := range result.Tools {
				if tool.Name == "render_grafana_app" {
					viewer = tool
				}
			}
			require.NotNil(t, viewer)
			require.Equal(t, tc.readOnly, viewer.Annotations.ReadOnlyHint)
			require.Equal(t, !tc.readOnly, *viewer.Annotations.DestructiveHint)
		})
	}
}

func TestDSQueryCategoryFollowsItsSource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config disabledTools
		active bool
	}{
		{"enabled", disabledTools{enabledTools: "rendering,dsquery"}, true},
		{"read only", disabledTools{enabledTools: "rendering,dsquery", write: true}, true},
		{"read only, enable-query", disabledTools{enabledTools: "rendering,dsquery", write: true, enableQuery: true}, true},
		{"query disabled", disabledTools{enabledTools: "rendering,dsquery", query: true}, false},
		{"no rendering", disabledTools{enabledTools: "dsquery"}, true},
		{"rendering disabled", disabledTools{enabledTools: "rendering,dsquery", rendering: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enabled, _ := tc.config.categoryReport()
			require.Equal(t, tc.active, slices.Contains(enabled, "dsquery"))
			require.Equal(t, tc.active, strings.Contains(tc.config.buildInstructions(), "query_datasource"))
			// The line is first, before Rendering, so a client that cuts long instructions keeps it (#1853).
			viewer := slices.Contains(enabled, "rendering")
			require.Equal(t, tc.active && !viewer, strings.Contains(tc.config.buildInstructions(), "Data source queries: Get values directly"))
			require.Equal(t, tc.active && viewer, strings.Contains(tc.config.buildInstructions(), "Available Capabilities:\n- Interactive charts:"))
		})
	}
}

// The tool that declares the viz Renderer is for the query_datasource view, so it follows that source (#1654).
func TestVizRendererToolFollowsQueryDatasource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config disabledTools
		listed bool
	}{
		{"dsquery", disabledTools{enabledTools: "prometheus,rendering,dsquery"}, true},
		{"rendering disabled", disabledTools{enabledTools: "prometheus,rendering,dsquery", rendering: true}, false},
		{"query disabled", disabledTools{enabledTools: "prometheus,rendering,dsquery", query: true}, false},
		{"dsquery disabled", disabledTools{enabledTools: "prometheus,rendering,dsquery", dsquery: true}, false},
		{"read only", disabledTools{enabledTools: "prometheus,rendering,dsquery", write: true}, true},
		{"no dsquery", disabledTools{enabledTools: "prometheus,rendering"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			tc.config.processTools(s)
			// As newServer does: the App resources are registered outside the category flags.
			mcpgrafana.RegisterAppResources(s)
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			go func() { _ = s.Run(t.Context(), serverTransport) }()
			// A client of MCP Apps: tools/list hides the tool from any other client.
			client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, &mcp.ClientOptions{
				Capabilities: &mcp.ClientCapabilities{Extensions: map[string]any{mcpgrafana.AppsExtensionID: map[string]any{}}},
			})
			session, err := client.Connect(t.Context(), clientTransport, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = session.Close() })
			result, err := session.ListTools(t.Context(), nil)
			require.NoError(t, err)
			listed := slices.ContainsFunc(result.Tools, func(tool *mcp.Tool) bool {
				return tool.Name == "grafana_app_viz_renderer"
			})
			require.Equal(t, tc.listed, listed)
		})
	}
}

// dsquery is on by default: render_grafana_app names query_datasource without its schema, and the
// server lists save_chart for the model and the App (save.25).
func TestDsqueryIsOnByDefaultWithoutTheSchema(t *testing.T) {
	listed := toolsWithConfig(t, "", disabledTools{})
	schema, err := json.Marshal(listed["render_grafana_app"].InputSchema)
	require.NoError(t, err)
	require.Contains(t, string(schema), `"query_datasource"`)
	require.NotContains(t, string(schema), "/api/ds/query", "the schema of query_datasource is not in the tool list")
	require.Contains(t, listed, "query_datasource")
	require.NotContains(t, listed["query_datasource"].Meta, "ui")
	require.Contains(t, listed, "save_chart")
	require.NotContains(t, listed["save_chart"].Meta, "ui", "the model can call save_chart")
}

func TestPrometheusEnforcementWithDefaultCategories(t *testing.T) {
	for _, tc := range []struct {
		name          string
		flags         disabledTools
		matchers      string
		categoriesSet bool
		wantSource    bool
		wantReadOnly  bool
		wantSave      bool
	}{
		{"no matchers", disabledTools{}, "", false, true, false, true},
		{"default categories", disabledTools{}, `namespace="a"`, false, true, true, false},
		{"write override", disabledTools{write: true, enableQuery: true}, `namespace="a"`, false, true, true, false},
		{"explicit categories", disabledTools{}, `namespace="a"`, true, true, false, true},
		{"dsquery disabled", disabledTools{dsquery: true}, `namespace="a"`, false, false, false, false},
		{"queries disabled", disabledTools{query: true}, `namespace="a"`, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dt := withConfig(t, "", tc.flags)
			dt.keepPrometheusEnforcement(tc.matchers, tc.categoriesSet)
			listed := listTools(t, dt)
			require.Equal(t, tc.wantSave, listed["save_chart"] != nil)
			source := listed["query_datasource"]
			require.Equal(t, tc.wantSource, source != nil)
			if tc.wantSource {
				require.Equal(t, tc.wantReadOnly, source.Annotations.ReadOnlyHint)
				app := listed["render_grafana_app"]
				require.NotNil(t, app)
				require.Equal(t, tc.wantReadOnly, app.Annotations.ReadOnlyHint)
				schema, err := json.Marshal(app.InputSchema)
				require.NoError(t, err)
				require.Contains(t, string(schema), `"query_datasource"`)
			}
		})
	}
}
