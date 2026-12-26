package main

import (
	"strings"
	"testing"
	"time"
)

// restartingAndroid: the sleeping app is always back in the background (no
// activity), as Android does with the selected autofill service.
func restartingAndroid(reason string) *fakeAndroid {
	return &fakeAndroid{answer: func(s string) (string, error) {
		switch {
		case strings.Contains(s, "dumpsys activity activities"):
			return "  * Hist  #0: ActivityRecord{1 u0 com.jolla.apkd/.Launcher t1}\n", nil
		case strings.Contains(s, "autofill_service"):
			return reason, nil
		}
		return "", nil
	}}
}

func countStops(f *fakeAndroid, pkg string) int {
	n := 0
	for _, s := range f.scripts {
		if strings.Contains(s, "am force-stop '"+pkg+"'") {
			n++
		}
	}
	return n
}

func TestCheckBacksOffWhenAndroidKeepsRestarting(t *testing.T) {
	pkg := "com.facebook.katana"
	f := restartingAndroid("SFPULSE-AUTOFILL\n" + pkg + "/org.x.AutofillService\nSFPULSE-A11Y\nnull\nSFPULSE-NOTIF\n\nSFPULSE-IME\ncom.jolla.keyboard/.Ime\nSFPULSE-END\n")
	m := asleepWith(t, f, map[string]bool{pkg: true}, pkg)
	clock := time.Unix(1800000000, 0)
	m.now = func() time.Time { return clock }
	for i := 0; i < 40; i++ {
		m.check()
		clock = clock.Add(sleepInterval)
	}
	if n := countStops(f, pkg); n != sleepGiveUpCount-1 {
		t.Fatalf("stopped again %d times, want %d before backing off", n, sleepGiveUpCount-1)
	}
	if !m.asleep(pkg) {
		t.Fatal("backing off keeps the app on the sleeping list (its background limits stay)")
	}
	e := m.store.Asleep[pkg]
	if !e.GaveUp || e.Reason != "autofill" {
		t.Fatalf("entry after backing off: %+v", e)
	}
	// it is remembered across a helper restart
	m2 := newSleepMgr(m.path, m.installed)
	if e2 := m2.store.Asleep[pkg]; e2 == nil || !e2.GaveUp || e2.Reason != "autofill" {
		t.Fatalf("not kept on disk: %+v", e2)
	}
}

func TestCheckLooksLessOftenAtAppsItGaveUpOn(t *testing.T) {
	pkg := "com.facebook.katana"
	f := restartingAndroid("")
	m := asleepWith(t, f, map[string]bool{pkg: true}, pkg)
	m.store.Asleep[pkg].GaveUp = true
	for i := 0; i < 12; i++ {
		m.check()
	}
	dumps := 0
	for _, s := range f.scripts {
		if strings.Contains(s, "dumpsys activity") {
			dumps++
		}
	}
	if dumps != 12/sleepGaveUpEvery {
		t.Fatalf("%d activity checks in 12 rounds, want %d", dumps, 12/sleepGaveUpEvery)
	}
	if countStops(f, pkg) != 0 {
		t.Fatal("an app Pulse gave up on is not stopped again")
	}
}

func TestStopAgainResetsTheBackOff(t *testing.T) {
	pkg := "com.facebook.katana"
	f := &fakeAndroid{answer: func(string) (string, error) { return sleepAnswer(pkg), nil }}
	m := asleepWith(t, f, nil, pkg)
	m.store.Asleep[pkg].GaveUp, m.store.Asleep[pkg].Reason = true, "autofill"
	m.store.Asleep[pkg].Restarts = []int64{1, 2}
	m.store.Asleep[pkg].Since, m.store.Asleep[pkg].Remind = "2026-01-01T08:00:00Z", remindDone
	if err := m.put([]string{pkg}); err != nil {
		t.Fatal(err)
	}
	e := m.store.Asleep[pkg]
	if e.GaveUp || e.Reason != "" || len(e.Restarts) != 0 {
		t.Fatalf("stopping it again in Pulse tries again from the start: %+v", e)
	}
	// it was running in between, so its sleep and the reminder start anew
	if since, err := time.Parse(time.RFC3339, e.Since); err != nil || time.Since(since) > time.Minute || e.Remind != "" {
		t.Fatalf("not asleep anew: %+v", e)
	}
}

func TestParseRestartReason(t *testing.T) {
	out := "SFPULSE-AUTOFILL\nnull\nSFPULSE-A11Y\ncom.a/.S:org.mozilla.firefox/.A11y\nSFPULSE-NOTIF\ncom.b/.N\nSFPULSE-IME\ncom.c/.I\nSFPULSE-END\n"
	if got := parseRestartReason(out, "org.mozilla.firefox"); got != "accessibility" {
		t.Errorf("got %q", got)
	}
	if got := parseRestartReason(out, "com.c"); got != "keyboard" {
		t.Errorf("got %q", got)
	}
	if got := parseRestartReason(out, "com.b"); got != "notifications" {
		t.Errorf("got %q", got)
	}
	if got := parseRestartReason(out, "org.mozilla"); got != "" {
		t.Errorf("a package name prefix must not match: %q", got)
	}
}

func TestWakeRestoresWithoutOpening(t *testing.T) {
	pkg := "com.facebook.katana"
	f := &fakeAndroid{answer: func(string) (string, error) { return "SFPULSE-WOKE " + pkg + "\n", nil }}
	m := asleepWith(t, f, nil, pkg)
	if err := m.wake(pkg); err != nil {
		t.Fatal(err)
	}
	if m.asleep(pkg) {
		t.Fatal("still asleep after Wake")
	}
	if s := f.scripts[len(f.scripts)-1]; !strings.Contains(s, "appops set '"+pkg+"' RUN_IN_BACKGROUND allow") || strings.Contains(s, "am start") {
		t.Fatalf("wake script: %s", s)
	}
	if err := m.wake("com.not.asleep"); err == nil {
		t.Fatal("waking an app that is not asleep is an error")
	}
}

func TestSleepingList(t *testing.T) {
	f := &fakeAndroid{}
	m := asleepWith(t, f, nil, "com.instagram.android", "com.facebook.katana")
	m.store.Asleep["com.instagram.android"].GaveUp = true
	l := m.list()
	if len(l) != 2 || l[0].Pkg != "com.facebook.katana" || !l[1].GaveUp {
		t.Fatalf("list: %+v", l)
	}
}
