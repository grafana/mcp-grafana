package mcpgrafana

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	appMIMEType            = "text/html;profile=mcp-app"
	PanelViewerResourceURI = "ui://mcp-grafana/panel-viewer.html"

	// UIContentKindDeeplink is the `_meta.ui.kind` value for a Grafana deeplink.
	UIContentKindDeeplink = "deeplink"
)

// WithUIResource attaches a _meta.ui.resourceUri to a tool definition,
// linking it to an MCP App HTML resource for inline rendering.
func WithUIResource(resourceURI string) ToolOption {
	return func(t *mcp.Tool) {
		if t.Meta == nil {
			t.Meta = mcp.Meta{}
		}
		t.Meta["ui"] = map[string]any{
			"resourceUri": resourceURI,
		}
	}
}

// WithAppOnlyVisibility sets _meta.ui.visibility to ["app"], so a host of MCP Apps keeps the tool for the App and
// out of the model's tool list. tools/list leaves the tool out for a client that cannot show MCP Apps, when the
// server has the viz Renderer tool (RegisterVizRendererTool).
func WithAppOnlyVisibility() ToolOption {
	return func(t *mcp.Tool) {
		if t.Meta == nil {
			t.Meta = mcp.Meta{}
		}
		t.Meta["ui"] = map[string]any{"visibility": []string{"app"}}
	}
}

// appOnly reports whether a tool is for the App alone.
func appOnly(t *mcp.Tool) bool {
	ui, _ := t.Meta["ui"].(map[string]any)
	visibility, _ := ui["visibility"].([]string)
	return len(visibility) == 1 && visibility[0] == "app"
}

// NewUIContentMeta builds an mcp.Meta that sets `_meta.ui.kind = kind`
// on a tool-result content item. Use the UIContentKind* constants.
func NewUIContentMeta(kind string) mcp.Meta {
	return mcp.Meta{
		"ui": map[string]any{
			"kind": kind,
		},
	}
}

// RegisterAppResources registers MCP App UI resources with the server.
func RegisterAppResources(s *mcp.Server) {
	RegisterGrafanaAppResource(s)
	s.AddResource(
		&mcp.Resource{
			Meta:        panelViewerAppMetadata(),
			URI:         PanelViewerResourceURI,
			Name:        "Panel Viewer",
			Description: "Interactive HTML viewer for Grafana panel images",
			MIMEType:    appMIMEType,
		},
		func(_ context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{
					{
						Meta:     panelViewerAppMetadata(),
						URI:      PanelViewerResourceURI,
						MIMEType: appMIMEType,
						Text:     panelViewerAppHTML,
					},
				},
			}, nil
		},
	)
}

func panelViewerAppMetadata() mcp.Meta {
	return mcp.Meta{"ui": map[string]any{"csp": map[string]any{
		"connectDomains": []string{}, "resourceDomains": []string{"data:"},
	}}}
}
