package mcpgrafana

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// ErrDatasourceBusy reports saturation before any query is dispatched.
var ErrDatasourceBusy = errors.New("datasource_busy: concurrent query limit reached; back off before retrying")

// DatasourceLimiter is shared by all callers of one server. Its zero configuration
// is represented by a nil pointer in GrafanaConfig.
type DatasourceLimiter struct {
	mu     sync.Mutex
	limit  int
	reject bool
	scopes map[queryScope]*queryPool
}

type queryScope struct {
	target string
	org    int64
}

type queryPool struct {
	active  map[string]int
	waiting []*queryWait
}

type queryWait struct {
	weights map[string]int
	ready   chan struct{}
	granted bool
}

// NewDatasourceLimiter creates a process-local limit, or disables it for zero.
func NewDatasourceLimiter(limit int, reject bool) *DatasourceLimiter {
	if limit <= 0 {
		return nil
	}
	return &DatasourceLimiter{limit: limit, reject: reject, scopes: make(map[queryScope]*queryPool)}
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
	for uid, n := range weights {
		if uid == "" || n < 1 || n > l.limit {
			return nil, fmt.Errorf("datasource concurrency limit: expected 1 to %d queries per datasource; supply explicit UIDs and split larger batches", l.limit)
		}
	}
	key := queryScope{target, org}
	w := &queryWait{weights: weights, ready: make(chan struct{})}
	l.mu.Lock()
	p := l.scopes[key]
	if p == nil {
		p = &queryPool{active: make(map[string]int)}
		l.scopes[key] = p
	}
	if l.reject && !l.fits(p, w, nil) {
		l.mu.Unlock()
		return nil, ErrDatasourceBusy
	}
	p.waiting = append(p.waiting, w)
	l.schedule(p)
	if !w.granted && len(p.waiting) > 128 {
		p.waiting = slices.Delete(p.waiting, len(p.waiting)-1, len(p.waiting))
		l.mu.Unlock()
		return nil, errors.New("datasource query queue full; retry later")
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
			}
		} else {
			for i, v := range p.waiting {
				if v == w {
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
	wait, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	select {
	case <-w.ready:
		if err := wait.Err(); err != nil {
			release()
			return nil, err
		}
		return release, nil
	case <-wait.Done():
		release()
		return nil, fmt.Errorf("waiting for datasource concurrency slot: %w", wait.Err())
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
		w.granted = true
		close(w.ready)
	}
	clear(p.waiting[len(keep):])
	p.waiting = keep
}
