//go:build unit

package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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
		l := mcpgrafana.NewDatasourceLimiter(1, 30*time.Second)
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

		done := make(chan error, 2)
		go func() { done <- send(q, q) }()
		synctest.Wait()
		require.Equal(t, 1, calls)
		go func() { done <- send(q, q) }()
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
	l := mcpgrafana.NewDatasourceLimiter(1, 0)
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

func TestDatasourceLimiterCloudWatchCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := mcpgrafana.NewDatasourceLimiter(1, time.Second)
		ctx := mcpgrafana.WithGrafanaConfig(t.Context(), mcpgrafana.GrafanaConfig{DatasourceLimiter: l})
		const url = "http://grafana"
		var sent []string
		held := make(chan func(), 1)
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var payload struct{ Queries []struct{ Subtype string } }
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			subtype := payload.Queries[0].Subtype
			sent = append(sent, subtype)
			if subtype == "StartQuery" {
				// Another request takes the slot as soon as StartQuery returns.
				go func() {
					release, err := l.Acquire(ctx, url, 0, map[string]int{"cw": 1})
					if err != nil {
						t.Error(err)
						return
					}
					held <- release
				}()
				synctest.Wait()
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"results":{"A":{"frames":[{"schema":{"fields":[{"name":"queryId","type":"string","typeInfo":{"frame":"string"}}]},"data":{"values":[["qid-1"]]}}]}}}`))}, nil
		})}
		c := cloudWatchClient{httpClient: client, baseURL: url}
		args := QueryCloudWatchLogsParams{DatasourceUID: "cw", Region: "us-east-1", LogGroups: []string{"app"}, QueryString: "fields @message", Limit: 100}
		_, err := c.runLogsQuery(ctx, args, time.Now().Add(-time.Hour), time.Now(), 5*time.Second)
		require.ErrorIs(t, err, mcpgrafana.ErrDatasourceBusy)
		require.Equal(t, []string{"StartQuery", "StopQuery"}, sent)
		require.Len(t, held, 1)
		(<-held)()
	})
}

func TestDatasourceLimiterPeak(t *testing.T) {
	var active, peak atomic.Int32
	gate := make(chan struct{})
	started := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); old < n && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctx = mcpgrafana.WithGrafanaConfig(ctx, mcpgrafana.GrafanaConfig{DatasourceLimiter: mcpgrafana.NewDatasourceLimiter(2, 5*time.Second)})
	done := make(chan error, 12)
	for range cap(done) {
		go func() {
			_, _, err := doDSQueryRaw(ctx, server.Client(), server.URL, map[string]any{"queries": []map[string]any{{"datasource": "a"}}}, 100)
			done <- err
		}()
	}
	for range 2 {
		select {
		case <-started:
		case <-ctx.Done():
			close(gate)
			t.Fatal(ctx.Err())
		}
	}
	close(gate)
	for range cap(done) {
		require.NoError(t, <-done)
	}
	require.Equal(t, int32(2), peak.Load())
}
