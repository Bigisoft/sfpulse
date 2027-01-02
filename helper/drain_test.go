package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type drainTest struct {
	*drainWatch
	t   *testing.T
	now int64
	got []drainFinding
}

func newDrainTest(t *testing.T) *drainTest {
	return &drainTest{t: t, now: clock(1, 0), drainWatch: newDrainWatch(filepath.Join(t.TempDir(), "drain.json"))}
}

// run lets minutes pass with the screen off; app uses share of one core and
// the battery loses rate % per hour.
func (d *drainTest) run(minutes int, app string, share, rate float64) {
	for i := 0; i < minutes; i++ {
		d.step(drainMinute{}, app, share, rate)
	}
}

func (d *drainTest) step(m drainMinute, app string, share, rate float64) {
	d.now += 60
	m.now, m.dt = d.now, 60
	m.lost, m.gauge = rate/60, rate/60
	m.cpu = map[string]float64{app: share * 60}
	d.got = append(d.got, d.minute(m)...)
}

// want checks and forgets what was found so far, as "id" or "" for the battery.
func (d *drainTest) want(ids ...string) {
	d.t.Helper()
	var got []string
	for _, f := range d.got {
		got = append(got, f.id)
	}
	if fmt.Sprint(got) != fmt.Sprint(ids) {
		d.t.Fatalf("found %q, want %q", got, ids)
	}
	d.got = nil
}

func TestDrainBusyAppOncePerDay(t *testing.T) {
	d := newDrainTest(t)
	d.run(29, "a:stuck", 1, 1)
	d.want()
	d.run(1, "a:stuck", 1, 1)
	if len(d.got) != 1 || d.got[0].cpu != 1800 || d.got[0].secs != 1800 || d.got[0].until != d.now {
		t.Fatalf("figures: %+v", d.got)
	}
	d.want("a:stuck")
	d.run(10*60, "a:stuck", 1, 1)
	d.want()
	// a restart of the service does not repeat it
	d.drainWatch = newDrainWatch(d.path)
	d.run(60, "a:stuck", 1, 1)
	d.want()
	d.now += 24 * 3600
	d.run(30, "a:stuck", 1, 1)
	d.want("a:stuck")
}

func TestDrainNormalUseIsQuiet(t *testing.T) {
	d := newDrainTest(t)
	d.run(24*60, "a:music", 0.12, 2)
	d.want()
}

func TestDrainOnlyScreenOffOnBattery(t *testing.T) {
	d := newDrainTest(t)
	for i := 0; i < 200; i++ {
		d.step(drainMinute{screen: 60}, "a:game", 2, 20)
		d.step(drainMinute{screen: 5}, "a:game", 2, 20)
		d.step(drainMinute{charging: true}, "a:game", 2, 20)
		d.step(drainMinute{call: true}, "a:game", 2, 20)
	}
	d.want()
	// a look at the phone in between does not hide a stuck app
	d = newDrainTest(t)
	d.run(20, "a:stuck", 1, 1)
	d.step(drainMinute{screen: 30}, "a:stuck", 1, 1)
	d.run(10, "a:stuck", 1, 1)
	d.want("a:stuck")
	// but charging starts it over
	d = newDrainTest(t)
	d.run(20, "a:stuck", 1, 1)
	d.step(drainMinute{charging: true}, "a:stuck", 1, 1)
	d.run(20, "a:stuck", 1, 1)
	d.want()
}

func TestDrainOldMinutesDoNotCount(t *testing.T) {
	d := newDrainTest(t)
	d.run(20, "a:stuck", 1, 1)
	for i := 0; i < 90; i++ {
		d.step(drainMinute{screen: 60}, "a:stuck", 0, 1)
	}
	d.run(20, "a:stuck", 1, 1)
	d.want()
}

// days lets days pass: quiet hours and then one busy hour each.
func (d *drainTest) days(n, quiet int, app string, idle, idleRate, busy, busyRate float64) (warned int) {
	for i := 0; i < n; i++ {
		d.run(quiet*60, app, idle, idleRate)
		d.run(60, app, busy, busyRate)
		d.now += int64(23-quiet) * 3600
		d.step(drainMinute{charging: true}, app, 0, 0)
		d.now -= 60
	}
	warned = len(d.got)
	d.got = nil
	return
}

func TestDrainLearnsPerApp(t *testing.T) {
	d := newDrainTest(t)
	d.days(drainKnown, 8, "a:heavy", 0.01, 0.3, 0.4, 1) // below the start limit: normal for it
	d.run(30, "a:heavy", 0.7, 1)                        // would be over the start limit
	d.want()
	d = newDrainTest(t)
	d.days(drainKnown, 8, "a:light", 0.01, 0.3, 0.02, 1)
	d.run(30, "a:light", 0.3, 1) // below the start limit, but far from normal for it
	d.want("a:light")
}

