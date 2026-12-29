package main

import (
	"path/filepath"
	"testing"
	"time"
)

type nightTest struct {
	*nightTracker
	t     *testing.T
	marks sleepMarks
}

func newNightTest(t *testing.T) *nightTest {
	return &nightTest{t: t, nightTracker: newNightTracker(filepath.Join(t.TempDir(), "nights.json")),
		marks: sleepMarks{ok: true, sources: map[string]wakeCount{}}}
}

// clock is a time on 10 March (or the days after, hours above 24).
func clock(hour, min int) int64 {
	return time.Date(2026, 3, 10, hour, min, 0, 0, time.Local).Unix()
}

func (n *nightTest) edge(at int64, pct int, charger bool) edge {
	m := n.marks
	m.sources = map[string]wakeCount{}
	for k, v := range n.marks.sources {
		m.sources[k] = v
	}
	return edge{at: at, pct: pct, charger: charger, marks: m}
}

func testBusy(cpu map[string]float64) []nightApp {
	out := []nightApp{}
	for id, s := range cpu {
		out = append(out, nightApp{ID: id, Secs: s})
	}
	return out
}

// rest is one stretch with the screen off.
func (n *nightTest) rest(from, to int64, fromPct, toPct int, slept float64, woken int64) {
	n.screenOff(n.edge(from, fromPct, false))
	n.marks.slept += slept
	n.marks.sleeps += woken
	w := n.marks.sources["wakeup1"]
	n.marks.sources["wakeup1"] = wakeCount{"WLAN interrupt", w.n + woken}
	n.screenOn(n.edge(to, toPct, false), testBusy)
}

func TestNightReport(t *testing.T) {
	n := newNightTest(t)
	n.rest(clock(23, 40), clock(27, 0), 80, 77, 6000, 100)
	n.minute(clock(27, 1), 60, false, true, nil)
	n.rest(clock(27, 10), clock(31, 10), 77, 74, 12000, 112) // looked at it for ten minutes at 3
	r := n.reply(clock(31, 11))                              // it is still the current rest
	l := r.Last
	if l == nil || l.Start != clock(23, 40) || l.End != clock(31, 10) {
		t.Fatalf("last night: %+v", l)
	}
	if l.Lost != 6 || l.Rate != 0.8 || l.Woken != 212 || l.SleptPct != 68.2 || r.Usual != -1 {
		t.Fatalf("figures: %+v usual %v", l, r.Usual)
	}
	if len(l.WokenBy) != 1 || l.WokenBy[0].Name != "Wi-Fi" {
		t.Fatalf("woken by: %+v", l.WokenBy)
	}
	n.minute(clock(31, 13), 60, false, true, nil)
	if n.st.Cur != nil || len(n.st.Nights) != 1 {
		t.Fatalf("not closed: %+v", n.st)
	}
	// kept over a restart of the service, and only for a day
	again := newNightTracker(n.path)
	if r := again.reply(clock(35, 0)); r.Last == nil || r.Last.Lost != 6 {
		t.Fatalf("after a restart: %+v", r.Last)
	}
	if r := again.reply(clock(31+25, 0)); r.Last != nil || len(r.Nights) != 1 {
		t.Fatalf("an old night shown as the last: %+v", r)
	}
}

func TestNightNotEveryRest(t *testing.T) {
	n := newNightTest(t)
	n.rest(clock(13, 0), clock(18, 0), 80, 78, 1, 1) // an afternoon
	n.minute(clock(18, 5), 60, false, false, nil)
	n.rest(clock(22, 0), clock(24, 30), 78, 77, 1, 1) // short
	n.minute(clock(25, 5), 60, false, false, nil)
	if r := n.reply(clock(25, 6)); r.Last != nil || len(r.Nights) != 0 {
		t.Fatalf("not nights: %+v", r)
	}
}

