package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeAndroid stands in for the shell inside App Support: it records every
// script and answers with canned output.
type fakeAndroid struct {
	scripts []string
	answer  func(script string) (string, error)
}

func (f *fakeAndroid) shell(_ time.Duration, script string) (string, error) {
	f.scripts = append(f.scripts, script)
	if f.answer == nil {
		return "", nil
	}
	return f.answer(script)
}

func newTestSleep(t *testing.T, f *fakeAndroid, running map[string]bool) *sleepMgr {
	t.Helper()
	m := newSleepMgr(filepath.Join(t.TempDir(), "android-sleep.json"),
		func() map[string]bool {
			return map[string]bool{"com.facebook.katana": true, "com.instagram.android": true}
		})
	m.shell = f.shell
	m.running = func() map[string]bool { return running }
	return m
}

// sleepAnswer is what Android prints for the sleep script of one package
// whose appops were at their defaults and that App Support exempts from
// standby (bucket 5, so the move to restricted does not stick).
func sleepAnswer(pkg string) string {
	return "SFPULSE-PKG " + pkg + "\n" +
		"SFPULSE-OP RUN_ANY_IN_BACKGROUND\nNo operations.\n" +
		"SFPULSE-OP RUN_IN_BACKGROUND\nRUN_IN_BACKGROUND: allow; time=+2h1m ago\n" +
		"SFPULSE-BUCKET\n5\n" +
		"SFPULSE-STOPPED\n" +
		"SFPULSE-SET RUN_ANY_IN_BACKGROUND\nSFPULSE-SET RUN_IN_BACKGROUND\n" +
		"SFPULSE-BUCKETNOW\n5\n" +
		"SFPULSE-END\n"
}

func TestSleepScriptStopsAndRestricts(t *testing.T) {
	s := sleepScript([]string{"com.facebook.katana"})
	for _, want := range []string{
		"cmd appops get 'com.facebook.katana' RUN_ANY_IN_BACKGROUND",
		"am get-standby-bucket 'com.facebook.katana'",
		"am force-stop 'com.facebook.katana'",
		"cmd appops set 'com.facebook.katana' RUN_ANY_IN_BACKGROUND ignore",
		"cmd appops set 'com.facebook.katana' RUN_IN_BACKGROUND ignore",
		"am set-standby-bucket 'com.facebook.katana' restricted",
		"cmd deviceidle whitelist '=com.facebook.katana'",
		"cmd deviceidle whitelist '-com.facebook.katana'",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("sleep script lacks %q:\n%s", want, s)
		}
	}
	// the previous values must be read before they are changed
	if strings.Index(s, "appops get") > strings.Index(s, "appops set") {
		t.Errorf("appops are read after they are set")
	}
	if strings.Index(s, "whitelist '=") > strings.Index(s, "whitelist '-") {
		t.Errorf("the allow list is read after it is changed")
	}
}

func TestParseSleepOutput(t *testing.T) {
	r := parseSleepOutput(sleepAnswer("com.facebook.katana") + strings.Replace(
		strings.Replace(sleepAnswer("com.instagram.android"), "\n5\nSFPULSE-STOPPED", "\n10\nSFPULSE-STOPPED", 1),
		"SFPULSE-BUCKETNOW\n5", "SFPULSE-BUCKETNOW\n45", 1))
	fb := r["com.facebook.katana"]
	if fb == nil || !fb.stopped {
		t.Fatalf("facebook not reported stopped: %+v", fb)
	}
	if fb.ops["RUN_ANY_IN_BACKGROUND"] != "default" || fb.ops["RUN_IN_BACKGROUND"] != "allow" {
		t.Errorf("previous modes: %v", fb.ops)
	}
	if fb.bucket != 5 || fb.bucketNow != 5 || fb.opsSet != 2 {
		t.Errorf("facebook bucket %d -> %d, ops set %d", fb.bucket, fb.bucketNow, fb.opsSet)
	}
	ig := r["com.instagram.android"]
	if ig == nil || ig.bucket != 10 || ig.bucketNow != 45 {
		t.Errorf("instagram: %+v", ig)
	}
}

