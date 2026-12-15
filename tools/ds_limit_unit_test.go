//go:build unit

package tools

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	mcpgrafana "github.com/grafana/mcp-grafana/v2"
	"github.com/stretchr/testify/require"
)

func TestDatasourceWeights(t *testing.T) {
	var sent map[string]any
	srv := dsQueryGuardServer(t, nil, []map[string]any{{"uid": "primary", "isDefault": true}, {"uid": "default"}}, &sent)
	ctx := dsQueryGuardCtx(srv, false)
	w, err := datasourceWeights(ctx, map[string]any{"queries": []any{
		map[string]any{"datasource": "default"}, map[string]any{}, map[string]any{"datasource": map[string]any{"uid": "primary"}}, map[string]any{"datasource": "b"},
	}})
	require.NoError(t, err)
	require.Equal(t, map[string]int{"primary": 3, "default": 1, "b": 1}, w)
	for _, qs := range []any{nil, []any{"bad"}, []map[string]any{{"datasourceId": 5}}} {
		_, err = datasourceWeights(ctx, map[string]any{"queries": qs})
		require.Error(t, err)
	}
}

func TestDatasourceLimiterDispatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := mcpgrafana.NewDatasourceLimiter(1, false)
		ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{DatasourceLimiter: l})
		q := map[string]any{"datasource": "a"}
		calls := 0
		rd, wr := io.Pipe()
		c := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: 200, Body: rd}, nil
			}
			if calls == 2 {
				return nil, errors.New("test transport failure")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		})}
		send := func(qs ...map[string]any) error {
			_, _, err := doDSQueryRaw(ctx, c, "http://grafana", map[string]any{"queries": qs}, 100)
			return err
		}
		require.ErrorContains(t, send(q, q), "split larger batches")
		require.Zero(t, calls)
		done := make(chan error, 2)
		go func() { done <- send(q) }()
		synctest.Wait()
		require.Equal(t, 1, calls)
		go func() { done <- send(q) }()
		synctest.Wait()
		require.Equal(t, 1, calls)
		require.NoError(t, wr.Close())
		synctest.Wait()
		require.Len(t, done, 2)
		err := errors.Join(<-done, <-done)
		require.ErrorContains(t, err, "test transport failure")
		require.NoError(t, send(q))
		require.Equal(t, 3, calls)
	})
}

func TestDatasourceLimiterRejectBeforeDispatch(t *testing.T) {
	l := mcpgrafana.NewDatasourceLimiter(1, true)
	ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{DatasourceLimiter: l})
	release, err := l.Acquire(ctx, "http://grafana", 0, map[string]int{"a": 1})
	require.NoError(t, err)
	defer release()
	c := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("saturated request reached Grafana")
		return nil, nil
	})}
	_, _, err = doDSQueryRaw(ctx, c, "http://grafana", map[string]any{"queries": []map[string]any{{"datasource": "a"}}}, 100)
	require.ErrorIs(t, err, mcpgrafana.ErrDatasourceBusy)
}
