package app

import (
	"slices"
	"sync"
	"time"
)

// Pulse knows when each background check last worked. A check that runs and
// fails does not count: its loop turns, but nothing is being watched.
type Pulse struct {
	Now func() time.Time // nil → time.Now

	mu   sync.Mutex
	last map[string]time.Time
}

// NewPulse expects the checks named; each has until the limit of Stale to work a first time.
func NewPulse(checks ...string) *Pulse {
	p := &Pulse{last: map[string]time.Time{}}
	for _, c := range checks {
		p.last[c] = time.Time{}
	}
	return p
}

func (p *Pulse) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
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

// Stale names, sorted, the checks that have not worked within limit.
func (p *Pulse) Stale(limit time.Duration) []string {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for c, at := range p.last {
		if p.now().Sub(at) > limit {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}
