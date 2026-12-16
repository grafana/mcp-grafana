//go:build unit

package mcpgrafana

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestDatasourceLimiterIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(2, 30*time.Second)
		take := func(target string, org int64, uid string, n int) func() {
			release, err := l.Acquire(t.Context(), target, org, map[string]int{uid: n})
			require.NoError(t, err)
			return release
		}
		a := take("grafana", 1, "a", 1)
		got := make(chan func(), 1)
		go func() {
			release, err := l.Acquire(t.Context(), "grafana", 1, map[string]int{"a": 2, "b": 1})
			if err != nil {
				t.Error(err)
				return
			}
			got <- release
		}()
		synctest.Wait()
		require.Empty(t, got)
		require.Zero(t, l.scopes[queryScope{"grafana", 1}].active["b"])
		take("grafana", 1, "c", 2)()
		take("grafana", 2, "a", 2)()
		take("other", 1, "a", 2)()
		next := make(chan func(), 1)
		go func() {
			release, err := l.Acquire(t.Context(), "grafana", 1, map[string]int{"a": 1})
			if err != nil {
				t.Error(err)
				return
			}
			next <- release
		}()
		synctest.Wait()
		require.Empty(t, next)
		a()
		synctest.Wait()
		require.Len(t, got, 1)
		require.Empty(t, next)
		(<-got)()
		synctest.Wait()
		require.Len(t, next, 1)
		(<-next)()
		require.Empty(t, l.scopes)
	})
}

func TestDatasourceLimiterCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(1, 30*time.Second)
		weights := map[string]int{"ds": 1}
		held, err := l.Acquire(t.Context(), "url", 1, weights)
		require.NoError(t, err)
		_, err = l.Acquire(t.Context(), "url", 1, weights)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.ErrorIs(t, err, ErrDatasourceBusy)
		require.ErrorContains(t, err, "ds")
		short, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		_, err = l.Acquire(short, "url", 1, weights)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NotErrorIs(t, err, ErrDatasourceBusy)
		ctx, cancel := context.WithCancel(t.Context())
		results := make(chan error, 128)
		for range 128 {
			go func() { _, err := l.Acquire(ctx, "url", 1, weights); results <- err }()
		}
		synctest.Wait()
		_, err = l.Acquire(t.Context(), "url", 1, weights)
		require.ErrorContains(t, err, "queue full")
		require.ErrorIs(t, err, ErrDatasourceBusy)
		_, err = l.Acquire(t.Context(), "url", 1, map[string]int{"ds": 1, "other": 1})
		require.ErrorIs(t, err, ErrDatasourceBusy)
		other, err := l.Acquire(t.Context(), "url", 1, map[string]int{"other": 1})
		require.NoError(t, err)
		granted := make(chan func(), 1)
		go func() {
			release, err := l.Acquire(t.Context(), "url", 1, map[string]int{"other": 1})
			if err != nil {
				t.Error(err)
			}
			granted <- release
		}()
		synctest.Wait()
		require.Empty(t, granted)
		other()
		synctest.Wait()
		require.Len(t, granted, 1)
		(<-granted)()
		cancel()
		for range 128 {
			require.ErrorIs(t, <-results, context.Canceled)
		}
		held()
		require.Empty(t, l.scopes)
	})
}

func TestDatasourceLimiterCancelAtGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(1, 30*time.Second)
		for range 50 {
			ctx, cancel := context.WithCancel(t.Context())
			first, err := l.Acquire(ctx, "url", 1, map[string]int{"a": 1})
			require.NoError(t, err)
			go func() {
				release, err := l.Acquire(ctx, "url", 1, map[string]int{"a": 1})
				if err == nil {
					release()
				}
			}()
			synctest.Wait()
			go cancel()
			first()
			synctest.Wait()
			require.Empty(t, l.scopes)
		}
	})
}

func TestDatasourceLimiterReject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(1, 0)
		held, err := l.Acquire(t.Context(), "url", 1, map[string]int{"a": 1})
		require.NoError(t, err)
		_, err = l.Acquire(t.Context(), "url", 1, map[string]int{"a": 1, "b": 1})
		require.ErrorIs(t, err, ErrDatasourceBusy)
		require.Empty(t, l.scopes[queryScope{"url", 1}].waiting)
		free, err := l.Acquire(t.Context(), "url", 1, map[string]int{"b": 1})
		require.NoError(t, err)
		free()
		held()
		require.Empty(t, l.scopes)
	})
}

func TestDatasourceLimiterMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader := sdkmetric.NewManualReader()
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		defer func() { require.NoError(t, mp.Shutdown(t.Context())) }()
		ctx := WithGrafanaConfig(t.Context(), GrafanaConfig{MeterProvider: mp})
		l := NewDatasourceLimiter(2, time.Second)
		weights := map[string]int{"a": 10, "b": 1}
		release, err := l.Acquire(ctx, "url", 1, weights)
		require.NoError(t, err)
		require.Equal(t, 10, weights["a"])
		require.Equal(t, 2, l.scopes[queryScope{"url", 1}].active["a"])
		_, err = l.Acquire(ctx, "url", 1, map[string]int{"a": 1})
		require.ErrorIs(t, err, ErrDatasourceBusy)
		release()
		var data metricdata.ResourceMetrics
		require.NoError(t, reader.Collect(ctx, &data))
		require.Len(t, data.ScopeMetrics, 1)
		metrics := data.ScopeMetrics[0].Metrics
		require.Len(t, metrics, 3)
		for _, m := range metrics {
			switch m.Name {
			case "mcp.datasource_query.queue_events":
				events := map[string]int64{}
				for _, point := range m.Data.(metricdata.Sum[int64]).DataPoints {
					require.Equal(t, 1, point.Attributes.Len())
					outcome, _ := point.Attributes.Value("outcome")
					events[outcome.AsString()] = point.Value
				}
				require.Equal(t, map[string]int64{"queued": 1, "timed_out": 1}, events)
			case "mcp.datasource_query.queue_wait":
				require.Equal(t, 1.0, m.Data.(metricdata.Histogram[float64]).DataPoints[0].Sum)
			case "mcp.datasource_query.in_flight":
				require.Zero(t, m.Data.(metricdata.Sum[int64]).DataPoints[0].Value)
			default:
				t.Fatal(m.Name)
			}
		}
	})
}
