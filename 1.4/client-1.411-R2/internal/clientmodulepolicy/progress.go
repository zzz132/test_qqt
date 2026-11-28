package clientmodulepolicy

import (
	"context"
	"sync"
	"time"
)

type Progress struct {
	Checked     int    `json:"checked"`
	Total       int    `json:"total"`
	Discovering bool   `json:"discovering"`
	Path        string `json:"path,omitempty"`
}
type progressKey struct{}

// The callback is serialized, including parallel inspection workers. Unknown
// totals are reported as such; a recovery recheck starts a fresh scan.
func WithProgress(ctx context.Context, report func(Progress)) context.Context {
	return context.WithValue(ctx, progressKey{}, report)
}

type progressCounter struct {
	mu             sync.Mutex
	checked, total int
	discovering    bool
	last           time.Time
	report         func(Progress)
}

func newProgressCounter(ctx context.Context) *progressCounter {
	report, _ := ctx.Value(progressKey{}).(func(Progress))
	p := &progressCounter{discovering: true, report: report}
	if report != nil {
		report(Progress{Discovering: true})
	}
	return p
}
func (p *progressCounter) update(checked, queued int, done bool, path string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checked += checked
	p.total += queued
	if done {
		p.discovering = false
	}
	if p.report != nil && (done || (!p.discovering && p.checked == p.total) || time.Since(p.last) >= 100*time.Millisecond) {
		p.last = time.Now()
		p.report(Progress{p.checked, p.total, p.discovering, path})
	}
}
