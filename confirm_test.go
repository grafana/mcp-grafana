package mcpgrafana

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	legacyProtocol = "2025-11-25"
	modernProtocol = "2026-07-28"
)

type confirmTestParams struct {
	UID string `json:"uid" jsonschema:"description=UID"`
}

func enableConfirmDestructive(t *testing.T) {
	t.Helper()
	ConfirmDestructiveEnabled = true
	t.Cleanup(func() { ConfirmDestructiveEnabled = false })
}

func confirmTestTool(runs *atomic.Int32, opts ...ToolOption) Tool {
	return MustTool("delete_thing", "Delete a thing.", func(_ context.Context, p confirmTestParams) (string, error) {
		runs.Add(1)
		return "deleted " + p.UID, nil
	}, opts...)
}

// answerWith returns an elicitation handler that records the questions.
func answerWith(action string, asked *[]string) func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	return func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		*asked = append(*asked, req.Params.Message)
		return &mcp.ElicitResult{Action: action}, nil
	}
}

func connectConfirmClient(t *testing.T, tool Tool, protocol string, opts *mcp.ClientOptions, mw ...mcp.Middleware) *mcp.ClientSession {
	t.Helper()
	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	tool.Register(s)
	s.AddReceivingMiddleware(mw...)
	ct, st := mcp.NewInMemoryTransports()
	ctx := WithGrafanaConfig(t.Context(), GrafanaConfig{URL: "https://svc:pw-secret@grafana.example.com", OrgID: 7})
	ss, err := s.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, opts).
		Connect(t.Context(), ct, &mcp.ClientSessionOptions{ProtocolVersion: protocol})
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callThing(t *testing.T, cs *mcp.ClientSession) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "delete_thing", Arguments: map[string]any{"uid": "abc"}})
	require.NoError(t, err)
	return res
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.NotEmpty(t, res.Content)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return text.Text
}

func TestConfirmDestructive(t *testing.T) {
	enableConfirmDestructive(t)
	for _, protocol := range []string{legacyProtocol, modernProtocol} {
		for _, tc := range []struct {
			action string
			runs   int32
			want   string
		}{
			{action: "accept", runs: 1, want: "deleted abc"},
			{action: "decline", want: "did not approve"},
			{action: "cancel", want: "did not approve"},
		} {
			t.Run(protocol+"/"+tc.action, func(t *testing.T) {
				var runs atomic.Int32
				var asked []string
				cs := connectConfirmClient(t, confirmTestTool(&runs, WithTitleAnnotation("Delete thing"), WithDestructiveHintAnnotation(true)),
					protocol, &mcp.ClientOptions{ElicitationHandler: answerWith(tc.action, &asked)})

				res := callThing(t, cs)
				assert.Contains(t, resultText(t, res), tc.want)
				assert.Equal(t, tc.runs == 0, res.IsError)
				assert.Equal(t, tc.runs, runs.Load())

				require.Len(t, asked, 1)
				assert.Contains(t, asked[0], "Delete thing (delete_thing)")
				assert.Contains(t, asked[0], "https://grafana.example.com")
				assert.Contains(t, asked[0], "Organization: 7")
				assert.Contains(t, asked[0], `{"uid":"abc"}`)
				assert.NotContains(t, asked[0], "pw-secret")
			})
		}
		t.Run(protocol+"/client cannot ask", func(t *testing.T) {
			var runs atomic.Int32
			cs := connectConfirmClient(t, confirmTestTool(&runs, WithDestructiveHintAnnotation(true)), protocol, nil)
			res := callThing(t, cs)
			assert.True(t, res.IsError)
			assert.Contains(t, resultText(t, res), "does not support form elicitation")
			assert.Zero(t, runs.Load())
		})
	}
}

// The server runs streamable HTTP statelessly. Clients on the older protocol
// then have no channel for the question, so the call must be refused.
func TestConfirmDestructive_StatelessHTTP(t *testing.T) {
	enableConfirmDestructive(t)
	for protocol, wantRuns := range map[string]int32{legacyProtocol: 0, modernProtocol: 1} {
		t.Run(protocol, func(t *testing.T) {
			var runs atomic.Int32
			var asked []string
			s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			tool := confirmTestTool(&runs, WithDestructiveHintAnnotation(true))
			tool.Register(s)
			srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true}))
			t.Cleanup(srv.Close)
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, &mcp.ClientOptions{ElicitationHandler: answerWith("accept", &asked)}).
				Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL}, &mcp.ClientSessionOptions{ProtocolVersion: protocol})
			require.NoError(t, err)
			t.Cleanup(func() { _ = cs.Close() })

			res := callThing(t, cs)
			assert.Equal(t, wantRuns, runs.Load())
			assert.Equal(t, wantRuns == 0, res.IsError)
			assert.Len(t, asked, int(wantRuns))
		})
	}
}

