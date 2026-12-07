package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/grafana/mcp-grafana/v2/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

func TestExplicitAppRegistration(t *testing.T) {
	for _, tc := range []struct {
		name    string
		config  disabledTools
		sources []string
	}{
		{"metrics", disabledTools{enabledTools: "prometheus,rendering"}, []string{"query_prometheus"}},
		{"trace", disabledTools{enabledTools: "tempo,rendering"}, []string{"get_tempo_trace"}},
		{"both", disabledTools{enabledTools: "tempo,prometheus,rendering"}, []string{"query_prometheus", "get_tempo_trace"}},
		{"read only", disabledTools{enabledTools: "tempo,prometheus,rendering", write: true}, []string{"query_prometheus", "get_tempo_trace"}},
		{"query disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", query: true}, nil},
		{"tempo disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", tempo: true}, []string{"query_prometheus"}},
		{"prometheus disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", prometheus: true}, []string{"get_tempo_trace"}},
		{"sources disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", tempo: true, prometheus: true}, nil},
		{"rendering disabled", disabledTools{enabledTools: "tempo,prometheus,rendering", rendering: true}, nil},
		{"data only", disabledTools{enabledTools: "tempo,prometheus"}, nil},
		{"no sources", disabledTools{enabledTools: "rendering"}, nil},
		{"dsquery", disabledTools{enabledTools: "rendering,dsquery"}, []string{"query_datasource"}},
		{"dsquery with others", disabledTools{enabledTools: "prometheus,rendering,dsquery"}, []string{"query_prometheus", "query_datasource"}},
		{"dsquery disabled", disabledTools{enabledTools: "rendering,dsquery", dsquery: true}, nil},
		{"dsquery read only", disabledTools{enabledTools: "rendering,dsquery", write: true}, nil},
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
		{"read-only sources", disabledTools{enabledTools: "prometheus,rendering"}, true},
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
		{"read only", disabledTools{enabledTools: "rendering,dsquery", write: true}, false},
		{"read only, enable-query", disabledTools{enabledTools: "rendering,dsquery", write: true, enableQuery: true}, true},
		{"query disabled", disabledTools{enabledTools: "rendering,dsquery", query: true}, false},
		{"no rendering", disabledTools{enabledTools: "dsquery"}, false},
		{"rendering disabled", disabledTools{enabledTools: "rendering,dsquery", rendering: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enabled, _ := tc.config.categoryReport()
			require.Equal(t, tc.active, slices.Contains(enabled, "dsquery"))
			require.Equal(t, tc.active, strings.Contains(tc.config.buildInstructions(), "query_datasource"))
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
		{"read only", disabledTools{enabledTools: "prometheus,rendering,dsquery", write: true}, false},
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

// Consume escape sequences together so an escaped delimiter stays inside the URI.
const escapedChar = `\\(?:\r\n|(?s:.))`

var pageResourceURI = regexp.MustCompile(
	`'ui://(?:[^'\s<>\\]|` + escapedChar + `)+'|` +
		`"ui://(?:[^"\s<>\\]|` + escapedChar + `)+"|` +
		"`ui://(?:[^`\\s<>\\\\]|" + escapedChar + ")+`|" +
		"ui://[^\"`\\s<>\\\\]+")

// Keep consecutive UTF-16 escapes together so JSON decoding combines surrogate pairs.
var jsStringEscape = regexp.MustCompile(`(?:\\u[[:xdigit:]]{4})+|\\(?:u\{[[:xdigit:]]+\}|x[[:xdigit:]]{2})|` + escapedChar)

func decodeJSEscape(escape string) string {
	switch escape {
	case `\0`:
		return "\x00"
	case `\v`:
		return "\v"
	case "\\\n", "\\\r", "\\\r\n", "\\\u2028", "\\\u2029":
		return "" // JS line continuation
	}
	if strings.HasPrefix(escape, `\u{`) {
		code, _ := strconv.ParseUint(escape[3:len(escape)-1], 16, 32)
		return string(rune(code))
	}
	if strings.HasPrefix(escape, `\x`) && len(escape) == 4 {
		escape = `\u00` + escape[2:]
	}
	var decoded string
	if json.Unmarshal([]byte(`"`+escape+`"`), &decoded) == nil {
		return decoded
	}
	return escape[1:] // JS identity escape, e.g. \' or \`
}

func literalResourceURIs(text string) []string {
	uris := pageResourceURI.FindAllString(text, -1)
	for i, uri := range uris {
		switch uri[0] {
		case '\'', '"', '`':
			uris[i] = jsStringEscape.ReplaceAllStringFunc(uri[1:len(uri)-1], decodeJSEscape)
		}
	}
	return uris
}

func pageResourceURIs(body string) []string {
	var uris []string
	z := html.NewTokenizer(strings.NewReader(body))
	for tt := z.Next(); tt != html.ErrorToken; tt = z.Next() {
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			for _, attr := range z.Token().Attr {
				// A URI-valued attribute reaches the App with HTML character references resolved.
				value := strings.TrimSpace(attr.Val)
				if strings.HasPrefix(value, "ui://") && !strings.ContainsFunc(value, unicode.IsSpace) {
					uris = append(uris, value)
				} else {
					uris = append(uris, literalResourceURIs(value)...)
				}
			}
		case html.TextToken, html.CommentToken:
			// The tokenizer preserves character references inside script text.
			uris = append(uris, literalResourceURIs(string(z.Text()))...)
		}
	}
	return uris
}

func checkPageResourceDeclarations(page string, uris []string, declared, nonReads map[string]bool) error {
	for _, uri := range uris {
		if !declared[uri] && !nonReads[uri] {
			return fmt.Errorf("%s reads %q but no tool declares it in _meta.ui.resourceUri", page, uri)
		}
	}
	return nil
}

func TestAppPageResourceDeclarations(t *testing.T) {
	ctx := t.Context()
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ServerOptions{PageSize: 10})
	config := disabledTools{enabledTools: strings.Join(tools.CategoryNames(), ",")}
	config.processTools(s)
	mcpgrafana.RegisterAppResources(s)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() { _ = s.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Extensions: map[string]any{mcpgrafana.AppsExtensionID: map[string]any{}}},
	})
	session, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })

	declared := map[string]bool{}
	for tool, err := range session.Tools(ctx, nil) {
		require.NoError(t, err)
		ui, _ := tool.Meta["ui"].(map[string]any)
		if uri, ok := ui["resourceUri"].(string); ok {
			declared[uri] = true
		}
	}

	// Only list literal URIs here if the page does not read them.
	nonReads := map[string]bool{}
	for _, page := range []string{mcpgrafana.GrafanaAppResourceURI, mcpgrafana.PanelViewerResourceURI} {
		t.Run(page, func(t *testing.T) {
			result, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: page})
			require.NoError(t, err)
			require.Len(t, result.Contents, 1)
			body := result.Contents[0].Text
			require.NotEmpty(t, strings.TrimSpace(body))
			uris := pageResourceURIs(body)
			if page == mcpgrafana.GrafanaAppResourceURI {
				require.NotEmpty(t, uris, "expected the Grafana App to read a UI resource")
			}
			require.NoError(t, checkPageResourceDeclarations(page, uris, declared, nonReads))
		})
	}
}