func TestNightMorningUseEndsIt(t *testing.T) {
	n := newNightTest(t)
	n.rest(clock(23, 0), clock(30, 30), 80, 77, 1, 1)
	n.rest(clock(30, 31), clock(31, 0), 77, 77, 1, 1) // a glance at 6:30
	n.rest(clock(31, 10), clock(36, 0), 76, 70, 1, 1) // ten minutes of use, then the morning
	r := n.reply(clock(36, 1))
	if r.Last == nil || r.Last.End != clock(31, 0) || r.Last.Lost != 3 {
		t.Fatalf("last night: %+v", r.Last)
	}
}

func TestNightOnCharger(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(clock(23, 0), 40, false))
	n.minute(clock(24, 0), 0, true, false, nil)
	d, onBattery := n.screenOn(n.edge(clock(31, 0), 38, false), testBusy)
	if !d.ok || onBattery {
		t.Fatal("a rest on the charger must not count as on battery")
	}
	if l := n.reply(clock(31, 1)).Last; l == nil || !l.Charged || l.Lost != 0 || l.Rate != 0 {
		t.Fatalf("charged night: %+v", l)
	}
}

func TestNightUnknownCounters(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(clock(23, 0), 80, false))
	n.marks = sleepMarks{}
	n.screenOn(n.edge(clock(31, 0), 75, false), testBusy)
	if l := n.reply(clock(31, 1)).Last; l == nil || l.Lost != 5 || l.SleptPct != -1 || len(l.WokenBy) != 0 {
		t.Fatalf("without counters: %+v", l)
	}
}

func TestNightBusyApps(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(clock(23, 0), 80, false))
	n.minute(clock(23, 1), 30, false, false, map[string]float64{"a:used.before": 50})
	n.minute(clock(23, 2), 0, false, true, map[string]float64{"a:night": 40})
	n.minute(clock(26, 2), 0, false, true, map[string]float64{"a:night": 20, "a:none": 0})
	n.screenOn(n.edge(clock(31, 0), 78, false), testBusy)
	l := n.reply(clock(31, 1)).Last
	if l == nil || !l.Android || len(l.Busy) != 1 || l.Busy[0].ID != "a:night" || l.Busy[0].Secs != 60 {
		t.Fatalf("busy: %+v", l)
	}
}

func TestNightUsual(t *testing.T) {
	n := newNightTest(t)
	for d, lost := range []int{2, 4, 20, 8} { // over ten hours each
		h := 24 * d
		n.rest(clock(h+21, 0), clock(h+31, 0), 80, 80-lost, 1, 1)
		n.minute(clock(h+31, 5), 60, false, false, nil)
	}
	r := n.reply(clock(24*3+32, 0))
	if r.Last == nil || r.Last.Rate != 0.8 || r.Usual != 0.4 || len(r.Nights) != 4 {
		t.Fatalf("usual: %+v last %+v", r.Usual, r.Last)
	}
}

func TestNightClockSetBack(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(clock(23, 0), 80, false))
	if d, _ := n.screenOn(n.edge(clock(20, 0), 79, false), testBusy); d.ok || n.st.Cur != nil {
		t.Fatal("a rest with a negative length was kept")
	}
	n.minute(clock(20, 1), 60, false, false, nil)
	n.rest(clock(23, 0), clock(31, 0), 79, 70, 1, 1)
	if n.reply(clock(31, 1)).Last == nil {
		t.Fatal("no report afterwards")
	}
}

func TestNightPluggedInInTheMorning(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(clock(23, 0), 80, false))
	d, onBattery := n.screenOn(n.edge(clock(31, 0), 74, true), testBusy)
	if !d.ok || !onBattery {
		t.Fatal("the night was on battery")
	}
	n.screenOff(n.edge(clock(31, 1), 74, true)) // goes on on the charger
	n.minute(clock(31, 30), 0, true, false, nil)
	n.screenOn(n.edge(clock(32, 0), 90, true), testBusy)
	if l := n.reply(clock(32, 1)).Last; l == nil || l.Charged || l.Lost != 6 || l.End != clock(31, 0) {
		t.Fatalf("last night: %+v", l)
	}
}

