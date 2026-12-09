package mcpgrafana

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newFakeClock() *fakeClock               { return &fakeClock{t: time.Unix(1_700_000_000, 0)} }
func (c *fakeClock) reporter(n func(context.Context, *mcp.ProgressNotificationParams) error) *ProgressReporter {
	return &ProgressReporter{token: "tok", notify: n, now: c.now}
}

func TestProgressReporter_NilIsNoop(t *testing.T) {
	var p *ProgressReporter
	p.Report(context.Background(), "nothing")
	assert.Nil(t, ProgressFromContext(context.Background()))
}

func TestWithProgress_NoTokenNoReporter(t *testing.T) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "x"}}
	assert.Nil(t, ProgressFromContext(WithProgress(context.Background(), req)))
	assert.Nil(t, ProgressFromContext(WithProgress(context.Background(), nil)))
}

func TestProgressReporter_RateLimitAndIncreasing(t *testing.T) {
	clock := newFakeClock()
	var sent []*mcp.ProgressNotificationParams
	p := clock.reporter(func(_ context.Context, params *mcp.ProgressNotificationParams) error {
		sent = append(sent, params)
		return nil
	})
	ctx := context.Background()

	p.Report(ctx, "one")
	p.Report(ctx, "dropped")
	clock.advance(progressMinInterval)
	p.Report(ctx, "three")

	require.Len(t, sent, 2)
	assert.Equal(t, "tok", sent[0].ProgressToken)
	assert.Equal(t, "one", sent[0].Message)
	assert.Equal(t, float64(1), sent[0].Progress)
	assert.Equal(t, "three", sent[1].Message)
	assert.Equal(t, float64(3), sent[1].Progress)
	assert.Zero(t, sent[1].Total)
}

func TestProgressReporter_SendErrorIsDropped(t *testing.T) {
	clock := newFakeClock()
	calls := 0
	p := clock.reporter(func(context.Context, *mcp.ProgressNotificationParams) error {
		calls++
		return errors.New("closed")
	})
	assert.NotPanics(t, func() { p.Report(context.Background(), "x") })
	assert.Equal(t, 1, calls)
}

type progressTestParams struct {
	Steps int `json:"steps"`
}

func TestProgress_EndToEnd(t *testing.T) {
	tool := MustTool("slow_tool", "reports progress",
		func(ctx context.Context, args progressTestParams) (string, error) {
			for range args.Steps {
				ProgressFromContext(ctx).Report(ctx, "working")
			}
			return "done", nil
		})
	s := mcp.NewServer(&mcp.Implementation{Name: "server", Version: "0"}, nil)
	tool.Register(s)

	var mu sync.Mutex
	var got []*mcp.ProgressNotificationParams
	received := make(chan struct{}, 10)
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			mu.Lock()
			got = append(got, req.Params)
			mu.Unlock()
			received <- struct{}{}
		},
	})

	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := s.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := client.Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })

	// Without a token nothing is sent.
	_, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "slow_tool", Arguments: map[string]any{"steps": 3}})
	require.NoError(t, err)

	// With a token the first report is sent; the next two fall in the rate limit.
	params := &mcp.CallToolParams{Name: "slow_tool", Arguments: map[string]any{"steps": 3}}
	params.SetProgressToken("call-1")
	_, err = cs.CallTool(ctx, params)
	require.NoError(t, err)

	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("no progress notification received")
	}
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, got, 1)
	assert.Equal(t, "call-1", got[0].ProgressToken)
	assert.Equal(t, float64(1), got[0].Progress)
	assert.Equal(t, "working", got[0].Message)
}
