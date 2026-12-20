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
	runOrder := func(t *testing.T, fair bool, groups []string) []string {
		t.Helper()
		var order []string
		synctest.Test(t, func(t *testing.T) {
			l := NewDatasourceLimiter(1, 30*time.Second, WithFairScheduling(fair))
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

	// Unrelated single-UID waiter interleaved in queue does not act as a barrier for another UID.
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
		chC := make(chan granted, 1)
		enqueue := func(out chan granted, id, group, uid string) {
			ctx := WithDatasourceLimitGroup(t.Context(), group)
			go func() {
				rel, err := l.Acquire(ctx, "url", 1, map[string]int{uid: 1})
				if err != nil {
					t.Error(err)
					return
				}
				out <- granted{id: id, release: rel}
			}()
			synctest.Wait()
		}

		enqueue(chA, "A1", "A", "a")
		enqueue(chA, "A2", "A", "a")
		enqueue(chC, "C1", "C", "c")
		enqueue(chA, "B1", "B", "a")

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
		synctest.Wait()
		gC := <-chC
		require.Equal(t, "C1", gC.id)
		gC.release()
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

func TestDatasourceLimiterReservedSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(4, 30*time.Second, WithReservedSlots(1, "interactive"))
		agentCtx := WithDatasourceLimitGroup(t.Context(), "agent")
		interactiveCtx := WithDatasourceLimitGroup(t.Context(), "interactive")

		// Agents can occupy at most 3 of 4 slots.
		a1, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		a2, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		a3, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		// A 4th agent queues even though the 4th slot is idle.
		gotA4 := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
			if err != nil {
				t.Error(err)
				return
			}
			gotA4 <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotA4)

		// An interactive query takes the 4th reserved slot immediately without waiting behind A4.
		i1, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		require.Empty(t, gotA4)

		// Releasing i1 still keeps the 4th slot unavailable to A4.
		i1()
		synctest.Wait()
		require.Empty(t, gotA4)

		// An earlier weighted interactive query (w=2) blocks a later interactive query (w=1)
		// when only 1 slot is free.
		gotI2 := make(chan func(), 1)
		gotI3 := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 2})
			if err != nil {
				t.Error(err)
				return
			}
			gotI2 <- rel
		}()
		synctest.Wait()
		go func() {
			rel, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
			if err != nil {
				t.Error(err)
				return
			}
			gotI3 <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotI2)
		require.Empty(t, gotI3)

		// Releasing one agent frees a 2nd slot: A4 is ahead of I2 in queue and takes its unreserved slot first,
		// or once another agent releases, I2 gets 2 slots before I3.
		a1()
		synctest.Wait()
		require.Len(t, gotA4, 1)
		(<-gotA4)()
		synctest.Wait()
		require.Len(t, gotI2, 1)
		require.Empty(t, gotI3)

		// Interactive can occupy all 4 slots when agents release.
		a2()
		a3()
		synctest.Wait()
		require.Len(t, gotI3, 1)
		i4, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		require.Equal(t, 4, l.scopes[queryScope{"url", 1}].active["ds"])

		(<-gotI2)()
		(<-gotI3)()
		i4()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})

	// Oversized non-reserved batch caps at limit-reserved, keeping reserved slot available.
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(4, 0, WithReservedSlots(1, "interactive"))
		agentCtx := WithDatasourceLimitGroup(t.Context(), "agent")
		interactiveCtx := WithDatasourceLimitGroup(t.Context(), "interactive")

		big, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 10})
		require.NoError(t, err)
		require.Equal(t, 3, l.scopes[queryScope{"url", 1}].active["ds"])

		// Another agent is rejected immediately in timeout=0 mode.
		_, err = l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.ErrorIs(t, err, ErrDatasourceBusy)

		// Interactive still gets the 4th slot immediately.
		i1, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		i1()
		big()
		require.Empty(t, l.scopes)
	})

	// Boundary option values clamp safely and never deadlock non-reserved callers.
	lClamped := NewDatasourceLimiter(4, 0, WithReservedSlots(10, "interactive"))
	require.Equal(t, 3, lClamped.reservedSlots)
	lOne := NewDatasourceLimiter(1, 0, WithReservedSlots(1, "interactive"))
	require.Zero(t, lOne.reservedSlots)
	lEmpty := NewDatasourceLimiter(4, 0, WithReservedSlots(1, ""))
	require.Zero(t, lEmpty.reservedSlots)
}

