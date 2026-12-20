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

type datasourceLimitGroupKey struct{}

// WithDatasourceLimitGroup attaches a server-assigned workload group name to
// ctx for fair scheduling and reserved-slot accounting in DatasourceLimiter.
// Callers without a group share the default empty group.
func WithDatasourceLimitGroup(ctx context.Context, group string) context.Context {
	return context.WithValue(ctx, datasourceLimitGroupKey{}, group)
}

// DatasourceLimitGroupFromContext returns the server-assigned workload group
// attached to ctx, or "" when unset.
func DatasourceLimitGroupFromContext(ctx context.Context) string {
	if group, ok := ctx.Value(datasourceLimitGroupKey{}).(string); ok {
		return group
	}
	return ""
}

// DatasourceLimiterOption configures optional scheduling behavior on a
// DatasourceLimiter.
type DatasourceLimiterOption func(*DatasourceLimiter)

// WithFairScheduling enables per-UID group rotation when queued requests wait
// for slots. After granting a single-UID request, remaining queued single-UID
// requests from the same group on that UID move behind other waiting groups,
// preserving FIFO within each group and treating multi-UID batches as ordering
// barriers. Default is false (FIFO).
func WithFairScheduling(enabled bool) DatasourceLimiterOption {
	return func(l *DatasourceLimiter) {
		l.fair = enabled
	}
}

// WithReservedSlots reserves up to slots execution slots per UID for callers
// whose context group matches one of groups. Non-reserved callers can occupy at
// most limit-slots slots per UID, while reserved groups can use all limit slots.
// Empty group names are ignored. If slots <= 0 or no non-empty group is given,
// reservation is disabled; slots is clamped to at most limit-1 so non-reserved
// callers always retain at least one slot.
func WithReservedSlots(slots int, groups ...string) DatasourceLimiterOption {
	return func(l *DatasourceLimiter) {
		if slots <= 0 {
			l.reservedSlots = 0
			l.reservedGroups = nil
			return
		}
		set := make(map[string]struct{}, len(groups))
		for _, g := range groups {
			if g != "" {
				set[g] = struct{}{}
			}
		}
		if len(set) == 0 {
			l.reservedSlots = 0
			l.reservedGroups = nil
			return
		}
		l.reservedSlots = min(slots, l.limit-1)
		if l.reservedSlots <= 0 {
			l.reservedGroups = nil
			return
		}
		l.reservedGroups = set
	}
}

// DatasourceLimiter is shared by all callers of one server. Its zero configuration
// is represented by a nil pointer in GrafanaConfig.
type DatasourceLimiter struct {
	mu             sync.Mutex
	limit          int
	timeout        time.Duration
	fair           bool
	reservedSlots  int
	reservedGroups map[string]struct{}
	once           sync.Once
	inFlight       metric.Int64UpDownCounter
	waits          metric.Float64Histogram
	events         metric.Int64Counter
	scopes         map[queryScope]*queryPool
}

type queryScope struct {
	target string
	org    int64
}

const maxQueuedPerDatasource = 128

type queryPool struct {
	active         map[string]int
	unreserved     map[string]int
	queued         map[string]int
	queuedReserved map[string]int
	waiting        []*queryWait
}

type queryWait struct {
	weights  map[string]int
	group    string
	reserved bool
	ready    chan struct{}
	granted  bool
}

