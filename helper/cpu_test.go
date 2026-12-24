package main

import (
	"testing"
	"time"
)

// Two scans a few milliseconds apart (a refresh right after a stop or a sort
// change) measure noise: the second gives the first one's figures again.
func TestCPURatesReusedWithinASecond(t *testing.T) {
	tr := &cpuTracker{last: map[int]cpuMark{}, ncpu: 1}
	e := &procEntry{start: 7}
	t0 := time.Unix(1000, 0)
	tr.rates([]sample{{pid: 1, ticks: 100, e: e}}, 0, 0, t0)

	got, _ := tr.rates([]sample{{pid: 1, ticks: 150, e: e}}, 0, 0, t0.Add(2*time.Second))
	if got[1] != 25 {
		t.Fatalf("50 ticks in 2 s on one core: want 25 %%, got %v", got[1])
	}
	got, _ = tr.rates([]sample{{pid: 1, ticks: 151, e: e}}, 0, 0, t0.Add(2*time.Second+10*time.Millisecond))
	if got[1] != 25 {
		t.Fatalf("10 ms later: want the last figure 25 %%, got %v", got[1])
	}
	got, _ = tr.rates([]sample{{pid: 1, ticks: 170, e: e}}, 0, 0, t0.Add(4*time.Second))
	if got[1] != 10 {
		t.Fatalf("the base stays the scan 2 s ago: want 10 %%, got %v", got[1])
	}
	got, _ = tr.rates([]sample{{pid: 1, ticks: 5, e: &procEntry{start: 9}}}, 0, 0, t0.Add(4*time.Second+10*time.Millisecond))
	if _, ok := got[1]; ok {
		t.Fatalf("a reused pid gets no old figure, got %v", got[1])
	}
}

// The whole machine's share follows the same rule.
func TestCPUTotalReusedWithinASecond(t *testing.T) {
	tr := &cpuTracker{last: map[int]cpuMark{}, ncpu: 1}
	t0 := time.Unix(1000, 0)
	tr.rates(nil, 100, 1000, t0)
	if _, total := tr.rates(nil, 300, 2000, t0.Add(2*time.Second)); total != 20 {
		t.Fatalf("want 20 %%, got %v", total)
	}
	if _, total := tr.rates(nil, 310, 2010, t0.Add(2*time.Second+10*time.Millisecond)); total != 20 {
		t.Fatalf("10 ms later: want 20 %%, got %v", total)
	}
}

// The first scan's mark, then a scan half a second later: that one measures.
// A scan a few milliseconds after the mark (another caller during the
// half-second look) gives no figures and does not become the cached ones.
func TestCPUMarkThenRates(t *testing.T) {
	tr := &cpuTracker{last: map[int]cpuMark{}, ncpu: 1}
	e := &procEntry{start: 7}
	t0 := time.Unix(1000, 0)
	tr.mark([]sample{{pid: 1, ticks: 100, e: e}}, 0, 0, t0)
	got, _ := tr.rates([]sample{{pid: 1, ticks: 101, e: e}}, 0, 0, t0.Add(5*time.Millisecond))
	if len(got) != 0 {
		t.Fatalf("5 ms after the mark: want no figures, got %v", got)
	}
	got, _ = tr.rates([]sample{{pid: 1, ticks: 125, e: e}}, 0, 0, t0.Add(500*time.Millisecond))
	if got[1] != 50 {
		t.Fatalf("25 ticks in 0.5 s from the mark: want 50 %%, got %v", got[1])
	}
}

// A mark after a pause drops the figures from before it.
func TestCPUMarkDropsOldFigures(t *testing.T) {
	tr := &cpuTracker{last: map[int]cpuMark{}, ncpu: 1}
	e := &procEntry{start: 7}
	t0 := time.Unix(1000, 0)
	tr.rates([]sample{{pid: 1, ticks: 100, e: e}}, 0, 0, t0)
	tr.rates([]sample{{pid: 1, ticks: 150, e: e}}, 0, 0, t0.Add(2*time.Second))
	t1 := t0.Add(60 * time.Second)
	tr.mark([]sample{{pid: 1, ticks: 900, e: e}}, 0, 0, t1)
	got, _ := tr.rates([]sample{{pid: 1, ticks: 900, e: e}}, 0, 0, t1.Add(10*time.Millisecond))
	if len(got) != 0 {
		t.Fatalf("after the mark: want no figures from before the pause, got %v", got)
	}
}

// A mark takes the machine's counters too, so its share after a pause is
// measured from the mark, not from the old scan.
func TestCPUMarkTakesTotals(t *testing.T) {
	tr := &cpuTracker{last: map[int]cpuMark{}, ncpu: 1, lastBusy: 5, lastTotal: 50}
	t0 := time.Unix(1000, 0)
	tr.mark(nil, 100, 1000, t0)
	if _, total := tr.rates(nil, 150, 1500, t0.Add(500*time.Millisecond)); total != 10 {
		t.Fatalf("want 10 %% since the mark, got %v", total)
	}
}
