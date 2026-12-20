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

func TestDatasourceLimiterFairRotation(t *testing.T) {
	require.Empty(t, DatasourceLimitGroupFromContext(t.Context()))
	require.Equal(t, "interactive", DatasourceLimitGroupFromContext(WithDatasourceLimitGroup(t.Context(), "interactive")))
	require.Nil(t, NewDatasourceLimiter(0, time.Second, WithFairScheduling(true)))

	runOrder := func(t *testing.T, fair bool, groups []string) []string {
		t.Helper()
		var order []string
		synctest.Test(t, func(t *testing.T) {
			l := NewDatasourceLimiter(1, 30*time.Second, nil, WithFairScheduling(fair))
			held, err := l.Acquire(t.Context(), "url", 1, map[string]int{"ds": 1})
			require.NoError(t, err)

			type granted struct {
				id      string
				release func()
			}
			ch := make(chan granted, len(groups))
			for i, g := range groups {
				id := g + string(rune('1'+i))
				ctx := t.Context()
				if g != "" {
					ctx = WithDatasourceLimitGroup(ctx, g)
				}
				go func() {
					rel, err := l.Acquire(ctx, "url", 1, map[string]int{"ds": 1})
					if err != nil {
						t.Error(err)
						return
					}
					ch <- granted{id: id, release: rel}
				}()
				synctest.Wait()
			}

			held()
			for range groups {
				synctest.Wait()
				g := <-ch
				order = append(order, g.id)
				g.release()
			}
			synctest.Wait()
			require.Empty(t, l.scopes)
		})
		return order
	}

	// Default FIFO preserves exact arrival order.
	require.Equal(t, []string{"A1", "A2", "A3", "B4"}, runOrder(t, false, []string{"A", "A", "A", "B"}))
	// Fair scheduling rotates granted group A behind waiting group B.
	require.Equal(t, []string{"A1", "B4", "A2", "A3"}, runOrder(t, true, []string{"A", "A", "A", "B"}))
	// Round-robin across three groups while preserving FIFO within each group.
	require.Equal(t, []string{"A1", "B3", "C5", "A2", "B4"}, runOrder(t, true, []string{"A", "A", "B", "B", "C"}))
	// Unmapped callers share the default "" group and rotate against named groups.
	require.Equal(t, []string{"1", "B3", "2"}, runOrder(t, true, []string{"", "", "B"}))

	// Freeing multiple slots in one release rotates after each grant so distinct
	// groups run concurrently instead of granting two requests from the same group.
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(2, 30*time.Second, WithFairScheduling(true))
		held, err := l.Acquire(t.Context(), "url", 1, map[string]int{"ds": 2})
		require.NoError(t, err)

		type granted struct {
			id      string
			release func()
		}
		ch := make(chan granted, 4)
		for _, req := range []struct{ id, group string }{
			{"A1", "A"},
			{"A2", "A"},
			{"B1", "B"},
			{"B2", "B"},
		} {
			ctx := WithDatasourceLimitGroup(t.Context(), req.group)
			go func() {
				rel, err := l.Acquire(ctx, "url", 1, map[string]int{"ds": 1})
				if err != nil {
					t.Error(err)
					return
				}
				ch <- granted{id: req.id, release: rel}
			}()
			synctest.Wait()
		}

		held()
		synctest.Wait()
		require.Len(t, ch, 2)
		g1, g2 := <-ch, <-ch
		require.ElementsMatch(t, []string{"A1", "B1"}, []string{g1.id, g2.id})

		g1.release()
		g2.release()
		synctest.Wait()
		require.Len(t, ch, 2)
		g3, g4 := <-ch, <-ch
		require.ElementsMatch(t, []string{"A2", "B2"}, []string{g3.id, g4.id})

		g3.release()
		g4.release()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})
}