func TestDatasourceLimiterFairAndReservedCombined(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(3, 30*time.Second, WithFairScheduling(true), WithReservedSlots(1, "interactive"))
		ctxA := WithDatasourceLimitGroup(t.Context(), "agentA")
		ctxB := WithDatasourceLimitGroup(t.Context(), "agentB")
		ctxI := WithDatasourceLimitGroup(t.Context(), "interactive")

		// Fill both unreserved slots.
		h1, err := l.Acquire(ctxA, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		h2, err := l.Acquire(ctxA, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		type granted struct {
			id      string
			release func()
		}
		ch := make(chan granted, 4)
		enqueue := func(id string, ctx context.Context) {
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

		enqueue("A1", ctxA)
		enqueue("A2", ctxA)
		enqueue("B1", ctxB)

		// Interactive succeeds immediately while unreserved slots are full and queued.
		i1, err := l.Acquire(ctxI, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		i1()

		// Releasing h1 grants A1 and rotates A2 behind B1; releasing h2 grants B1 next.
		h1()
		synctest.Wait()
		g1 := <-ch
		require.Equal(t, "A1", g1.id)

		h2()
		synctest.Wait()
		g2 := <-ch
		require.Equal(t, "B1", g2.id)

		g1.release()
		synctest.Wait()
		g3 := <-ch
		require.Equal(t, "A2", g3.id)

		g2.release()
		g3.release()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})
}

func TestDatasourceLimiterReservedBypassBounded(t *testing.T) {
	// Once reserved capacity is in use, later reserved waiters must not bypass
	// an earlier blocked multi-slot non-reserved batch into general slots.
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(4, 30*time.Second, WithReservedSlots(1, "interactive"))
		agentCtx := WithDatasourceLimitGroup(t.Context(), "agent")
		interactiveCtx := WithDatasourceLimitGroup(t.Context(), "interactive")

		a1, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		a2, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		i1, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		gotBatch := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 2})
			if err != nil {
				t.Error(err)
				return
			}
			gotBatch <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotBatch)

		// Active: 2 unreserved + 1 reserved = 3/4. One general slot is idle,
		// but reserved capacity (1) is full, so i2 must not bypass batch.
		gotI2 := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
			if err != nil {
				t.Error(err)
				return
			}
			gotI2 <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotI2)

		// Releasing i1 frees the reserved slot; i2 takes it without delaying batch.
		i1()
		synctest.Wait()
		require.Len(t, gotI2, 1)
		require.Empty(t, gotBatch)
		i2 := <-gotI2

		// With reserved capacity full again, i3 must also wait behind batch.
		gotI3 := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
			if err != nil {
				t.Error(err)
				return
			}
			gotI3 <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotI3)

		// Releasing a1 gives batch its 2 general slots before i3 runs.
		a1()
		synctest.Wait()
		require.Len(t, gotBatch, 1)
		require.Empty(t, gotI3)
		batch := <-gotBatch

		// Releasing i2 frees the reserved slot for i3.
		i2()
		synctest.Wait()
		require.Len(t, gotI3, 1)
		i3 := <-gotI3

		a2()
		batch()
		i3()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})

	// A reserved waiter requiring more slots than free reserved capacity must not
	// bypass an earlier blocked non-reserved batch by taking general capacity.
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(4, 30*time.Second, WithReservedSlots(1, "interactive"))
		agentCtx := WithDatasourceLimitGroup(t.Context(), "agent")
		interactiveCtx := WithDatasourceLimitGroup(t.Context(), "interactive")

		a1, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		a2, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		gotBatch := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 2})
			if err != nil {
				t.Error(err)
				return
			}
			gotBatch <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotBatch)

		// 2 slots are free (1 general + 1 reserved), but iBig needs 2 slots (> 1 reserved).
		gotIBig := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 2})
			if err != nil {
				t.Error(err)
				return
			}
			gotIBig <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotIBig)

		// Releasing a1 grants batch first; releasing a2 then grants iBig.
		a1()
		synctest.Wait()
		require.Len(t, gotBatch, 1)
		require.Empty(t, gotIBig)
		batch := <-gotBatch

		a2()
		synctest.Wait()
		require.Len(t, gotIBig, 1)
		iBig := <-gotIBig

		batch()
		iBig()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})

	// When reserved requests already hold general slots, later reserved requests
	// cannot starve a queued multi-slot non-reserved batch.
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(4, 5*time.Second, WithReservedSlots(1, "interactive"))
		agentCtx := WithDatasourceLimitGroup(t.Context(), "agent")
		interactiveCtx := WithDatasourceLimitGroup(t.Context(), "interactive")

		i1, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		i2, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		i3, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		gotBatch := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 2})
			if err != nil {
				t.Error(err)
				return
			}
			gotBatch <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotBatch)

		gotI4 := make(chan func(), 1)
		go func() {
			rel, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
			if err != nil {
				t.Error(err)
				return
			}
			gotI4 <- rel
		}()
		synctest.Wait()
		require.Empty(t, gotI4)

		i1()
		synctest.Wait()
		require.Len(t, gotBatch, 1)
		require.Empty(t, gotI4)
		batch := <-gotBatch

		i2()
		synctest.Wait()
		require.Len(t, gotI4, 1)
		i4 := <-gotI4

		i3()
		batch()
		i4()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})
}