func TestParseAppopsMode(t *testing.T) {
	cases := map[string]string{
		"No operations.":                "default",
		"RUN_ANY_IN_BACKGROUND: ignore": "ignore",
		"Uid mode: RUN_ANY_IN_BACKGROUND: allow\nRUN_ANY_IN_BACKGROUND: ignore; time=+1m ago": "ignore",
		"RUN_ANY_IN_BACKGROUND: allow; rejectTime=+5s ago":                                    "allow",
		"Error: something odd": "default",
	}
	for in, want := range cases {
		if got := parseAppopsMode(in, "RUN_ANY_IN_BACKGROUND"); got != want {
			t.Errorf("parseAppopsMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPutRemembersAndSurvivesRestart(t *testing.T) {
	f := &fakeAndroid{answer: func(string) (string, error) { return sleepAnswer("com.facebook.katana"), nil }}
	m := newTestSleep(t, f, nil)
	if err := m.put([]string{"com.facebook.katana"}); err != nil {
		t.Fatal(err)
	}
	if !m.asleep("com.facebook.katana") {
		t.Fatal("not asleep after put")
	}
	// a new manager on the same file (helper restart, Pulse update) still knows it
	m2 := newSleepMgr(m.path, m.installed)
	if !m2.asleep("com.facebook.katana") {
		t.Fatal("asleep state not kept on disk")
	}
	e := m2.store.Asleep["com.facebook.katana"]
	if e.Ops["RUN_IN_BACKGROUND"] != "allow" || e.Bucket != 5 || e.SetBucket {
		t.Errorf("stored entry: %+v", e)
	}
}

func TestPutAgainKeepsFirstValues(t *testing.T) {
	answer := sleepAnswer("com.facebook.katana")
	f := &fakeAndroid{answer: func(string) (string, error) { return answer, nil }}
	m := newTestSleep(t, f, nil)
	if err := m.put([]string{"com.facebook.katana"}); err != nil {
		t.Fatal(err)
	}
	// stopped again while asleep: Android now reports Pulse's own "ignore"
	// for both app ops
	answer = strings.Replace(answer, "RUN_IN_BACKGROUND: allow", "RUN_IN_BACKGROUND: ignore", 1)
	answer = strings.Replace(answer, "No operations.", "RUN_ANY_IN_BACKGROUND: ignore", 1)
	if err := m.put([]string{"com.facebook.katana"}); err != nil {
		t.Fatal(err)
	}
	if got := m.store.Asleep["com.facebook.katana"].Ops["RUN_IN_BACKGROUND"]; got != "allow" {
		t.Errorf("second stop overwrote the saved mode with %q", got)
	}
}

func TestPutFailsWhenNotStopped(t *testing.T) {
	f := &fakeAndroid{answer: func(string) (string, error) { return "", errTest }}
	m := newTestSleep(t, f, nil)
	if err := m.put([]string{"com.facebook.katana"}); err == nil {
		t.Fatal("no error although Android did not answer")
	}
	if m.asleep("com.facebook.katana") {
		t.Fatal("remembered an app that was not stopped")
	}
}

func TestPutRefusesBadNames(t *testing.T) {
	f := &fakeAndroid{}
	m := newTestSleep(t, f, nil)
	if err := m.put([]string{"x'; reboot; '"}); err == nil {
		t.Fatal("accepted a bad package name")
	}
	if len(f.scripts) != 0 {
		t.Fatal("ran a script for a bad package name")
	}
}

func TestParseActivities(t *testing.T) {
	out := `ACTIVITY MANAGER ACTIVITIES (dumpsys activity activities)
Display #0 (activities from top to bottom):
  * Task{4b1 #12 type=standard A=10123:com.facebook.katana}
    * Hist  #0: ActivityRecord{a1b2c3 u0 com.facebook.katana/.LoginActivity t12}
  * Task{9 #1 type=home}
      ActivityRecord{77 u0 com.jolla.apkd/.Launcher t1}
  mResumedActivity: ActivityRecord{a1b2c3 u0 com.facebook.katana/.LoginActivity t12}
`
	a := parseActivities(out)
	if !a["com.facebook.katana"] || !a["com.jolla.apkd"] {
		t.Errorf("activities: %v", a)
	}
	if a["com.instagram.android"] {
		t.Errorf("instagram has no activity")
	}
}

func asleepWith(t *testing.T, f *fakeAndroid, running map[string]bool, pkgs ...string) *sleepMgr {
	t.Helper()
	m := newTestSleep(t, f, running)
	for _, p := range pkgs {
		m.store.Asleep[p] = &sleepEntry{Since: "x", Ops: map[string]string{"RUN_ANY_IN_BACKGROUND": "default", "RUN_IN_BACKGROUND": "allow"},
			Bucket: 10, SetBucket: true}
	}
	return m
}

func TestCheckWakesAppTheUserOpened(t *testing.T) {
	f := &fakeAndroid{answer: func(s string) (string, error) {
		if strings.Contains(s, "dumpsys activity activities") {
			return "  * Hist  #0: ActivityRecord{1 u0 com.facebook.katana/.MainActivity t3}\n", nil
		}
		return "SFPULSE-WOKE com.facebook.katana\n", nil
	}}
	m := asleepWith(t, f, map[string]bool{"com.facebook.katana": true}, "com.facebook.katana")
	m.check()
	if m.asleep("com.facebook.katana") {
		t.Fatal("still asleep after the user opened it")
	}
	wake := f.scripts[len(f.scripts)-1]
	for _, want := range []string{
		// "default" was saved for "no mode of its own"; Android would take it
		// as a mode that is not allowed, so its own default is written
		"cmd appops set 'com.facebook.katana' RUN_ANY_IN_BACKGROUND allow",
		"cmd appops set 'com.facebook.katana' RUN_IN_BACKGROUND allow",
		"am set-standby-bucket 'com.facebook.katana' active",
	} {
		if !strings.Contains(wake, want) {
			t.Errorf("wake script lacks %q:\n%s", want, wake)
		}
	}
	if strings.Contains(wake, "force-stop") {
		t.Errorf("wake script stops the app the user just opened")
	}
}

func TestCheckStopsAgainWhenStartedInBackground(t *testing.T) {
	f := &fakeAndroid{answer: func(s string) (string, error) {
		if strings.Contains(s, "dumpsys") {
			return "  * Hist  #0: ActivityRecord{1 u0 com.jolla.apkd/.Launcher t1}\n", nil
		}
		return "", nil
	}}
	m := asleepWith(t, f, map[string]bool{"com.facebook.katana": true}, "com.facebook.katana")
	m.check()
	for _, s := range f.scripts {
		if strings.Contains(s, "force-stop") {
			t.Fatal("stopped at the first sighting: an app the user is opening could be hit")
		}
	}
	m.check()
	stopped := false
	for _, s := range f.scripts {
		if strings.Contains(s, "am force-stop 'com.facebook.katana'") {
			stopped = true
		}
	}
	if !stopped {
		t.Fatal("not stopped again after running in the background twice")
	}
	if !m.asleep("com.facebook.katana") {
		t.Fatal("dropped from the list by a background start")
	}
}

func TestCheckIdleCostsNoAttach(t *testing.T) {
	f := &fakeAndroid{}
	m := asleepWith(t, f, map[string]bool{"com.other.app": true}, "com.facebook.katana")
	m.check()
	if len(f.scripts) != 0 {
		t.Fatalf("attached to Android although no sleeping app runs: %v", f.scripts)
	}
	m2 := newTestSleep(t, f, map[string]bool{"com.facebook.katana": true})
	m2.check()
	if len(f.scripts) != 0 {
		t.Fatal("attached to Android with nothing asleep")
	}
}

func TestCheckForgetsUninstalledApps(t *testing.T) {
	f := &fakeAndroid{}
	m := asleepWith(t, f, nil, "com.removed.app")
	m.check()
	if m.asleep("com.removed.app") {
		t.Fatal("kept an app that is no longer installed")
	}
}

func TestReapplyScript(t *testing.T) {
	s := sleepReapplyLines([]string{"com.facebook.katana", "bad name"})
	if !strings.Contains(s, "cmd appops set 'com.facebook.katana' RUN_ANY_IN_BACKGROUND ignore") {
		t.Errorf("reapply lacks appops:\n%s", s)
	}
	if strings.Contains(s, "bad name") {
		t.Errorf("reapply embeds a bad name")
	}
	if strings.Contains(s, "force-stop") {
		t.Errorf("reapply force-stops: not needed, Android keeps the stopped state")
	}
}

func TestGuardScriptCarriesSleepLines(t *testing.T) {
	s := guardScript(nil, []string{"com.facebook.katana"})
	i := strings.Index(s, "appops set 'com.facebook.katana'")
	j := strings.Index(s, "b1=$(")
	if i < 0 || j < 0 || i < j {
		t.Errorf("sleep lines must follow the boot check so they cannot make the guard late:\n%s", s)
	}
}

var errTest = errors.New("no answer")
