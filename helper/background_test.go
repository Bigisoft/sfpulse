package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	igPkg = "com.instagram.android"
	fbPkg = "com.facebook.katana"
)

func bgAnswer(op, list, roles string) string {
	return "SFPULSE-BG-OP\n" + op + "\nSFPULSE-BG-LIST\n" + list + "SFPULSE-BG-LISTED\nSFPULSE-BG-ROLES\n" + roles + "SFPULSE-BG-END\n"
}

const someList = "system-excidle,com.example.half,10011\nsystem,com.example.core,10012\nuser,com.example.other,10200\n"

func TestParseAllowList(t *testing.T) {
	user, system, known := parseAllowList(someList + "user,com.instagram.android,10201\r\n")
	if !known || !user[igPkg] || !user["com.example.other"] || !system["com.example.core"] {
		t.Errorf("user %v system %v known %v", user, system, known)
	}
	if user["com.example.half"] || system["com.example.half"] {
		t.Error("an app only half exempt counts as allowed")
	}
	for _, bad := range []string{"", "cmd: Can't find service: deviceidle", "Permission denied\n", "user,com.x.y"} {
		if _, _, known := parseAllowList(bad); known {
			t.Errorf("%q counts as a list", bad)
		}
	}
}

func TestParseEffectiveMode(t *testing.T) {
	for in, want := range map[string]string{
		"No operations.":                                                           "allow",
		"No operations.\nDefault mode: allow":                                      "allow",
		"No operations.\nDefault mode: ignore":                                     "ignore",
		"RUN_ANY_IN_BACKGROUND: ignore; rejectTime=+5s ago":                        "ignore",
		"RUN_ANY_IN_BACKGROUND: default":                                           "default",
		"Uid mode: RUN_ANY_IN_BACKGROUND: ignore\nRUN_ANY_IN_BACKGROUND: allow":    "ignore",
		"Uid mode: RUN_ANY_IN_BACKGROUND: allow\nRUN_ANY_IN_BACKGROUND: ignore; x": "ignore",
		"RUN_IN_BACKGROUND: ignore":                                                "",
		"Error: No UID for com.x.y in user 0":                                      "",
		"cmd: Can't find service: appops":                                          "",
		"":                                                                         "",
	} {
		if got := parseEffectiveMode(in, opRunAny); got != want {
			t.Errorf("parseEffectiveMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBackgroundStates(t *testing.T) {
	on := someList + "user," + igPkg + ",10201\n"
	for name, c := range map[string]struct {
		op, list, roles, state string
		fixed                  bool
	}{
		"optimized":          {"No operations.", someList, "", bgOptimized, false},
		"unrestricted":       {"RUN_ANY_IN_BACKGROUND: allow", on, "", bgUnrestricted, false},
		"restricted":         {"RUN_ANY_IN_BACKGROUND: ignore", someList, "", bgRestricted, false},
		"listed and ignored": {"RUN_ANY_IN_BACKGROUND: ignore", on, "", bgUnclear, false},
		"mode default":       {"RUN_ANY_IN_BACKGROUND: default", someList, "", bgUnclear, false},
		"listed by system":   {"No operations.", "system," + igPkg + ",10201\n", "", bgUnrestricted, true},
		"message app":        {"No operations.", someList, "com.example.dialer\n" + igPkg + "\n", bgUnrestricted, true},
	} {
		f := &fakeAndroid{answer: func(string) (string, error) { return bgAnswer(c.op, c.list, c.roles), nil }}
		r := newTestSleep(t, f, nil).background(igPkg)
		if !r.OK || r.State != c.state || r.Fixed != c.fixed || r.Asleep {
			t.Errorf("%s: %+v", name, r)
		}
		if len(f.scripts) != 1 || strings.Contains(f.scripts[0], "appops set") || strings.Contains(f.scripts[0], "whitelist '") {
			t.Errorf("%s: reading changes something: %q", name, f.scripts)
		}
	}
}

func TestBackgroundErrorsAreNotStates(t *testing.T) {
	whole := bgAnswer("No operations.", someList, "")
	for name, c := range map[string]struct {
		out, code string
		err       error
	}{
		"not running": {"AppSupport instance is not running.\n", "not-running", errTest},
		"cut off":     {whole[:strings.Index(whole, "SFPULSE-BG-ROLES")], "no-answer", errTest},
		"no app ops":  {bgAnswer("cmd: Can't find service: appops", someList, ""), "no-answer", nil},
		"no list":     {bgAnswer("No operations.", "cmd: Can't find service: deviceidle\n", ""), "no-answer", nil},
		"list failed": {strings.Replace(whole, "SFPULSE-BG-LISTED\n", "", 1), "no-answer", nil},
	} {
		f := &fakeAndroid{answer: func(string) (string, error) { return c.out, c.err }}
		m := newTestSleep(t, f, nil)
		for _, r := range []bgReply{m.background(igPkg), m.setBackground(igPkg, bgUnrestricted)} {
			if r.OK || r.Code != c.code || r.State != "" || r.Error == "" {
				t.Errorf("%s: %+v", name, r)
			}
		}
		for _, s := range f.scripts {
			if strings.Contains(s, "appops set") {
				t.Errorf("%s: changed something without knowing the state", name)
			}
		}
	}
}

func TestBackgroundRefusesWithoutAsking(t *testing.T) {
	f := &fakeAndroid{}
	m := newTestSleep(t, f, nil)
	for _, p := range []string{"", "x'; reboot; '", "com.a.b\nreboot", "-com.a.b", "com.not.installed", "com.instagram.android "} {
		if r := m.background(p); r.OK || r.Code != "system" {
			t.Errorf("read %q: %+v", p, r)
		}
		if r := m.setBackground(p, bgOptimized); r.OK {
			t.Errorf("set %q: %+v", p, r)
		}
	}
	for _, c := range []string{"", "Unrestricted", "unclear", "allow; reboot"} {
		if r := m.setBackground(igPkg, c); r.OK {
			t.Errorf("choice %q accepted", c)
		}
	}
	m.installed = func() map[string]bool { return map[string]bool{"org.sfbridge": true} }
	if r := m.setBackground("org.sfbridge", bgRestricted); r.OK {
		t.Error("restricted an app the phone needs")
	}
	if len(f.scripts) != 0 {
		t.Fatalf("Android was asked: %q", f.scripts)
	}
}

func TestSetBackgroundFixedChangesNothing(t *testing.T) {
	f := &fakeAndroid{answer: func(string) (string, error) {
		return bgAnswer("No operations.", "system,"+igPkg+",10201\n", ""), nil
	}}
	if r := newTestSleep(t, f, nil).setBackground(igPkg, bgRestricted); r.OK || len(f.scripts) != 1 {
		t.Errorf("%+v, %d scripts", r, len(f.scripts))
	}
}

// ---------- the scripts themselves, against a pretend Android ----------

// scriptAndroid runs the real scripts with sh. Android's commands are replaced
// by a small script that keeps app ops and the allow list in files.
type scriptAndroid struct {
	t   *testing.T
	dir string
	all []string
}

const pretendCmd = `#!/bin/sh
# usage: tool args...; state in $D: op.<pkg>.<op>, user, sdk.<pkg>
D=$(dirname "$0")
tool=$1; shift
case "$tool $1 $2" in
"cmd appops get")
  [ ! -e "$D/broken" ] || { echo "cmd: Can't find service: appops"; exit 20; }
  if [ -e "$D/op.$3.$4" ]; then echo "$4: $(cat "$D/op.$3.$4"); time=+1m ago"; else echo "No operations."; echo "Default mode: allow"; fi ;;
"cmd appops set")
  [ ! -e "$D/stuck" ] || exit 1
  if [ "$5" = allow ]; then rm -f "$D/op.$3.$4"; else echo "$5" > "$D/op.$3.$4"; fi ;;
"cmd deviceidle whitelist")
  touch "$D/user"
  case "$3" in
  "") echo "system,com.example.core,10012"; sed 's/.*/user,&,10200/' "$D/user" ;;
  =*) if grep -qxF -e "${3#=}" "$D/user"; then echo true; else echo false; fi ;;
  +*) grep -qxF -e "${3#+}" "$D/user" || echo "${3#+}" >> "$D/user"; echo "Added: ${3#+}" ;;
  -*) grep -vxF -e "${3#-}" "$D/user" > "$D/user.new"; mv "$D/user.new" "$D/user" ;;
  esac ;;
"dumpsys package "*) echo "    versionCode=1 minSdk=21 targetSdk=$(cat "$D/sdk.$2" 2>/dev/null || echo 34)" ;;
"am get-standby-bucket "*) echo 5 ;;
"am force-stop "*) [ ! -e "$D/unstoppable" ] || exit 1; echo "$2" >> "$D/stopped" ;;
esac
`

func newScriptAndroid(t *testing.T) *scriptAndroid {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh here")
	}
	a := &scriptAndroid{t: t, dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(a.dir, "android"), []byte(pretendCmd), 0755); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *scriptAndroid) shell(_ time.Duration, script string) (string, error) {
	a.all = append(a.all, script)
	for _, c := range []string{"cmd", "am", "dumpsys"} {
		script = strings.Replace(script, "/system/bin/"+c+" ", a.dir+"/android "+c+" ", -1)
	}
	script = strings.Replace(script, "/system/bin/grep", "grep", -1)
	if strings.Contains(script, "/system/bin/") {
		a.t.Fatalf("a command the pretend Android does not know:\n%s", script)
	}
	c := exec.Command("sh")
	c.Stdin = strings.NewReader(script)
	out, err := c.CombinedOutput()
	return string(out), err
}

func (a *scriptAndroid) put(name, content string) {
	a.t.Helper()
	if err := os.WriteFile(filepath.Join(a.dir, name), []byte(content+"\n"), 0644); err != nil {
		a.t.Fatal(err)
	}
}

// state gives "<RUN_ANY mode> <RUN_IN mode> <on the allow list>"
func (a *scriptAndroid) state(pkg string) string {
	r := []string{}
	for _, op := range []string{opRunAny, opRunIn} {
		m := readTrim(filepath.Join(a.dir, "op."+pkg+"."+op))
		if m == "" {
			m = "none"
		}
		r = append(r, m)
	}
	on := strings.Contains("\n"+readTrimRaw(filepath.Join(a.dir, "user")), "\n"+pkg+"\n")
	return fmt.Sprintf("%s %s %v", r[0], r[1], on)
}

func (a *scriptAndroid) android(pkg, choice string) { // what Android's own page writes
	a.t.Helper()
	mode, sign := "allow", "-"
	if choice == bgRestricted {
		mode = "ignore"
	} else if choice == bgUnrestricted {
		sign = "+"
	}
	script := "/system/bin/cmd appops set " + pkg + " " + opRunAny + " " + mode + "\n/system/bin/cmd deviceidle whitelist " + sign + pkg + "\n"
	if readTrim(filepath.Join(a.dir, "sdk."+pkg)) == "25" { // an app for Android 7
		script += "/system/bin/cmd appops set " + pkg + " " + opRunIn + " " + mode + "\n"
	}
	_, _ = a.shell(0, script)
}

func scriptSleep(t *testing.T) (*scriptAndroid, *sleepMgr) {
	a := newScriptAndroid(t)
	m := newTestSleep(t, &fakeAndroid{}, nil)
	m.shell = a.shell
	return a, m
}

func TestSetBackgroundWritesWhatAndroidWrites(t *testing.T) {
	for _, sdk := range []string{"34", "25"} {
		a, m := scriptSleep(t)
		a.put("sdk."+igPkg, sdk)
		inOp := "none"
		if sdk == "25" {
			inOp = "ignore" // only old apps get the second app op
		}
		for _, c := range []struct{ choice, want string }{
			{bgRestricted, "ignore " + inOp + " false"},
			{bgUnrestricted, "none none true"},
			{bgRestricted, "ignore " + inOp + " false"},
			{bgOptimized, "none none false"},
			{bgOptimized, "none none false"},
		} {
			if r := m.setBackground(igPkg, c.choice); !r.OK || r.State != c.choice {
				t.Fatalf("sdk %s, %s: %+v", sdk, c.choice, r)
			}
			if got := a.state(igPkg); got != c.want {
				t.Errorf("sdk %s, %s: Android has %q, want %q", sdk, c.choice, got, c.want)
			}
		}
		if _, err := os.Stat(filepath.Join(a.dir, "stopped")); err == nil {
			t.Error("a change stopped the app")
		}
	}
}

func TestBackgroundFollowsAndroidsPage(t *testing.T) {
	a, m := scriptSleep(t)
	for _, c := range []string{bgUnrestricted, bgRestricted, bgOptimized} {
		a.android(igPkg, c)
		if r := m.background(igPkg); r.State != c {
			t.Errorf("%s on Android's page shows as %+v", c, r)
		}
	}
}

func TestSetBackgroundReportsWhatAndroidKept(t *testing.T) {
	a, m := scriptSleep(t)
	a.put("stuck", "")
	if r := m.setBackground(igPkg, bgRestricted); r.OK || r.Code != "refused" {
		t.Errorf("a change Android refused is reported as done: %+v", r)
	}
	if r := m.background(igPkg); r.State != bgOptimized {
		t.Errorf("%+v", r)
	}
}

func TestSleepKeepsAndRestoresTheChoice(t *testing.T) {
	for _, c := range []string{bgUnrestricted, bgOptimized, bgRestricted} {
		a, m := scriptSleep(t)
		a.android(igPkg, c)
		before := a.state(igPkg)
		if err := m.put([]string{igPkg}); err != nil {
			t.Fatal(err)
		}
		if got := a.state(igPkg); got != "ignore ignore false" {
			t.Errorf("%s: asleep, but Android has %q", c, got)
		}
		if r := m.background(igPkg); !r.OK || !r.Asleep || r.State != c {
			t.Errorf("%s: asleep shows as %+v", c, r)
		}
		if err := m.put([]string{igPkg}); err != nil { // stopped again
			t.Fatal(err)
		}
		m2 := newSleepMgr(m.path, m.installed) // Pulse restarted
		m2.shell = a.shell
		if err := m2.wake(igPkg); err != nil {
			t.Fatal(err)
		}
		if got := a.state(igPkg); got != before {
			t.Errorf("%s: woke up with %q, had %q", c, got, before)
		}
		if r := m2.background(igPkg); r.Asleep || r.State != c {
			t.Errorf("%s: awake shows as %+v", c, r)
		}
	}
}

func TestChoiceWhileAsleep(t *testing.T) {
	for _, c := range []string{bgUnrestricted, bgOptimized, bgRestricted} {
		a, m := scriptSleep(t)
		if err := m.put([]string{igPkg}); err != nil {
			t.Fatal(err)
		}
		r := m.setBackground(igPkg, c)
		if !r.OK || !r.Asleep || r.State != c {
			t.Errorf("%s: %+v", c, r)
		}
		if got := a.state(igPkg); got != "ignore ignore false" || !m.asleep(igPkg) {
			t.Errorf("%s: the choice woke the app: %q", c, got)
		}
		if err := m.wake(igPkg); err != nil {
			t.Fatal(err)
		}
		if r := m.background(igPkg); r.Asleep || r.State != c {
			t.Errorf("%s: lost at the wake: %+v", c, r)
		}
	}
}

// The user changes a sleeping app on Android's own page.
func TestAndroidsPageWhileAsleep(t *testing.T) {
	for _, first := range []string{bgUnrestricted, bgRestricted} {
		for _, c := range []string{bgUnrestricted, bgOptimized} {
			for _, then := range []string{"wake", "stop again", "Android restart"} {
				a, m := scriptSleep(t)
				a.put("sdk."+igPkg, "25")
				a.android(igPkg, first)
				if err := m.put([]string{igPkg}); err != nil {
					t.Fatal(err)
				}
				a.android(igPkg, c)
				if r := m.background(igPkg); !r.Asleep || r.State != c {
					t.Errorf("%s: %+v", c, r)
				}
				switch then {
				case "stop again":
					if err := m.put([]string{igPkg}); err != nil {
						t.Fatal(err)
					}
					if got := a.state(igPkg); got != "ignore ignore false" {
						t.Errorf("stopped again, but %q", got)
					}
				case "Android restart":
					if _, err := a.shell(0, sleepReapplyLines([]string{igPkg})); err != nil {
						t.Fatal(err)
					}
				}
				if err := m.wake(igPkg); err != nil {
					t.Fatal(err)
				}
				if r := m.background(igPkg); r.Asleep || r.State != c {
					t.Errorf("%s, then %s, then %s: %+v", first, c, then, r)
				}
				if got, want := a.state(igPkg), fmt.Sprintf("none none %v", c == bgUnrestricted); got != want {
					t.Errorf("%s, then %s, then %s: Android has %q, want %q", first, c, then, got, want)
				}
			}
		}
	}
}

// Up to 1.6 Pulse left an app on the allow list when it put it to sleep and
// saved "default" for an app without a mode of its own.
func TestWakeEntryOfOlderPulse(t *testing.T) {
	a, m := scriptSleep(t)
	a.put("user", igPkg)
	a.put("op."+igPkg+"."+opRunAny, "ignore")
	a.put("op."+igPkg+"."+opRunIn, "ignore")
	m.store.Asleep[igPkg] = &sleepEntry{Since: "x", Ops: map[string]string{opRunAny: "default", opRunIn: "default"}, Bucket: 5}
	if r := m.background(igPkg); !r.Asleep || r.State != bgUnrestricted {
		t.Errorf("%+v", r)
	}
	if err := m.wake(igPkg); err != nil {
		t.Fatal(err)
	}
	if got := a.state(igPkg); got != "none none true" {
		t.Errorf("woke up with %q", got)
	}
}

func TestWakeThatAndroidDidNotTakeIsTriedAgain(t *testing.T) {
	for _, broken := range []string{"stuck", "broken"} {
		a, m := scriptSleep(t)
		a.android(igPkg, bgUnrestricted)
		if err := m.put([]string{igPkg}); err != nil {
			t.Fatal(err)
		}
		a.put(broken, "")
		if err := m.wake(igPkg); err == nil || !m.asleep(igPkg) {
			t.Fatalf("%s: forgotten although nothing was restored (%v)", broken, err)
		}
		os.Remove(filepath.Join(a.dir, broken))
		if err := m.wake(igPkg); err != nil {
			t.Fatal(err)
		}
		if r := m.background(igPkg); r.State != bgUnrestricted {
			t.Errorf("%s: %+v", broken, r)
		}
	}
}

// Without knowing what to give back nothing is stopped or changed, and an
// app already asleep keeps what was saved.
func TestStopWithoutAnswerChangesNothing(t *testing.T) {
	for _, asleep := range []bool{false, true} {
		a, m := scriptSleep(t)
		a.android(igPkg, bgUnrestricted)
		if asleep {
			if err := m.put([]string{igPkg}); err != nil {
				t.Fatal(err)
			}
		}
		before := a.state(igPkg)
		os.Remove(filepath.Join(a.dir, "stopped"))
		a.put("broken", "")
		if err := m.put([]string{igPkg}); err == nil {
			t.Error("reported as stopped")
		}
		if _, err := os.Stat(filepath.Join(a.dir, "stopped")); err == nil || a.state(igPkg) != before {
			t.Errorf("changed to %q", a.state(igPkg))
		}
		os.Remove(filepath.Join(a.dir, "broken"))
		if r := m.background(igPkg); r.Asleep != asleep || r.State != bgUnrestricted {
			t.Errorf("asleep %v: %+v", asleep, r)
		}
	}
}

func TestStopThatFailsChangesNothing(t *testing.T) {
	a, m := scriptSleep(t)
	a.android(igPkg, bgUnrestricted)
	a.put("unstoppable", "")
	if err := m.put([]string{igPkg}); err == nil || m.asleep(igPkg) || a.state(igPkg) != "none none true" {
		t.Errorf("%v, asleep %v, %q", err, m.asleep(igPkg), a.state(igPkg))
	}
}

func TestRestoreHookRetriesWhatFailed(t *testing.T) {
	s := restoreHookScript(nil, "x\n")
	i, j := strings.Index(s, "*SFPULSE-NOT-RESTORED*)"), strings.Index(s, "*\"SFPULSE restored\"*)")
	if i < 0 || j < i {
		t.Errorf("a failed restore must not delete the hook:\n%s", s)
	}
}

func TestRemovalWakesAllWithTheirChoice(t *testing.T) {
	a, m := scriptSleep(t)
	a.android(igPkg, bgUnrestricted)
	a.android(fbPkg, bgRestricted)
	if err := m.put([]string{igPkg, fbPkg}); err != nil {
		t.Fatal(err)
	}
	script := wakeAllScript(m.store)
	// the hook left behind runs the same lines inside $( )
	out, err := a.shell(0, "x=$(sh <<'EOF'\n"+script+"echo restored\nEOF\n)\necho \"$x\"\n")
	if err != nil || strings.Count(out, "SFPULSE-WOKE ") != 2 || !strings.Contains(out, "restored") {
		t.Fatalf("%v: %s", err, out)
	}
	if a.state(igPkg) != "none none true" || !strings.HasPrefix(a.state(fbPkg), "ignore ") {
		t.Errorf("restored: %q, %q", a.state(igPkg), a.state(fbPkg))
	}
}
