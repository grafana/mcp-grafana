//go:build unit

package mcpgrafana

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

func TestDatasourceLimiterIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewDatasourceLimiter(2, false)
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
		l := NewDatasourceLimiter(1, false)
		weights := map[string]int{"ds": 1}
		held, err := l.Acquire(t.Context(), "url", 1, weights)
		require.NoError(t, err)
		_, err = l.Acquire(t.Context(), "url", 1, weights)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		ctx, cancel := context.WithCancel(t.Context())
		results := make(chan error, 128)
		for range 128 {
			go func() { _, err := l.Acquire(ctx, "url", 1, weights); results <- err }()
		}
		synctest.Wait()
		_, err = l.Acquire(t.Context(), "url", 1, weights)
		require.ErrorContains(t, err, "queue full")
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
		l := NewDatasourceLimiter(1, false)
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
		l := NewDatasourceLimiter(1, true)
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