func TestNightUnpluggedAtBedtime(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(clock(21, 0), 40, true))
	n.screenOn(n.edge(clock(23, 0), 90, false), testBusy)
	n.screenOff(n.edge(clock(23, 1), 90, false))
	if _, onBattery := n.screenOn(n.edge(clock(31, 0), 85, false), testBusy); !onBattery {
		t.Fatal("the night was on battery")
	}
	if l := n.reply(clock(31, 1)).Last; l == nil || l.Charged || l.Lost != 5 || l.Start != clock(23, 1) {
		t.Fatalf("last night: %+v", l)
	}
}

func TestNightServiceRestart(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(clock(23, 0), 80, false))
	n.stop(n.edge(clock(23, 50), 79, false), testBusy)
	n.nightTracker = newNightTracker(n.path)
	n.rest(clock(23, 50)+3, clock(31, 0), 79, 74, 1, 1)
	if l := n.reply(clock(31, 1)).Last; l == nil || l.Start != clock(23, 0) || l.Lost != 6 {
		t.Fatalf("last night: %+v", l)
	}
}

func TestNightTwoRests(t *testing.T) {
	n := newNightTest(t)
	n.rest(clock(22, 0), clock(26, 30), 80, 77, 1, 1)
	n.minute(clock(27, 5), 60, false, false, nil)
	n.rest(clock(27, 10), clock(31, 0), 75, 73, 1, 1)
	if r := n.reply(clock(31, 1)); len(r.Nights) != 1 || r.Last == nil || r.Last.End != clock(26, 30) {
		t.Fatalf("nights: %+v", r)
	}
}

func TestNightLevelNotRead(t *testing.T) {
	n := newNightTest(t)
	n.rest(clock(23, 0), clock(31, 0), 80, -1, 1, 1)
	if l := n.reply(clock(31, 1)).Last; l == nil || l.Lost != -1 || l.Rate != 0 {
		t.Fatalf("last night: %+v", l)
	}
}

// The gauge may go up by one without a charger.
func TestNightLevelWentUpByOne(t *testing.T) {
	for _, c := range []struct {
		to     int
		nights bool
	}{{81, false}, {82, true}} {
		n := newNightTest(t)
		n.screenOff(n.edge(clock(23, 0), 80, false))
		_, onBattery := n.screenOn(n.edge(clock(27, 0), c.to, false), testBusy)
		if onBattery == c.nights || n.st.Cur.Charged != c.nights {
			t.Fatalf("up to %d: on battery %v, %+v", c.to, onBattery, n.st.Cur)
		}
		n.rest(clock(27, 1), clock(31, 0), c.to, 76, 1, 1)
		l := n.reply(clock(31, 1)).Last
		if l == nil || !c.nights && (l.Start != clock(23, 0) || l.Lost != 4) {
			t.Fatalf("up to %d: %+v", c.to, l)
		}
	}
}

// The clock can start in 1970 and be corrected during a rest.
func TestNightClockCorrected(t *testing.T) {
	n := newNightTest(t)
	n.screenOff(n.edge(3600, 80, false))
	if d, _ := n.screenOn(n.edge(clock(9, 0), 79, false), testBusy); d.ok || n.st.Cur != nil || len(n.st.Nights) != 0 {
		t.Fatalf("a rest of decades was kept: %+v", n.st)
	}
	if r := n.reply(clock(9, 1)); r.Last != nil {
		t.Fatalf("reported: %+v", r.Last)
	}
	n.rest(clock(23, 0), clock(31, 0), 79, 70, 1, 1)
	if l := n.reply(clock(31, 1)).Last; l == nil || l.Lost != 9 {
		t.Fatalf("afterwards: %+v", l)
	}
	n = newNightTest(t) // left alone for days
	n.rest(clock(23, 0), clock(23+3*24, 0), 80, 40, 1, 1)
	if l := n.reply(clock(23+3*24, 1)).Last; l == nil || l.Lost != 40 {
		t.Fatalf("three days: %+v", l)
	}
}
