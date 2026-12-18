//go:build unit
// +build unit

package mcpgrafana

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type embeddedTimeParams struct {
	StartRFC3339 string `json:"start_rfc_3339,omitempty"`
	EndRFC3339   string `json:"end_rfc_3339,omitempty"`
}

type unknownArgsParams struct {
	embeddedTimeParams
	DataSourceUID string `json:"data_source_uid" jsonschema:"required"`
	Hidden        string `json:"-"`
}

func unknownArgsHandler(ctx context.Context, params unknownArgsParams) (string, error) {
	return "ok", nil
}

func TestUnknownArguments(t *testing.T) {
	properties := map[string]any{"data_source_uid": nil, "start_rfc_3339": nil}

	t.Run("accepts exact and case-insensitive keys", func(t *testing.T) {
		args := map[string]any{"data_source_uid": "x", "START_RFC_3339": "t"}
		assert.Empty(t, unknownArguments(args, properties))
	})

	t.Run("reports typo'd and unknown keys sorted", func(t *testing.T) {
		args := map[string]any{"data_source_uid": "x", "start_rfc3339": "t", "foo": 1}
		assert.Equal(t, []string{"foo", "start_rfc3339"}, unknownArguments(args, properties))
	})

	t.Run("non-object arguments are left to the decode path", func(t *testing.T) {
		assert.Empty(t, unknownArguments("not an object", properties))
		assert.Empty(t, unknownArguments(nil, properties))
	})

	t.Run("error message names the keys and lists valid arguments", func(t *testing.T) {
		msg := unknownArgumentsError([]string{"start_rfc3339"}, properties)
		assert.Contains(t, msg, `unknown argument "start_rfc3339"`)
		assert.Contains(t, msg, "valid arguments: data_source_uid, start_rfc_3339")
	})
}

func TestConvertToolRejectsUnknownArguments(t *testing.T) {
	_, handler, err := ConvertTool("test_tool", "A test tool", testToolHandler)
	require.NoError(t, err)
	ctx := context.Background()

	t.Run("typo'd argument returns tool error listing valid arguments", func(t *testing.T) {
		request := newCallToolRequest("test_tool", map[string]any{
			"name":    "test",
			"value":   65,
			"optionl": true,
		})
		result, err := handler(ctx, request)
		require.NoError(t, err)
		require.NotNil(t, result)
		assert.True(t, result.IsError)
		text, ok := result.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		assert.Contains(t, text.Text, `unknown argument "optionl"`)
		assert.Contains(t, text.Text, "valid arguments: name, optional, value")
	})

	t.Run("valid arguments still succeed", func(t *testing.T) {
		request := newCallToolRequest("test_tool", map[string]any{"name": "test", "value": 65})
		result, err := handler(ctx, request)
		require.NoError(t, err)
		assert.False(t, result.IsError)
	})

	t.Run("empty-params tool rejects any argument", func(t *testing.T) {
		_, emptyHandler, err := ConvertTool("empty", "description", emptyToolHandler)
		require.NoError(t, err)
		request := newCallToolRequest("empty", map[string]any{"foo": "bar"})
		result, err := emptyHandler(ctx, request)
		require.NoError(t, err)
		assert.True(t, result.IsError)
		text, ok := result.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		assert.Contains(t, text.Text, "this tool takes no arguments")
	})

	t.Run("nil arguments succeed", func(t *testing.T) {
		_, emptyHandler, err := ConvertTool("empty", "description", emptyToolHandler)
		require.NoError(t, err)
		request := newCallToolRequest("empty", nil)
		result, err := emptyHandler(ctx, request)
		require.NoError(t, err)
		assert.False(t, result.IsError)
	})
}

func TestConvertToolKnownArgumentsMatchSchema(t *testing.T) {
	// The known-args check must accept exactly what the generated schema
	// declares — including fields promoted from embedded structs — so that no
	// call valid per the advertised schema starts failing.
	tool, handler, err := ConvertTool("embedded", "description", unknownArgsHandler)
	require.NoError(t, err)

	var schema map[string]any
	require.NoError(t, json.Unmarshal(inputSchemaBytes(t, tool), &schema))
	props, ok := schema["properties"].(map[string]any)
	require.True(t, ok)
	assert.Contains(t, props, "start_rfc_3339")
	assert.Contains(t, props, "end_rfc_3339")
	assert.Contains(t, props, "data_source_uid")
	assert.NotContains(t, props, "Hidden")

	ctx := context.Background()
	args := map[string]any{"data_source_uid": "x"}
	for name := range props {
		args[name] = "y"
	}
	result, err := handler(ctx, newCallToolRequest("embedded", args))
	require.NoError(t, err)
	assert.False(t, result.IsError, "every schema-declared property must pass the unknown-args check")

	result, err = handler(ctx, newCallToolRequest("embedded", map[string]any{"data_source_uid": "x", "begin_rfc_3339": "now"}))
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.True(t, result.IsError)

	// A respelling of a declared property is resolved rather than rejected.
	result, err = handler(ctx, newCallToolRequest("embedded", map[string]any{"data_source_uid": "x", "start_rfc3339": "now"}))
	require.NoError(t, err)
	assert.False(t, result.IsError)
}

