package mcpgrafana

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// ErrDatasourceBusy reports saturation before any query is dispatched.
var ErrDatasourceBusy = errors.New("datasource_busy: concurrent query limit reached; back off before retrying")

// DatasourceLimiter is shared by all callers of one server. Its zero configuration
// is represented by a nil pointer in GrafanaConfig.
type DatasourceLimiter struct {
	mu       sync.Mutex
	limit    int
	timeout  time.Duration
	once     sync.Once
	inFlight metric.Int64UpDownCounter
	waits    metric.Float64Histogram
	events   metric.Int64Counter
	scopes   map[queryScope]*queryPool
}

type queryScope struct {
	target string
	org    int64
}

const maxQueuedPerDatasource = 128

type queryPool struct {
	active  map[string]int
	queued  map[string]int
	waiting []*queryWait
}

type queryWait struct {
	weights map[string]int
	ready   chan struct{}
	granted bool
}

// NewDatasourceLimiter creates a process-local limit, or disables it for zero.
func NewDatasourceLimiter(limit int, timeout time.Duration) *DatasourceLimiter {
	if limit <= 0 {
		return nil
	}
	return &DatasourceLimiter{limit: limit, timeout: timeout, scopes: make(map[queryScope]*queryPool)}
}

// Acquire reserves all targets in one operation. The caller must release once
// after reading the response. Weights count query entries, not HTTP requests.
func (l *DatasourceLimiter) Acquire(ctx context.Context, target string, org int64, weights map[string]int) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(weights) == 0 {
		return nil, errors.New("datasource concurrency limit: no targets")
	}
	// A batch is indivisible. An oversized batch runs exclusively on its UID.
	weights = maps.Clone(weights)
	for uid, n := range weights {
		if uid == "" || n < 1 {
			return nil, errors.New("datasource concurrency limit: expected explicit UIDs and positive weights")
		}
		weights[uid] = min(n, l.limit)
	}
	l.once.Do(func() {
		meter := GrafanaConfigFromContext(ctx).MeterProviderOrDefault().Meter("mcp-grafana")
		l.inFlight, _ = meter.Int64UpDownCounter("mcp.datasource_query.in_flight", metric.WithDescription("Requests holding datasource query slots"))
		l.waits, _ = meter.Float64Histogram("mcp.datasource_query.queue_wait", metric.WithUnit("s"), metric.WithDescription("Time spent waiting for datasource query slots"))
		l.events, _ = meter.Int64Counter("mcp.datasource_query.queue_events", metric.WithDescription("Datasource query queue events by outcome"))
	})
	key := queryScope{target, org}
	w := &queryWait{weights: weights, ready: make(chan struct{})}
	l.mu.Lock()
	p := l.scopes[key]
	if p == nil {
		p = &queryPool{active: make(map[string]int), queued: make(map[string]int)}
		l.scopes[key] = p
	}
	// Count a waiting batch once on each UID. Never enqueue a partial batch.
	for uid, n := range weights {
		if l.timeout <= 0 && n > l.limit-p.active[uid] {
			l.mu.Unlock()
			l.record(ctx, "rejected")
			return nil, fmt.Errorf("%w: datasource %q", ErrDatasourceBusy, uid)
		}
		if p.queued[uid] >= maxQueuedPerDatasource {
			l.mu.Unlock()
			l.record(ctx, "queue_full")
			return nil, fmt.Errorf("%w: datasource %q queue full", ErrDatasourceBusy, uid)
		}
	}
	for uid := range weights {
		p.queued[uid]++
	}
	p.waiting = append(p.waiting, w)
	l.schedule(p)
	queued := !w.granted
	l.mu.Unlock()
	release := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if w.granted {
			for uid, n := range weights {
				p.active[uid] -= n
				if p.active[uid] == 0 {
					delete(p.active, uid)
				}
			}
		} else {
			for i, v := range p.waiting {
				if v == w {
					p.dequeue(w)
					p.waiting = slices.Delete(p.waiting, i, i+1)
					break
				}
			}
		}
		l.schedule(p)
		if len(p.active) == 0 && len(p.waiting) == 0 {
			delete(l.scopes, key)
		}
	}
	if queued {
		start := time.Now()
		wait, cancel := context.WithTimeout(ctx, l.timeout)
		defer cancel()
		l.record(ctx, "queued")
		select {
		case <-w.ready:
		case <-wait.Done():
		}
		err := wait.Err()
		l.waits.Record(ctx, time.Since(start).Seconds())
		if err != nil {
			release()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			l.record(ctx, "timed_out")
			return nil, fmt.Errorf("%w: no slot for datasources %q within %s: %w", ErrDatasourceBusy, slices.Sorted(maps.Keys(weights)), l.timeout, err)
		}
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	l.inFlight.Add(ctx, 1)
	return func() { l.inFlight.Add(ctx, -1); release() }, nil
}

func (l *DatasourceLimiter) record(ctx context.Context, outcome string) {
	l.events.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
}

func (p *queryPool) dequeue(w *queryWait) {
	for uid := range w.weights {
		p.queued[uid]--
		if p.queued[uid] == 0 {
			delete(p.queued, uid)
		}
	}
}

func (l *DatasourceLimiter) fits(p *queryPool, w *queryWait, blocked map[string]bool) bool {
	for uid, n := range w.weights {
		if blocked[uid] || n > l.limit-p.active[uid] {
			return false
		}
	}
	return true
}

// FIFO for overlapping targets only. An unrelated UID can always make progress.
// A multi-source batch never holds one slot while waiting for another.
func (l *DatasourceLimiter) schedule(p *queryPool) {
	blocked := make(map[string]bool)
	keep := p.waiting[:0]
	for _, w := range p.waiting {
		if !l.fits(p, w, blocked) {
			for uid := range w.weights {
				blocked[uid] = true
			}
			keep = append(keep, w)
			continue
		}
		for uid, n := range w.weights {
			p.active[uid] += n
		}
		p.dequeue(w)
		w.granted = true
		close(w.ready)
	}
	clear(p.waiting[len(keep):])
	p.waiting = keep
}
