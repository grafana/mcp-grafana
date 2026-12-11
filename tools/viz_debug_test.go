//go:build unit

package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type debugSourceArgs struct {
	Debug bool `json:"debug,omitempty"`
	Fail  bool `json:"fail,omitempty"`
}

// debugSource is a Source that writes entries of its own, then gives a tool result with a note, or a tool error.
func debugSource(entries int) mcpgrafana.Tool {
	tool := mcpgrafana.MustTool("debug_source", "Test source.",
		func(ctx context.Context, args debugSourceArgs) (*mcp.CallToolResult, error) {
			log := vizDebugLogFrom(ctx)
			for i := range entries {
				log.add("debug", "step", "n", fmt.Sprint(i))
			}
			log.add("info", strings.Repeat("x", maxDebugLineChars))
			if args.Fail {
				return dsToolError("type-mismatch", "sankey needs source, target and value fields."), nil
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "{}"}},
				StructuredContent: notedContent{Notes: []string{"Query B failed: bad"}},
			}, nil
		})
	tool.Handler = withVizDebug(tool.Handler)
	return tool
}

func callDebugSource(t *testing.T, source mcpgrafana.Tool, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	c := appSession(t, t.Context(), source)
	view, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: "render_grafana_app", Arguments: map[string]any{
		"toolName": "debug_source", "arguments": args,
	}})
	require.NoError(t, err)
	return view
}

func TestAppAddsDebugLinesAfterTheChartLineAndBeforeTheNotes(t *testing.T) {
	view := callDebugSource(t, debugSource(30), map[string]any{"debug": true})
	require.False(t, view.IsError)
	require.Len(t, view.Content, 1)
	lines := strings.Split(view.Content[0].(*mcp.TextContent).Text, "\n")
	// tool.60: the text line, the debug lines, then the notes.
	require.Len(t, lines, 1+maxDebugLines+1)
	assert.Equal(t, "Query B failed: bad", lines[len(lines)-1])
	debug := lines[1 : 1+maxDebugLines]
	// tool.63: the oldest entries go first, and a long entry is cut with … as its last character.
	assert.NotContains(t, strings.Join(debug, "\n"), "n=0 ")
	assert.Contains(t, debug[len(debug)-1], "msg=\"tool result\"")
	long := debug[len(debug)-2]
	assert.Equal(t, maxDebugLineChars, utf8.RuneCountInString(long))
	assert.True(t, strings.HasSuffix(long, "…"))
	for _, line := range debug {
		assert.Regexp(t, debugLinePrefix, line)
	}
}

func TestAppGivesDebugLinesOfAToolErrorAsASecondTextItem(t *testing.T) {
	view := callDebugSource(t, debugSource(1), map[string]any{"debug": true, "fail": true})
	require.True(t, view.IsError)
	require.Len(t, view.Content, 2)
	// tool.64: the first text item is the tool error with no change.
	assert.Equal(t, "type-mismatch: sankey needs source, target and value fields.", view.Content[0].(*mcp.TextContent).Text)
	debug := view.Content[1].(*mcp.TextContent).Text
	assert.Contains(t, debug, `msg="tool error" code=type-mismatch`)
	for _, line := range strings.Split(debug, "\n") {
		assert.Regexp(t, debugLinePrefix, line)
	}
}

func TestAppGivesNoDebugLinesWithoutDebugTrue(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"no debug":    {},
		"debug false": {"debug": false},
	} {
		t.Run(name, func(t *testing.T) {
			view := callDebugSource(t, debugSource(1), args)
			require.Len(t, view.Content, 1)
			assert.Equal(t, []string{
				"Sent the debug_source result to the Grafana App. The view draws after this result.",
				"Query B failed: bad",
			}, strings.Split(view.Content[0].(*mcp.TextContent).Text, "\n"))

			args["fail"] = true
			failed := callDebugSource(t, debugSource(1), args)
			require.True(t, failed.IsError)
			assert.Len(t, failed.Content, 1)
		})
	}

	// tool.64: arguments that do not validate get debug lines only if debug is the boolean true.
	invalid := callDebugSource(t, debugSource(1), map[string]any{"debug": "true"})
	require.True(t, invalid.IsError)
	assert.Len(t, invalid.Content, 1)
}