func TestDatasourceLimiterReservedAdmissionOnFullQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(4, 30*time.Second, WithReservedSlots(1, "interactive"))
		agentCtx := WithDatasourceLimitGroup(t.Context(), "agent")
		interactiveCtx := WithDatasourceLimitGroup(t.Context(), "interactive")

		a1, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		a2, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		a3, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		// Fill the queue to maxQueuedPerDatasource with non-reserved waiters.
		waitCtx, cancel := context.WithCancel(agentCtx)
		results := make(chan error, maxQueuedPerDatasource)
		for range maxQueuedPerDatasource {
			go func() {
				_, err := l.Acquire(waitCtx, "url", 1, map[string]int{"ds": 1})
				results <- err
			}()
		}
		synctest.Wait()

		// Another non-reserved caller is rejected as queue full.
		_, err = l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.ErrorIs(t, err, ErrDatasourceBusy)
		require.ErrorContains(t, err, "queue full")

		// A reserved caller runs immediately using the free reserved slot despite the full queue.
		i1, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		// While the reserved slot is occupied, a second reserved caller cannot run immediately
		// and is rejected because the queue is full.
		_, err = l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.ErrorIs(t, err, ErrDatasourceBusy)
		require.ErrorContains(t, err, "queue full")

		// Once i1 releases, a multi-UID reserved caller also runs immediately when its
		// other UID is free.
		i1()
		synctest.Wait()
		i2, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1, "other": 1})
		require.NoError(t, err)
		i2()

		cancel()
		for range maxQueuedPerDatasource {
			require.ErrorIs(t, <-results, context.Canceled)
		}
		a1()
		a2()
		a3()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})

	// When the queue is full behind a blocked non-reserved batch and reserved capacity
	// is already in use, an idle general slot must not let a reserved caller slip in.
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(4, 30*time.Second, WithReservedSlots(1, "interactive"))
		agentCtx := WithDatasourceLimitGroup(t.Context(), "agent")
		interactiveCtx := WithDatasourceLimitGroup(t.Context(), "interactive")

		a1, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		a2, err := l.Acquire(agentCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)
		i1, err := l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.NoError(t, err)

		waitCtx, cancel := context.WithCancel(agentCtx)
		results := make(chan error, maxQueuedPerDatasource)
		// Head waiter is a w=2 non-reserved batch, leaving 1 general slot idle.
		go func() {
			_, err := l.Acquire(waitCtx, "url", 1, map[string]int{"ds": 2})
			results <- err
		}()
		synctest.Wait()
		for range maxQueuedPerDatasource - 1 {
			go func() {
				_, err := l.Acquire(waitCtx, "url", 1, map[string]int{"ds": 1})
				results <- err
			}()
		}
		synctest.Wait()

		// Reserved capacity is occupied by i1, so i2 cannot bypass the queued batch into
		// the idle general slot and gets queue_full instead.
		_, err = l.Acquire(interactiveCtx, "url", 1, map[string]int{"ds": 1})
		require.ErrorIs(t, err, ErrDatasourceBusy)
		require.ErrorContains(t, err, "queue full")

		cancel()
		for range maxQueuedPerDatasource {
			require.ErrorIs(t, <-results, context.Canceled)
		}
		i1()
		a1()
		a2()
		synctest.Wait()
		require.Empty(t, l.scopes)
	})
}