func TestConfirmDestructive_OnlyWhenNeeded(t *testing.T) {
	never := func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return nil, errors.New("must not ask")
	}
	t.Run("off by default", func(t *testing.T) {
		var runs atomic.Int32
		cs := connectConfirmClient(t, confirmTestTool(&runs, WithDestructiveHintAnnotation(true)), modernProtocol, &mcp.ClientOptions{ElicitationHandler: never})
		assert.False(t, callThing(t, cs).IsError)
		assert.EqualValues(t, 1, runs.Load())
	})

	enableConfirmDestructive(t)
	for name, opts := range map[string][]ToolOption{
		"read-only":       {WithReadOnlyHintAnnotation(true)},
		"not destructive": {WithDestructiveHintAnnotation(false)},
	} {
		t.Run(name, func(t *testing.T) {
			var runs atomic.Int32
			cs := connectConfirmClient(t, confirmTestTool(&runs, opts...), modernProtocol, &mcp.ClientOptions{ElicitationHandler: never})
			assert.False(t, callThing(t, cs).IsError)
			assert.EqualValues(t, 1, runs.Load())
		})
	}
	t.Run("exempt call", func(t *testing.T) {
		var runs atomic.Int32
		tool := confirmTestTool(&runs, WithDestructiveHintAnnotation(true)).
			SkipConfirmation(func(args json.RawMessage) bool { return bytes.Contains(args, []byte("abc")) })
		cs := connectConfirmClient(t, tool, modernProtocol, &mcp.ClientOptions{ElicitationHandler: never})
		assert.False(t, callThing(t, cs).IsError)
		assert.EqualValues(t, 1, runs.Load())
	})
	t.Run("no annotations", func(t *testing.T) {
		assert.True(t, mayDestroy(nil), "unannotated tools are destructive by MCP default")
		assert.True(t, mayDestroy(&mcp.ToolAnnotations{}))
	})
}

// An approval must not carry over to a call with other arguments.
func TestConfirmDestructive_AnswerBoundToCall(t *testing.T) {
	enableConfirmDestructive(t)
	var runs atomic.Int32
	cs := connectConfirmClient(t, confirmTestTool(&runs, WithDestructiveHintAnnotation(true)), modernProtocol, &mcp.ClientOptions{
		ElicitationHandler: answerWith("accept", new([]string)),
		MultiRoundTrip:     &mcp.MultiRoundTripOptions{Disabled: true},
	})
	answer := mcp.InputResponseMap{confirmKey("delete_thing", json.RawMessage(`{"uid":"abc"}`)): &mcp.ElicitResult{Action: "accept"}}

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "delete_thing", Arguments: map[string]any{"uid": "other"}, InputResponses: answer})
	require.NoError(t, err)
	assert.True(t, res.NeedsInput())
	assert.Zero(t, runs.Load())

	res, err = cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "delete_thing", Arguments: map[string]any{"uid": "abc"}, InputResponses: answer})
	require.NoError(t, err)
	assert.False(t, res.NeedsInput())
	assert.EqualValues(t, 1, runs.Load())
}

func TestConfirmKey(t *testing.T) {
	key := confirmKey("tool", json.RawMessage(`{"a":1,"b":2}`))
	assert.Equal(t, key, confirmKey("tool", json.RawMessage(`{ "b": 2, "a": 1 }`)), "re-encoded arguments")
	assert.NotEqual(t, key, confirmKey("tool", json.RawMessage(`{"a":1,"b":3}`)))
	assert.NotEqual(t, key, confirmKey("other", json.RawMessage(`{"a":1,"b":2}`)))
	assert.NotEqual(t, confirmKey("tool", json.RawMessage(`{"id":9007199254740993}`)),
		confirmKey("tool", json.RawMessage(`{"id":9007199254740992}`)), "large integers keep their precision")
}

func TestConfirmMessage_LongArguments(t *testing.T) {
	tool := &mcp.Tool{Name: "delete_thing"}
	args, err := json.Marshal(map[string]string{"uid": strings.Repeat("é", maxConfirmArgsLen+50)})
	require.NoError(t, err)
	msg := confirmMessage(t.Context(), tool, args)
	assert.Contains(t, msg, "more characters not shown")
	assert.Less(t, len([]rune(msg)), maxConfirmArgsLen+200)
}

func TestToolCallLog_InputRequired(t *testing.T) {
	var buf bytes.Buffer
	logToolCall(t.Context(), slog.New(slog.NewTextHandler(&buf, nil)),
		&mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "delete_thing"}},
		&mcp.CallToolResult{InputRequests: mcp.InputRequestMap{"k": &mcp.ElicitParams{}}}, nil, 0, identityResult{})
	assert.Contains(t, buf.String(), "result=input_required")
}
