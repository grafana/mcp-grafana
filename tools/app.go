package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/invopop/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type renderAppParams struct {
	ToolName  string         `json:"toolName" jsonschema:"required,description=The query tool whose result to display"`
	Arguments map[string]any `json:"arguments" jsonschema:"required,description=Inputs for the selected query tool: the schema whose title is toolName"`
}

const (
	maxAppNotes     = 5
	maxAppNoteChars = 200
)

// appNoter is implemented by a source's structured content to tell the model
// facts it cannot read from the view, such as a failed query.
type appNoter interface {
	AppNotes() []string
}

// appChartLiner is implemented by a source's structured content to tell the model the chart that the source drew
// (tool.46). The chart line is not a note: it is not cut, and maxAppNotes does not count it.
type appChartLiner interface {
	AppChartLine() string
}

// appDataLiner is a result with data lines (tool.53).
type appDataLiner interface {
	AppDataLines() []string
}

// appText is the text line of the tool result, then the chart line, the data lines, the debug lines and the notes of
// the source (tool.28, tool.30, tool.46, tool.53, tool.60). The view draws after the result, so the line does not say that it drew (#1655).
func appText(toolName string, content any, debug []string) string {
	text := fmt.Sprintf("Sent the %s result to the Grafana App. The view draws after this result.", toolName)
	if liner, ok := content.(appChartLiner); ok {
		text += "\n" + liner.AppChartLine()
	}
	if liner, ok := content.(appDataLiner); ok {
		for _, line := range liner.AppDataLines() {
			text += "\n" + line
		}
	}
	for _, line := range debug {
		text += "\n" + line
	}
	noter, ok := content.(appNoter)
	if !ok {
		return text
	}
	var notes []string
	for _, note := range noter.AppNotes() {
		note = strings.Join(strings.Fields(note), " ")
		if note == "" {
			continue
		}
		if runes := []rune(note); len(runes) > maxAppNoteChars {
			note = string(runes[:maxAppNoteChars-1]) + "…"
		}
		notes = append(notes, note)
	}
	if hidden := len(notes) - maxAppNotes; hidden > 0 {
		notes = append(notes[:maxAppNotes], fmt.Sprintf("… %d more not shown", hidden))
	}
	return strings.Join(append([]string{text}, notes...), "\n")
}

// AddAppTool registers one explicit viewer for the supplied enabled query tools.
// Sources retain ownership of their input contracts, execution and permissions.
// Passing QueryPrometheus panics. Register it directly for analysis and use QueryDatasource for charts.
func AddAppTool(s *mcp.Server, sources ...mcpgrafana.Tool) {
	if len(sources) == 0 {
		return
	}
	tool := newAppTool(sources...)
	tool.Register(s)
	if readsVizRenderer(sources) {
		mcpgrafana.RegisterVizRendererTool(s)
		GetChartOptions.Register(s)
	}
}

// readsVizRenderer reports whether the App draws one of the sources with the viz Renderer. Only query_datasource
// does, so only then does the server need the tool that declares the Renderer (#1654).
func readsVizRenderer(sources []mcpgrafana.Tool) bool {
	return slices.ContainsFunc(sources, func(source mcpgrafana.Tool) bool {
		return source.Tool.Name == QueryDatasource.Tool.Name
	})
}

const appToolName = "render_grafana_app"

// The tool list advertises the datasource chart schema on demand.
// It is in the description of toolName: some hosts drop the anyOf of arguments from the schema that the model gets.
const datasourceChartHint = ". For the datasource chart schema, use toolName query_datasource with empty arguments."

// Advertise interactive datasource charts only when query_datasource is available.
const datasourceChartDescription = "Use toolName query_datasource for interactive Grafana datasource charts in Grafana Beyond."

// schemaAnswerMarker is in the text of the schema answer. The App reads it to tell that answer from a failed query
// (SCHEMA_ANSWER in ui/mcp-apps/app/appHostState.ts), so the two must stay the same.
const schemaAnswerMarker = "Schema of arguments:"

// schemaOnRequest reports whether render_grafana_app lists source by name only, and gives its schema as the answer
// to a call with no arguments.
func schemaOnRequest(source mcpgrafana.Tool) bool {
	return source.Tool.Name == QueryDatasource.Tool.Name
}