func TestResolveArgumentAliases(t *testing.T) {
	props := func(names ...string) map[string]any {
		m := make(map[string]any, len(names))
		for _, n := range names {
			m[n] = nil
		}
		return m
	}
	tempoTrace := props("datasourceUid", "end", "focus_span_id", "start", "trace_id")
	tempoSearch := props("datasourceUid", "end", "limit", "query", "spss", "start")
	tempoValues := props("datasourceUid", "end", "filter-query", "name", "start")
	lokiLogs := props("datasourceUid", "direction", "endRfc3339", "format", "limit", "logql", "queryType", "startRfc3339", "stepSeconds")
	lokiValues := props("datasourceUid", "endRfc3339", "labelName", "matcher", "startRfc3339")
	promValues := props("datasourceUid", "endRfc3339", "labelName", "limit", "matches", "projectName", "startRfc3339")
	promQuery := props("datasourceUid", "endTime", "expr", "projectName", "queryType", "startTime", "stepSeconds")

	for _, tc := range []struct {
		name  string
		props map[string]any
		args  []string
		want  []string // sorted argument names after resolution
	}{
		// Every alias below was sent by a model in an observability benchmark.
		{"traceId", tempoTrace, []string{"traceId"}, []string{"trace_id"}},
		{"traceID", tempoTrace, []string{"traceID", "datasourceUid"}, []string{"datasourceUid", "trace_id"}},
		{"traceql", tempoSearch, []string{"traceql"}, []string{"query"}},
		{"filter-query on search", tempoSearch, []string{"filter-query"}, []string{"query"}},
		{"Rfc3339 on tempo", tempoSearch, []string{"startRfc3339", "endRfc3339"}, []string{"end", "start"}},
		{"attributeName", tempoValues, []string{"attributeName"}, []string{"name"}},
		{"attribute", tempoValues, []string{"attribute"}, []string{"name"}},
		{"startTime on loki", lokiLogs, []string{"startTime", "endTime"}, []string{"endRfc3339", "startRfc3339"}},
		{"query_type", lokiLogs, []string{"query_type"}, []string{"queryType"}},
		{"expr on loki", lokiLogs, []string{"expr"}, []string{"logql"}},
		{"step is not stepSeconds", lokiLogs, []string{"step"}, []string{"step"}},
		{"label", lokiValues, []string{"label"}, []string{"labelName"}},
		{"name", lokiValues, []string{"name"}, []string{"labelName"}},
		{"metric", promValues, []string{"metric"}, []string{"matches"}},
		{"metricName", promValues, []string{"metricName"}, []string{"matches"}},
		{"metricMatch", promValues, []string{"metricMatch"}, []string{"matches"}},
		{"path", props("endpoint", "headers", "jq", "method"), []string{"path"}, []string{"endpoint"}},
		{"nameRegex", props("datasourceUid", "regex", "limit"), []string{"nameRegex"}, []string{"regex"}},
		{"Rfc3339 on prometheus query", promQuery, []string{"startRfc3339", "query"}, []string{"expr", "startTime"}},
		{"datasource_uid", promQuery, []string{"datasource_uid"}, []string{"datasourceUid"}},
		{"datasourceUID", promQuery, []string{"datasourceUID"}, []string{"datasourceUID"}}, // case-only: decoded as is
		{"uid is not datasourceUid", promQuery, []string{"uid"}, []string{"uid"}},
		{"datasource", promQuery, []string{"datasource"}, []string{"datasourceUid"}},
		{"from and to", tempoSearch, []string{"from", "to"}, []string{"end", "start"}},

		// Left alone for the unknown-argument check.
		{"unrelated", tempoSearch, []string{"foo"}, []string{"foo"}},
		{"metric is not a Loki stream selector", lokiValues, []string{"metric"}, []string{"metric"}},
		{"target already set", tempoTrace, []string{"trace_id", "traceId"}, []string{"traceId", "trace_id"}},
		{"two guesses for one property", tempoTrace, []string{"traceId", "id"}, []string{"id", "traceId"}},
		{"ambiguous target", props("start", "startTime"), []string{"from"}, []string{"from"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := map[string]any{}
			for _, a := range tc.args {
				args[a] = "v"
			}
			resolveArgumentAliases(args, tc.props)
			got := make([]string, 0, len(args))
			for k := range args {
				got = append(got, k)
			}
			assert.ElementsMatch(t, tc.want, got)
		})
	}
}

func TestConvertToolAcceptsArgumentAliases(t *testing.T) {
	type params struct {
		TraceID string   `json:"trace_id"`
		Start   string   `json:"start"`
		Tags    []string `json:"tags"`
		Big     int64    `json:"big"`
	}
	var got params
	_, handler, err := ConvertTool("alias_tool", "d", func(ctx context.Context, p params) (string, error) {
		got = p
		return "ok", nil
	})
	require.NoError(t, err)

	request := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name:      "alias_tool",
		Arguments: json.RawMessage(`{"traceId":"abc","startRfc3339":"now-1h","tags":"x","big":9007199254740993}`),
	}}
	result, err := handler(context.Background(), request)
	require.NoError(t, err)
	require.False(t, result.IsError, "%v", result.Content)
	assert.Equal(t, params{TraceID: "abc", Start: "now-1h", Tags: []string{"x"}, Big: 9007199254740993}, got)
}
