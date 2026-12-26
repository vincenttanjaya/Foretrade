package app

import (
	"slices"
	"sync"
	"time"
)

// Pulse knows when each background check last worked. A check that runs and
// fails does not count: its loop turns, but nothing is being watched.
type Pulse struct {
	now  func() time.Time
	born time.Time

	mu   sync.Mutex
	last map[string]time.Time
}

// NewPulse expects the checks named. now nil is the wall clock.
func NewPulse(now func() time.Time, checks ...string) *Pulse {
	if now == nil {
		now = time.Now
	}
	p := &Pulse{now: now, born: now(), last: map[string]time.Time{}}
	for _, c := range checks {
		p.last[c] = time.Time{}
	}
	return p
}

// Mark says that check has just worked. A nil Pulse takes it and forgets.
func (p *Pulse) Mark(check string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last[check] = p.now()
}

// Oldest is the time up to which every check has worked; false until each has once.
func (p *Pulse) Oldest() (at time.Time, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range p.last {
		if t.IsZero() {
			return time.Time{}, false
		}
		if at.IsZero() || t.Before(at) {
			at = t
		}
	}
	return at, len(p.last) > 0
}

// Stale names, sorted, the checks that have not worked for longer than limit;
// one that never has counts from the start.
func (p *Pulse) Stale(limit time.Duration) (out []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c, t := range p.last {
		if t.IsZero() {
			t = p.born
		}
		if p.now().Sub(t) > limit {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}