func TestDrainOneQuietNightTeachesNothing(t *testing.T) {
	d := newDrainTest(t)
	d.run(20*60, idAndroidSys, 0.01, 0.3)
	d.run(60, idAndroidSys, 0.3, 4)
	d.want()
	d.days(drainKnown, 8, idAndroidSys, 0.01, 0.3, 0.02, 0.3)
	d.run(30, idAndroidSys, 0.4, 1) // it works for all Android apps
	d.want()
}

func TestDrainDailyHabitBecomesNormal(t *testing.T) {
	d := newDrainTest(t)
	d.days(10, 16, "a:x", 0.005, 0.3, 0.005, 0.3)
	if n := d.days(10, 16, "a:x", 0.005, 0.3, 0.3, 1); n < 1 || n > 5 {
		t.Fatalf("app warnings in ten days of a new habit: %d", n)
	}
	if n := d.days(20, 16, "a:x", 0.005, 0.3, 0.3, 1); n != 0 {
		t.Fatalf("still %d app warnings later", n)
	}
	if n := d.days(10, 16, "a:x", 0.005, 0.3, 0.1, 6); n < 1 || n > 5 {
		t.Fatalf("battery warnings in ten days of a new habit: %d", n)
	}
	if n := d.days(20, 16, "a:x", 0.005, 0.3, 0.1, 6); n != 0 {
		t.Fatalf("still %d battery warnings later", n)
	}
}

func TestDrainOneBadNightIsNotNormal(t *testing.T) {
	d := newDrainTest(t)
	d.days(10, 8, "a:light", 0.01, 0.3, 0.01, 0.3)
	d.run(10*60, "a:light", 1, 1)
	d.want("a:light")
	d.now += 24 * 3600
	d.run(30, "a:light", 0.3, 1)
	d.want("a:light")
}

func TestDrainLimitsStayInReach(t *testing.T) {
	d := newDrainTest(t)
	d.days(30, 8, "a:heavy", 0.01, 2, 0.45, 8)
	d.got = nil
	d.run(30, "a:heavy", 1, 8)
	d.want("a:heavy")
	d.days(1, 1, "a:x", 0.01, 1, 0.01, 1)
	d.now += 24 * 3600
	d.run(60, "a:x", 0.01, 15)
	d.want("")
}

func TestDrainBattery(t *testing.T) {
	d := newDrainTest(t)
	d.run(60, "a:x", 0.01, 6)
	if len(d.got) != 1 || d.got[0].rate != 6 || d.got[0].usual != 0 {
		t.Fatalf("figures: %+v", d.got)
	}
	d.want("")
	d.run(120, "a:x", 0.01, 6)
	d.want()

	d = newDrainTest(t)
	d.days(drainKnown, 8, "a:x", 0.01, 0.3, 0.01, 0.3)
	d.run(60, "a:x", 0.01, 3.5) // under the start limit, over what is learned
	if len(d.got) != 1 || d.got[0].usual != 0.3 {
		t.Fatalf("figures: %+v", d.got)
	}
	d.want("")
}

func TestDrainWhileAsleep(t *testing.T) {
	d := newDrainTest(t)
	d.now += 2 * 3600 // one interval; the screen came on at its end
	d.got = d.minute(drainMinute{now: d.now, dt: 2 * 3600, screen: 20, lost: 0.4, gauge: 15})
	if len(d.got) != 1 || d.got[0].rate != 7.5 {
		t.Fatalf("found: %+v", d.got)
	}
	d = newDrainTest(t)
	d.now += 2 * 3600
	d.got = d.minute(drainMinute{now: d.now, dt: 2 * 3600, lost: 0.4, gauge: 2})
	d.want()
}

func TestDrainBatteryNeedsTheGauge(t *testing.T) {
	d := newDrainTest(t)
	for i := 0; i < 60; i++ { // the current says a lot, the gauge did not move
		d.now += 60
		d.got = append(d.got, d.minute(drainMinute{now: d.now, dt: 60, lost: 0.1, gauge: 0})...)
	}
	d.want()
}

func TestDrainAppExplainsTheBattery(t *testing.T) {
	d := newDrainTest(t)
	d.run(120, "a:stuck", 1, 8)
	d.want("a:stuck")
}

func TestDrainSwitch(t *testing.T) {
	d := newDrainTest(t)
	if !d.on() {
		t.Fatal("off at first")
	}
	if d.setOn(false) || newDrainWatch(d.path).on() {
		t.Fatal("not switched off for good")
	}
	d.run(60, "a:stuck", 1, 8)
	d.want()
	d.setOn(true)
	d.run(60, "a:stuck", 1, 8)
	d.want("a:stuck")
}

func TestDrainLongSleep(t *testing.T) {
	d := newDrainTest(t)
	d.now += 3 * 3600
	got := d.minute(drainMinute{now: d.now, dt: 3 * 3600, cpu: map[string]float64{"a:x": 60}, lost: 0.5, gauge: 1})
	if len(got) != 0 {
		t.Fatalf("a long sleep: %+v", got)
	}
}

