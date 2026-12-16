package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

type progressHTTPParams struct{}

// progressOverHTTP calls a tool that reports progress through a streamable
// HTTP handler and returns how many notifications reached the client.
func progressOverHTTP(t *testing.T, opts *mcp.StreamableHTTPOptions) int {
	t.Helper()
	tool := mcpgrafana.MustTool("slow_tool", "reports progress",
		func(ctx context.Context, _ progressHTTPParams) (string, error) {
			mcpgrafana.ProgressFromContext(ctx).Report(ctx, "working")
			return "done", nil
		})
	s := mcp.NewServer(&mcp.Implementation{Name: "server", Version: "0"}, nil)
	tool.Register(s)
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, opts))
	t.Cleanup(srv.Close)

	got := make(chan struct{}, 10)
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(context.Context, *mcp.ProgressNotificationClientRequest) { got <- struct{}{} },
	})
	ctx := context.Background()
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })

	params := &mcp.CallToolParams{Name: "slow_tool", Arguments: map[string]any{}}
	params.SetProgressToken("call-1")
	_, err = cs.CallTool(ctx, params)
	require.NoError(t, err)

	// The handler can run after CallTool returns, so wait before counting.
	n := 0
	for {
		select {
		case <-got:
			n++
		case <-time.After(time.Second):
			return n
		}
	}
}

func TestStreamableHTTPProgress(t *testing.T) {
	t.Run("server options drop progress", func(t *testing.T) {
		require.Zero(t, progressOverHTTP(t, streamableHTTPOptions(false)),
			"progress now reaches streamable-http clients; update the README note")
	})
	t.Run("event stream responses deliver progress", func(t *testing.T) {
		opts := streamableHTTPOptions(false)
		opts.JSONResponse = false
		require.Equal(t, 1, progressOverHTTP(t, opts))
	})
}