func newAppTool(sources ...mcpgrafana.Tool) mcpgrafana.Tool {
	var names []any
	var schemas []*jsonschema.Schema
	var permissions []string
	// A source whose queries can mutate data makes the viewer mutating too.
	readOnly := true
	for _, source := range sources {
		if source.Tool.Name == "query_prometheus" {
			panic("query_prometheus is no longer a Grafana App source; use QueryDatasource for charts")
		}
		if a := source.Tool.Annotations; a == nil || !a.ReadOnlyHint {
			readOnly = false
		}
		names = append(names, source.Tool.Name)
		schema := new(jsonschema.Schema)
		if err := json.Unmarshal(source.Tool.InputSchema.(json.RawMessage), schema); err != nil {
			panic(fmt.Errorf("read app source schema: %w", err))
		}
		// The source is not in tools/list, so its branch carries its name and description.
		schema.Title = source.Tool.Name
		schema.Description = source.Tool.Description
		if schemaOnRequest(source) {
			schema = &jsonschema.Schema{Type: "object", Title: source.Tool.Name}
		}
		schemas = append(schemas, schema)
		required, _ := mcpgrafana.ToolRequiredPermissions(source.Tool)
		for _, permission := range required {
			if !slices.Contains(permissions, permission) {
				permissions = append(permissions, permission)
			}
		}
	}
	tool := mcpgrafana.MustTool(
		appToolName,
		"Run a query tool and display its result in the interactive Grafana App. Use for an explicit visualization request; call the query tool directly for analysis. Supply the selected tool's inputs in arguments. The view is derived from the returned data.",
		func(ctx context.Context, args renderAppParams) (*mcp.CallToolResult, error) {
			for _, source := range sources {
				if source.Tool.Name != args.ToolName {
					continue
				}
				if _, nested := args.Arguments["orgId"]; nested {
					return nil, fmt.Errorf("orgId belongs on render_grafana_app, outside arguments")
				}
				// Only a call with no arguments asks for the schema. Any other call gets the short error of the source.
				if schemaOnRequest(source) && len(args.Arguments) == 0 {
					return mcpgrafana.NewToolResultError(fmt.Sprintf(
						"%s\n%s %s\nCall render_grafana_app again with toolName %q and arguments of this schema.",
						source.Tool.Description, schemaAnswerMarker, source.Tool.InputSchema, source.Tool.Name)), nil
				}
				body, err := json.Marshal(args.Arguments)
				if err != nil {
					return nil, fmt.Errorf("marshal app query arguments: %w", err)
				}
				// The Source writes to the log only if its arguments ask for it (tool.59).
				sourceCtx, log := withVizDebugLog(ctx)
				result, err := source.Handler(sourceCtx, &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
					Name: args.ToolName, Arguments: body,
				}})
				if err == nil && result.IsError {
					// The debug lines of a tool error are a second text item, so the first stays the code and message (tool.64).
					if lines := log.lines(); len(lines) > 0 {
						withLines := *result
						withLines.Content = append(slices.Clone(result.Content), &mcp.TextContent{Text: strings.Join(lines, "\n")})
						return &withLines, nil
					}
				}
				if err != nil || result.IsError {
					return result, err
				}
				if result.StructuredContent == nil {
					return nil, fmt.Errorf("result too large or unsupported for the interactive view; use %s directly", args.ToolName)
				}
				view := *result
				view.Content = []mcp.Content{&mcp.TextContent{Text: appText(args.ToolName, result.StructuredContent, log.lines())}}
				// The host replays this result when it remounts the App, so the id is the key of the saved view state.
				view.Meta = mcp.Meta{"viewUUID": uuid.NewString()}
				maps.Copy(view.Meta, result.Meta)
				return &view, nil
			}
			return nil, fmt.Errorf("tool %q is not an enabled app source", args.ToolName)
		},
		func(tool *mcp.Tool) {
			var schema jsonschema.Schema
			if err := json.Unmarshal(tool.InputSchema.(json.RawMessage), &schema); err != nil {
				panic(err)
			}
			toolName, _ := schema.Properties.Get("toolName")
			toolName.Enum = names
			if slices.ContainsFunc(sources, schemaOnRequest) {
				toolName.Description += datasourceChartHint
				tool.Description += " " + datasourceChartDescription
			}
			arguments, _ := schema.Properties.Get("arguments")
			arguments.AnyOf = schemas
			body, err := json.Marshal(schema)
			if err != nil {
				panic(err)
			}
			tool.InputSchema = json.RawMessage(body)
		},
		mcpgrafana.WithUIResource(mcpgrafana.GrafanaAppResourceURI),
		mcpgrafana.WithTitleAnnotation("Show Grafana App"),
		mcpgrafana.WithIdempotentHintAnnotation(true),
		mcpgrafana.WithReadOnlyHintAnnotation(readOnly),
		mcpgrafana.WithDestructiveHintAnnotation(!readOnly),
		mcpgrafana.WithOpenWorldHintAnnotation(false),
		mcpgrafana.RequiresPermissions(permissions...),
	)
	tool.Handler = requireAppHost(tool.Handler)
	return tool
}

// appsExtensionID is the client capability of MCP Apps (EXTENSION_ID of ext-apps).
const appsExtensionID = mcpgrafana.AppsExtensionID

// requireAppHost refuses a call from a client that cannot show the App, before the query runs, so the view data
// does not reach the model as the tool result. Unknown capabilities, as in a stateless request of an older
// protocol, keep the view.
func requireAppHost(next mcp.ToolHandler) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if caps := req.ClientCapabilities(); caps != nil {
			if _, ok := caps.Extensions[appsExtensionID]; !ok {
				return mcpgrafana.NewToolResultError("this client does not display MCP Apps, so render_grafana_app cannot show a view; call a query tool directly for the data"), nil
			}
		}
		return next(ctx, req)
	}
}