func TestDrainForgetsApps(t *testing.T) {
	d := newDrainTest(t)
	d.run(30, "a:gone", 0.1, 1)
	d.now += 40 * 24 * 3600
	d.run(60, "a:here", 0.1, 1)
	if d.st.Apps["a:gone"] != nil || d.st.Apps["a:here"] == nil {
		t.Fatalf("kept: %v", d.st.Apps)
	}
	if n := d.st.Apps["a:here"].Days; len(n) != 1 || n[0].Runs != 2 {
		t.Fatalf("days: %+v", n)
	}
}

func TestDrainText(t *testing.T) {
	at := time.Date(2026, 3, 10, 2, 40, 0, 0, time.Local).Unix()
	title, body := drainText(drainFinding{id: "a:x", cpu: 1290, secs: 1800, until: at}, "Example Chat")
	if title != "Example Chat is unusually busy" ||
		body != "21 min of processor time in 30 min with the screen off, until 02:40. Tap to look." {
		t.Errorf("app: %q %q", title, body)
	}
	title, body = drainText(drainFinding{id: idAndroidSys, cpu: 1800, secs: 1800, until: at}, "Android system")
	if title != "Android system is unusually busy" || !strings.HasSuffix(body, "Restarting Android support can help.") {
		t.Errorf("Android: %q %q", title, body)
	}
	title, body = drainText(drainFinding{rate: 4.2, usual: 0.3, secs: 3600, until: at}, "")
	if title != "The battery drains faster than usual" ||
		body != "About 4.2% per hour with the screen off, until 02:40. Usual: 0.3%. Tap to look." {
		t.Errorf("battery: %q %q", title, body)
	}
	title, body = drainText(drainFinding{rate: 6, secs: 3600, until: at}, "")
	if title != "The battery drains fast" || body != "About 6.0% per hour with the screen off, until 02:40. Tap to look." {
		t.Errorf("battery, nothing learned: %q %q", title, body)
	}
}

// A level that could not be read is 0, which is no drop to nothing.
func TestDrainLevelNotRead(t *testing.T) {
	for _, c := range []struct{ last, now, want int }{{80, 78, 2}, {80, 80, 0}, {79, 80, 0}, {80, 0, 0}, {0, 80, 0}, {0, 0, 0}, {80, -1, 0}} {
		if got := levelDrop(c.last, c.now); got != c.want {
			t.Errorf("from %d to %d: %d, want %d", c.last, c.now, got, c.want)
		}
	}
	d := newDrainTest(t)
	for i := 0; i < 60; i++ { // the current alone says a lot
		last, now := 80, 80
		if i == 30 {
			now = 0
		} else if i == 31 {
			last = 0
		}
		d.now += 60
		d.got = append(d.got, d.minute(drainMinute{now: d.now, dt: 60, lost: 0.1, gauge: float64(levelDrop(last, now))})...)
	}
	d.want()
	for _, day := range d.st.Bat {
		if day.Max > 6.1 { // 6 is what the current says
			t.Fatalf("learned: %+v", d.st.Bat)
		}
	}
}

// What an app is known to use was learned when much of it still counted as
// Sailfish OS. The limits learned from that must not warn about the same use
// under the app's own name; higher ones stay.
func TestDrainLearnedBeforeAppsGotAllTheirUse(t *testing.T) {
	at := func(day, hour int) int64 { return time.Date(2027, 3, day, hour, 0, 0, 0, time.Local).Unix() }
	path := filepath.Join(t.TempDir(), "drain.json")
	old := drainState{Apps: map[string]*drainApp{"quiet": {}, "busy": {}}}
	for i := 1; i <= 20; i++ {
		day := time.Unix(at(i, 12), 0).Format("2006-01-02")
		old.Apps["quiet"].Days = append(old.Apps["quiet"].Days, drainDay{Day: day, Max: 0.01, Sum: 0.1, Runs: 10})
		old.Apps["busy"].Days = append(old.Apps["busy"].Days, drainDay{Day: day, Max: 0.28, Sum: 2, Runs: 10})
	}
	old.Apps["quiet"].Seen, old.Apps["busy"].Seen = at(20, 20), at(20, 20)
	if err := writeJSONAtomic(path, old); err != nil {
		t.Fatal(err)
	}
	d := &drainTest{t: t, now: at(21, 1), drainWatch: newDrainWatch(path)}
	d.run(35, "quiet", 0.3, 1)
	d.run(35, "busy", 0.7, 1) // normal for it, above what a new app may use
	d.want()
	d.run(60, "quiet", 0.6, 1)
	d.want("quiet")

	// the date survives a restart, and after a week the learned limits count
	for day := 22; day <= 28; day++ {
		d = &drainTest{t: t, now: at(day, 1), drainWatch: newDrainWatch(path)}
		d.run(35, "quiet", 0.02, 1)
		d.want()
	}
	d = &drainTest{t: t, now: at(29, 1), drainWatch: newDrainWatch(path)}
	d.run(35, "quiet", 0.3, 1)
	d.want("quiet")
}