// NewDatasourceLimiter creates a process-local limit, or disables it for zero.
func NewDatasourceLimiter(limit int, timeout time.Duration, opts ...DatasourceLimiterOption) *DatasourceLimiter {
	if limit <= 0 {
		return nil
	}
	l := &DatasourceLimiter{
		limit:   limit,
		timeout: timeout,
		scopes:  make(map[queryScope]*queryPool),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	return l
}

func (l *DatasourceLimiter) isReservedGroup(group string) bool {
	if l.reservedSlots <= 0 || len(l.reservedGroups) == 0 {
		return false
	}
	_, ok := l.reservedGroups[group]
	return ok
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
	group := DatasourceLimitGroupFromContext(ctx)
	reserved := l.isReservedGroup(group)
	capLimit := l.limit
	if !reserved && l.reservedSlots > 0 {
		capLimit = l.limit - l.reservedSlots
	}
	// A batch is indivisible. An oversized batch runs exclusively within its caller's slot cap on its UID.
	weights = maps.Clone(weights)
	for uid, n := range weights {
		if uid == "" || n < 1 {
			return nil, errors.New("datasource concurrency limit: expected explicit UIDs and positive weights")
		}
		weights[uid] = min(n, capLimit)
	}
	l.once.Do(func() {
		meter := GrafanaConfigFromContext(ctx).MeterProviderOrDefault().Meter("mcp-grafana")
		l.inFlight, _ = meter.Int64UpDownCounter("mcp.datasource_query.in_flight", metric.WithDescription("Requests holding datasource query slots"))
		l.waits, _ = meter.Float64Histogram("mcp.datasource_query.queue_wait", metric.WithUnit("s"), metric.WithDescription("Time spent waiting for datasource query slots"))
		l.events, _ = meter.Int64Counter("mcp.datasource_query.queue_events", metric.WithDescription("Datasource query queue events by outcome"))
	})
	key := queryScope{target, org}
	w := &queryWait{weights: weights, group: group, reserved: reserved, ready: make(chan struct{})}
	l.mu.Lock()
	p := l.scopes[key]
	if p == nil {
		p = &queryPool{
			active:         make(map[string]int),
			unreserved:     make(map[string]int),
			queued:         make(map[string]int),
			queuedReserved: make(map[string]int),
		}
		l.scopes[key] = p
	}
	queued := false
	if l.canGrantNow(p, weights, reserved) {
		l.grant(p, w)
	} else {
		// Count a waiting batch once on each UID. Never enqueue a partial batch.
		for uid, n := range weights {
			if l.timeout <= 0 && !l.canFitNow(p, uid, n, reserved) {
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
		p.enqueue(w)
		queued = true
	}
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
				if !w.reserved && l.reservedSlots > 0 {
					p.unreserved[uid] -= n
					if p.unreserved[uid] == 0 {
						delete(p.unreserved, uid)
					}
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

func (p *queryPool) enqueue(w *queryWait) {
	for uid := range w.weights {
		p.queued[uid]++
		if w.reserved {
			p.queuedReserved[uid]++
		}
	}
	p.waiting = append(p.waiting, w)
}

func (p *queryPool) dequeue(w *queryWait) {
	for uid := range w.weights {
		p.queued[uid]--
		if p.queued[uid] == 0 {
			delete(p.queued, uid)
		}
		if w.reserved {
			p.queuedReserved[uid]--
			if p.queuedReserved[uid] == 0 {
				delete(p.queuedReserved, uid)
			}
		}
	}
}

func (l *DatasourceLimiter) grant(p *queryPool, w *queryWait) {
	for uid, n := range w.weights {
		p.active[uid] += n
		if !w.reserved && l.reservedSlots > 0 {
			p.unreserved[uid] += n
		}
	}
	w.granted = true
	close(w.ready)
}

func (l *DatasourceLimiter) canFitNow(p *queryPool, uid string, n int, reserved bool) bool {
	if n > l.limit-p.active[uid] {
		return false
	}
	if !reserved && l.reservedSlots > 0 && n > (l.limit-l.reservedSlots)-p.unreserved[uid] {
		return false
	}
	return true
}

func (l *DatasourceLimiter) canAdmitUID(p *queryPool, uid string, n int, reserved, blockedGeneral, blockedReserved bool) bool {
	if !l.canFitNow(p, uid, n, reserved) {
		return false
	}
	if reserved && l.reservedSlots > 0 {
		if blockedReserved {
			return false
		}
		// Reserved callers may bypass earlier blocked non-reserved waiters only
		// while granting them stays within reserved capacity on this UID.
		if blockedGeneral && (p.active[uid]-p.unreserved[uid])+n > l.reservedSlots {
			return false
		}
		return true
	}
	return !blockedGeneral
}

func (l *DatasourceLimiter) canGrantNow(p *queryPool, weights map[string]int, reserved bool) bool {
	for uid, n := range weights {
		if !l.canAdmitUID(p, uid, n, reserved, p.queued[uid] > 0, p.queuedReserved[uid] > 0) {
			return false
		}
	}
	return true
}

func (l *DatasourceLimiter) fits(p *queryPool, w *queryWait, blockedGeneral, blockedReserved map[string]bool) bool {
	for uid, n := range w.weights {
		if !l.canAdmitUID(p, uid, n, w.reserved, blockedGeneral[uid], blockedReserved[uid]) {
			return false
		}
	}
	return true
}

// FIFO for overlapping targets by default. An unrelated UID can always make progress.
// A multi-source batch never holds one slot while waiting for another.
// When fair scheduling is enabled, granting a single-UID request moves that
// group's remaining single-UID requests behind other waiting groups on that UID
// up to the next multi-UID barrier. When reserved slots are configured,
// non-reserved requests cannot block reserved groups from using free reserved capacity.
func (l *DatasourceLimiter) schedule(p *queryPool) {
	blockedGeneral := make(map[string]bool)
	blockedReserved := make(map[string]bool)
	i := 0
	for i < len(p.waiting) {
		w := p.waiting[i]
		if !l.fits(p, w, blockedGeneral, blockedReserved) {
			for uid := range w.weights {
				blockedGeneral[uid] = true
				if w.reserved || l.reservedSlots == 0 {
					blockedReserved[uid] = true
				}
			}
			i++
			continue
		}
		p.dequeue(w)
		l.grant(p, w)
		p.waiting = slices.Delete(p.waiting, i, i+1)
		if l.fair && len(w.weights) == 1 {
			for uid := range w.weights {
				rotateGroupOnUID(p.waiting[i:], uid, w.group)
			}
		}
	}
}

func rotateGroupOnUID(waiting []*queryWait, uid, group string) {
	var indices []int
	var same, other []*queryWait
	for i, w := range waiting {
		if _, ok := w.weights[uid]; !ok {
			continue
		}
		// Multi-UID batches act as ordering barriers for every UID they touch.
		if len(w.weights) > 1 {
			break
		}
		indices = append(indices, i)
		if w.group == group {
			same = append(same, w)
		} else {
			other = append(other, w)
		}
	}
	if len(same) == 0 || len(other) == 0 {
		return
	}
	pos := 0
	for _, w := range other {
		waiting[indices[pos]] = w
		pos++
	}
	for _, w := range same {
		waiting[indices[pos]] = w
		pos++
	}
}
