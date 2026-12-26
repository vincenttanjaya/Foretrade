package app

import (
	"slices"
	"testing"
	"time"
)

func TestPulse(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	p := NewPulse(func() time.Time { return now }, "stops", "alerts")
	if _, ok := p.Oldest(); ok || len(p.Stale(time.Minute)) != 0 {
		t.Fatal("nothing has worked yet, and nothing is late yet")
	}
	p.Mark("alerts")
	now = now.Add(2 * time.Minute)
	if _, ok := p.Oldest(); ok || !slices.Equal(p.Stale(time.Minute), []string{"alerts", "stops"}) {
		t.Fatalf("stale %v", p.Stale(time.Minute))
	}
	p.Mark("stops")
	if at, ok := p.Oldest(); !ok || !at.Equal(now.Add(-2*time.Minute)) || !slices.Equal(p.Stale(time.Minute), []string{"alerts"}) {
		t.Fatalf("oldest %v %v, stale %v", at, ok, p.Stale(time.Minute))
	}
	var none *Pulse
	none.Mark("alerts") // package tests run without one
}
