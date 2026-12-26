package generator

import (
	"slices"
	"testing"
	"time"
)

var testConfig = Config{
	Start:    time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	Days:     3,
	Interval: 5 * time.Second,
	Servers:  4,
	Seed:     1,
}

func all(cfg Config) []Reading {
	g := New(cfg)
	var out []Reading
	for r, ok := g.Next(); ok; r, ok = g.Next() {
		out = append(out, r)
	}
	return out
}

func TestSeed(t *testing.T) {
	a := all(testConfig)
	if !slices.Equal(a, all(testConfig)) {
		t.Fatal("same seed gave different data")
	}
	other := testConfig
	other.Seed = 2
	if slices.Equal(a, all(other)) {
		t.Fatal("different seed gave the same data")
	}
}

func TestRangesAndOrder(t *testing.T) {
	var prev Reading
	for _, r := range all(testConfig) {
		if r.CPU < 0 || r.CPU > 100 || r.Memory < 0 || r.Memory > 100 || r.ResponseMS <= 0 {
			t.Fatalf("out of range: %+v", r)
		}
		if r.Time.Before(testConfig.Start) || !r.Time.Before(testConfig.End()) {
			t.Fatalf("outside the time range: %+v", r)
		}
		if r.Time.Before(prev.Time) || (r.Time.Equal(prev.Time) && r.ServerID <= prev.ServerID) {
			t.Fatalf("not in arrival order: %+v after %+v", r, prev)
		}
		prev = r
	}
}

func TestGaps(t *testing.T) {
	cfg := testConfig
	cfg.Days, cfg.Servers = 30, 4
	last := map[int32]time.Time{}
	count, longest := 0, time.Duration(0)
	for _, r := range all(cfg) {
		if before, seen := last[r.ServerID]; seen {
			longest = max(longest, r.Time.Sub(before))
		}
		last[r.ServerID] = r.Time
		count++
	}
	missing := 1 - float64(count)/float64(cfg.Slots()*cfg.Servers)
	if missing < 0.002 || missing > 0.01 {
		t.Fatalf("missing share = %.4f, want about 0.005", missing)
	}
	if longest < gapShortest {
		t.Fatalf("longest gap = %v, want a run of minutes", longest)
	}
}

func TestSpikes(t *testing.T) {
	prev := map[int32]Reading{}
	spikes := 0
	for _, r := range all(testConfig) {
		p, seen := prev[r.ServerID]
		if seen && r.CPU-p.CPU > 20 && r.ResponseMS-p.ResponseMS > 60 {
			spikes++
		}
		prev[r.ServerID] = r
	}
	if spikes == 0 {
		t.Fatal("no CPU spikes that also raise response time")
	}
}
