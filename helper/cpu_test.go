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