func TestCheckPageResourceDeclarations(t *testing.T) {
	const page = "viewer.html"
	const chart = "ui://example/chart.js?v=1#main"
	const extra = "ui://example/chart.js?v=2#main"
	declared := map[string]bool{chart: true}
	uri := literalResourceURIs("'" + chart + "'")
	require.NoError(t, checkPageResourceDeclarations(page, uri, declared, nil))

	t.Run("page adds a read", func(t *testing.T) {
		uris := literalResourceURIs("[\"" + chart + "\", `" + extra + "`]")
		err := checkPageResourceDeclarations(page, uris, declared, nil)
		require.ErrorContains(t, err, page)
		require.ErrorContains(t, err, extra)
	})
	t.Run("tool declaration removed", func(t *testing.T) {
		err := checkPageResourceDeclarations(page, uri, nil, nil)
		require.ErrorContains(t, err, page)
		require.ErrorContains(t, err, chart)
	})
	t.Run("non-read literal", func(t *testing.T) {
		require.NoError(t, checkPageResourceDeclarations(page, uri, nil, map[string]bool{chart: true}))
	})
	t.Run("unquoted URI", func(t *testing.T) {
		const link = "ui://example/what's-new"
		require.Equal(t, []string{link}, pageResourceURIs("<p>"+link+"</p>"))
	})
	t.Run("apostrophe in path", func(t *testing.T) {
		const prefix = "ui://example/chart.js"
		const full = prefix + "'preview.js"
		for _, literal := range []string{"`" + full + "`", `"` + full + `"`, `'` + prefix + `\'preview.js'`} {
			uris := literalResourceURIs(literal)
			err := checkPageResourceDeclarations(page, uris, map[string]bool{prefix: true}, nil)
			require.ErrorContains(t, err, page)
			require.ErrorContains(t, err, full)
			require.NoError(t, checkPageResourceDeclarations(page, uris, map[string]bool{full: true}, nil))
		}
	})
	t.Run("static string escapes", func(t *testing.T) {
		const literal = `'ui://example/\x27\u0027\u{27}/\uD83D\uDE00/\\\'end'`
		require.Equal(t, []string{"ui://example/'''/😀/\\'end"}, literalResourceURIs(literal))
		require.Equal(t, []string{"ui://example/next"}, literalResourceURIs("`ui://example/\\\r\nnext`"))
		require.Equal(t, []string{"ui://example/\x00\v"}, literalResourceURIs(`"ui://example/\0\v"`))
	})
	t.Run("HTML attributes and script text", func(t *testing.T) {
		const source = "ui://example/view?theme=dark&amp;tab=2"
		const decoded = "ui://example/view?theme=dark&tab=2"
		attr := `<div data-uri="` + source + `"></div>`
		script := `<script>const uri = "` + source + `";</script>`
		uris := pageResourceURIs(attr)
		err := checkPageResourceDeclarations(page, uris, map[string]bool{source: true}, nil)
		require.ErrorContains(t, err, page)
		require.ErrorContains(t, err, decoded)
		require.NoError(t, checkPageResourceDeclarations(page, uris, map[string]bool{decoded: true}, nil))
		require.Equal(t, []string{decoded, source}, pageResourceURIs(attr+script))
		require.Equal(t, []string{decoded, chart}, pageResourceURIs(`<div data-uris="`+source+` `+chart+`"></div>`))
		require.Equal(t, []string{`ui://example/it's-here`}, pageResourceURIs(`<img data-uri="ui://example/it&#39;s-here"/>`))
	})
}
