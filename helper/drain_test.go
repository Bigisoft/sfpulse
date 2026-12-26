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

func TestDrainLearnsPerApp(t *testing.T) {
	d := newDrainTest(t)
	d.run(30*drainKnown, "a:heavy", 0.4, 1) // below the start limit: this is normal for it
	d.want()
	d.run(30, "a:heavy", 0.7, 1) // would be over the start limit
	d.want()
	d.run(30*drainKnown, "a:light", 0.01, 1)
	d.want()
	d.run(30, "a:light", 0.3, 1) // below the start limit, but far from normal for it
	d.want("a:light")
}

func TestDrainStuckIsAlwaysFound(t *testing.T) {
	d := newDrainTest(t)
	d.run(30*drainKnown, "a:heavy", 0.45, 1)
	d.run(30, "a:heavy", 1, 1)
	d.want("a:heavy")
}

func TestDrainOneBadNightIsNotNormal(t *testing.T) {
	d := newDrainTest(t)
	d.run(30*drainKnown, "a:light", 0.01, 0.3)
	d.run(10*60, "a:light", 1, 1)
	d.want("a:light")
	d.now += 24 * 3600
	d.run(30, "a:light", 0.3, 1)
	d.want("a:light")
	// a change that stays is taken as normal after some days
	for i := 0; i < 10; i++ {
		d.now += 24 * 3600
		d.run(60, "a:light", 0.3, 1)
	}
	d.got = nil
	d.now += 24 * 3600
	d.run(60, "a:light", 0.3, 1)
	d.want()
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
	d.run(60*drainKnown, "a:x", 0.01, 0.3)
	d.want()
	d.run(60, "a:x", 0.01, 3.5) // under the start limit, over what is learned
	if len(d.got) != 1 || d.got[0].usual != 0.3 {
		t.Fatalf("figures: %+v", d.got)
	}
	d.want("")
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
	if n := len(d.st.Apps["a:here"].Normal); n != 2 {
		t.Fatalf("values: %d", n)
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