func TestDatasourceLimiterFairBarriersAndIndependentUIDs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(1, 30*time.Second, WithFairScheduling(true))
		heldA, err := l.Acquire(t.Context(), "url", 1, map[string]int{"a": 1})
		require.NoError(t, err)

		type granted struct {
			id      string
			release func()
		}
		ch := make(chan granted, 5)
		enqueue := func(id, group string, weights map[string]int) {
			ctx := WithDatasourceLimitGroup(t.Context(), group)
			go func() {
				rel, err := l.Acquire(ctx, "url", 1, weights)
				if err != nil {
					t.Error(err)
					return
				}
				ch <- granted{id: id, release: rel}
			}()
			synctest.Wait()
		}

		// Queue: A1(a), A2(a), M1(a,b), B1(a).
		// M1 is a multi-UID barrier, so A2 must not rotate behind M1 and B1 must not jump ahead of M1.
		enqueue("A1", "A", map[string]int{"a": 1})
		enqueue("A2", "A", map[string]int{"a": 1})
		enqueue("M1", "M", map[string]int{"a": 1, "b": 1})
		enqueue("B1", "B", map[string]int{"a": 1})

		// Unrelated UID c makes immediate progress while a is saturated.
		relC, err := l.Acquire(WithDatasourceLimitGroup(t.Context(), "C"), "url", 1, map[string]int{"c": 1})
		require.NoError(t, err)
		relC()

		heldA()
		var order []string
		for range 4 {
			synctest.Wait()
			g := <-ch
			order = append(order, g.id)
			g.release()
		}
		synctest.Wait()
		require.Equal(t, []string{"A1", "A2", "M1", "B1"}, order)
		require.Empty(t, l.scopes)
	})

	// Unrelated single-UID and multi-UID waiters interleaved in queue do not act
	// as barriers for another UID.
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(1, 30*time.Second, WithFairScheduling(true))
		heldA, err := l.Acquire(t.Context(), "url", 1, map[string]int{"a": 1})
		require.NoError(t, err)
		heldC, err := l.Acquire(t.Context(), "url", 1, map[string]int{"c": 1})
		require.NoError(t, err)

		type granted struct {
			id      string
			release func()
		}
		chA := make(chan granted, 3)
		chC := make(chan granted, 2)
		enqueue := func(out chan granted, id, group string, weights map[string]int) {
			ctx := WithDatasourceLimitGroup(t.Context(), group)
			go func() {
				rel, err := l.Acquire(ctx, "url", 1, weights)
				if err != nil {
					t.Error(err)
					return
				}
				out <- granted{id: id, release: rel}
			}()
			synctest.Wait()
		}

		enqueue(chA, "A1", "A", map[string]int{"a": 1})
		enqueue(chA, "A2", "A", map[string]int{"a": 1})
		enqueue(chC, "C1", "C", map[string]int{"c": 1})
		enqueue(chC, "M1", "M", map[string]int{"c": 1, "d": 1})
		enqueue(chA, "B1", "B", map[string]int{"a": 1})

		heldA()
		var orderA []string
		for range 3 {
			synctest.Wait()
			g := <-chA
			orderA = append(orderA, g.id)
			g.release()
		}
		require.Equal(t, []string{"A1", "B1", "A2"}, orderA)
		require.Empty(t, chC)

		heldC()
		var orderC []string
		for range 2 {
			synctest.Wait()
			g := <-chC
			orderC = append(orderC, g.id)
			g.release()
		}
		require.Equal(t, []string{"C1", "M1"}, orderC)
		synctest.Wait()
		require.Empty(t, l.scopes)
	})
}

func TestDatasourceLimiterFairWeightedAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(2, 30*time.Second, WithFairScheduling(true))
		held1, err := l.Acquire(t.Context(), "url", 1, map[string]int{"a": 1})
		require.NoError(t, err)
		held2, err := l.Acquire(t.Context(), "url", 1, map[string]int{"a": 1})
		require.NoError(t, err)

		// Enqueue weighted A2 (w=2), cancelable B1 (w=1), and C1 (w=1).
		ctxCancel, cancel := context.WithCancel(WithDatasourceLimitGroup(t.Context(), "B"))
		gotA2 := make(chan func(), 1)
		gotC1 := make(chan func(), 1)
		errB1 := make(chan error, 1)

		go func() {
			rel, err := l.Acquire(WithDatasourceLimitGroup(t.Context(), "A"), "url", 1, map[string]int{"a": 2})
			if err != nil {
				t.Error(err)
				return
			}
			gotA2 <- rel
		}()
		synctest.Wait()
		go func() {
			_, err := l.Acquire(ctxCancel, "url", 1, map[string]int{"a": 1})
			errB1 <- err
		}()
		synctest.Wait()
		go func() {
			rel, err := l.Acquire(WithDatasourceLimitGroup(t.Context(), "C"), "url", 1, map[string]int{"a": 1})
			if err != nil {
				t.Error(err)
				return
			}
			gotC1 <- rel
		}()
		synctest.Wait()

		// Canceling B1 leaves A2 and C1 intact.
		cancel()
		require.ErrorIs(t, <-errB1, context.Canceled)

		// Releasing one slot is not enough for A2 (w=2); C1 must not starve A2.
		held1()
		synctest.Wait()
		require.Empty(t, gotA2)
		require.Empty(t, gotC1)

		// Releasing the second slot grants A2 first, then C1 after A2 finishes.
		held2()
		synctest.Wait()
		require.Len(t, gotA2, 1)
		require.Empty(t, gotC1)
		(<-gotA2)()
		synctest.Wait()
		require.Len(t, gotC1, 1)
		(<-gotC1)()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})
}
