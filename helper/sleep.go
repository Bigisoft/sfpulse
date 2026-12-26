package main

import (
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Keeping Android apps asleep.
//
// A plain "am force-stop" does not last: push messages, jobs, alarms and
// other apps start a stopped app again within minutes. So stopping an
// Android app in Pulse puts it to sleep, and it stays asleep until the user
// opens it again:
//
//   - stop: one attach runs a script inside Android that first reads the
//     app's RUN_ANY_IN_BACKGROUND and RUN_IN_BACKGROUND app ops and its
//     standby bucket, then force-stops it, sets both app ops to "ignore"
//     (Android's own "background restricted": no jobs, alarms or background
//     services), takes it off Android's battery allow list (an app on it may
//     run jobs and alarms whatever its app ops say) and asks for the
//     "restricted" standby bucket. App Support
//     exempts every app from standby (bucket 5), and Android does not move
//     an exempted app, so the bucket is best effort and only restored when
//     the move stuck. The previous values are kept in android-sleep.json,
//     which survives reboots and Pulse updates;
//   - keep asleep: while something is asleep the helper looks every few
//     seconds which Android packages have processes (host /proc, no attach).
//     Only when a sleeping app has one does it ask Android for its activity
//     list. An app the user opened has an activity record (Android creates it
//     before it starts the process, and apps cannot start activities from the
//     background); one started by a push message or an alarm has none. An app
//     seen running twice in a row without an activity is force-stopped again;
//   - back off: some apps Android itself keeps binding (the selected autofill
//     service, an accessibility service, a notification listener, the
//     keyboard), and the background limits do not stop that. Such an app
//     comes back within a minute every time. After sleepGiveUpCount stops
//     within sleepGiveUpWindow Pulse stops force-stopping it, keeps its
//     background limits, notes why (one look at Android's settings) and the
//     app says so. It still wakes when the user opens it (checked every
//     sleepGaveUpEvery rounds) and stopping it in Pulse again starts over;
//   - wake: an app with an activity was opened by the user. Its saved app ops
//     and bucket are restored, it goes back on the allow list when it was on
//     it, and it is dropped from the list; from then on it behaves normally
//     until it is stopped in Pulse again. When its app op is no longer
//     "ignore" the user changed it on Android's battery page while it slept:
//     then that newer choice stays (see also background.go);
//   - Android restart: the boot guard (bootguard.go) sets the app ops again
//     at each App Support start, before Android wakes the apps. Android
//     itself keeps them and the stopped state across restarts; this is the
//     belt to those braces. An app changed on Android's battery page while it
//     slept is left as chosen there.
const (
	sleepFile      = stateDir + "/android-sleep.json"
	sleepInterval  = 10 * time.Second
	sleepTimeout   = 30 * time.Second
	sleepBgStrikes = 2 // sightings in the background before stopping again

	sleepGiveUpCount  = 3                // background restarts within the window before backing off
	sleepGiveUpWindow = 15 * time.Minute // window for those restarts
	sleepGaveUpEvery  = 6                // rounds between looks at an app Pulse backed off from
)

var (
	sleepOps     = []string{"RUN_ANY_IN_BACKGROUND", "RUN_IN_BACKGROUND"}
	appopsModes  = map[string]bool{"allow": true, "ignore": true, "deny": true, "default": true, "foreground": true}
	bucketByNum  = map[int]string{10: "active", 20: "working_set", 30: "frequent", 40: "rare", 45: "restricted"}
	activityRe   = regexp.MustCompile(`ActivityRecord\{[0-9a-f]+ u\d+ ([A-Za-z][A-Za-z0-9_.]*)/`)
	firstIntRe   = regexp.MustCompile(`-?\d+`)
	errNoAndroid = fmt.Errorf("Android support is not running")
)

const bucketRestricted = 45

type sleepEntry struct {
	Since     string            `json:"since"`
	Ops       map[string]string `json:"ops"`       // app op -> mode before Pulse changed it
	Bucket    int               `json:"bucket"`    // standby bucket before (0: unknown)
	SetBucket bool              `json:"setBucket"` // Pulse moved it to restricted
	Allow     bool              `json:"allow"`     // it was on Android's battery allow list

	Restarts []int64 `json:"restarts,omitempty"` // when it was stopped again lately (unix time)
	GaveUp   bool    `json:"gaveUp,omitempty"`   // Android keeps starting it: no longer stopped again
	Reason   string  `json:"reason,omitempty"`   // why, when known: autofill, accessibility, notifications, keyboard
	Remind   string  `json:"remind,omitempty"`   // the reminder after a day (reminder.go)
}

type sleepStore struct {
	Asleep    map[string]*sleepEntry `json:"asleep"`
	RemindOff bool                   `json:"remindOff,omitempty"` // the switch for the reminders
}

type sleepMgr struct {
	op    sync.Mutex // one round of Android commands at a time
	mu    sync.Mutex // store and bgSeen
	path  string
	store sleepStore
	// bgSeen counts the checks in a row that found a sleeping app running
	// without an activity
	bgSeen map[string]int

	shell     func(timeout time.Duration, script string) (string, error) // sh inside Android
	running   func() map[string]bool                                     // packages with processes
	installed func() map[string]bool                                     // third-party packages
	now       func() time.Time
	round     int // check rounds, for the slower look at apps Pulse backed off from
}

// androidShell runs a script with Android's shell inside App Support.
func androidShell(timeout time.Duration, script string) (string, error) {
	return runStdin(timeout, script, attachCmd, "/system/bin/sh")
}

func newSleepMgr(path string, installed func() map[string]bool) *sleepMgr {
	m := &sleepMgr{path: path, bgSeen: map[string]int{}, shell: androidShell, running: runningAndroid, installed: installed,
		now: time.Now}
	if err := readJSONFile(path, &m.store); err != nil || m.store.Asleep == nil {
		m.store.Asleep = map[string]*sleepEntry{}
	}
	for p, e := range m.store.Asleep {
		if e == nil || !pkgRe.MatchString(p) {
			delete(m.store.Asleep, p)
		}
	}
	return m
}

func (m *sleepMgr) asleep(pkg string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.store.Asleep[pkg] != nil
}

// packages returns the sleeping packages, sorted.
func (m *sleepMgr) packages() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.store.Asleep))
	for p := range m.store.Asleep {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// saveLocked writes the store; m.mu is held.
func (m *sleepMgr) saveLocked() {
	if err := writeJSONAtomic(m.path, &m.store); err != nil {
		log.Printf("save %s: %v", m.path, err)
	}
}

// ---------- scripts (package names are checked with pkgRe, which allows no quotes) ----------

// sleepScript first reads what is there. An app whose settings cannot be read
// is left alone (SFPULSE-UNREADABLE): Pulse could not give them back. The same
// goes for one that could not be force-stopped.
func sleepScript(pkgs []string) string {
	var b strings.Builder
	for _, p := range pkgs {
		q := "'" + p + "'"
		b.WriteString("echo 'SFPULSE-PKG " + p + "'\nok=1\n")
		for _, op := range sleepOps {
			b.WriteString("v=$(/system/bin/cmd appops get " + q + " " + op + " 2>&1)\n" +
				"echo 'SFPULSE-OP " + op + "'\necho \"$v\"\n" +
				"case \"$v\" in (*\"" + op + ": \"*|*\"No operations\"*) ;; (*) ok=0 ;; esac\n")
		}
		b.WriteString("v=$(/system/bin/cmd deviceidle whitelist '=" + p + "' 2>&1)\n" +
			"echo SFPULSE-ALLOW\necho \"$v\"\ncase \"$v\" in (true|false) ;; (*) ok=0 ;; esac\n")
		b.WriteString("echo SFPULSE-BUCKET\n/system/bin/am get-standby-bucket " + q + " 2>&1\n")
		b.WriteString("if [ $ok = 0 ]; then echo SFPULSE-UNREADABLE\n")
		b.WriteString("elif /system/bin/am force-stop " + q + "; then echo SFPULSE-STOPPED\n")
		for _, op := range sleepOps {
			b.WriteString("/system/bin/cmd appops set " + q + " " + op + " ignore && echo 'SFPULSE-SET " + op + "'\n")
		}
		b.WriteString("/system/bin/cmd deviceidle whitelist '-" + p + "' >/dev/null 2>&1\n")
		b.WriteString("/system/bin/am set-standby-bucket " + q + " restricted >/dev/null 2>&1\nfi\n")
		b.WriteString("echo SFPULSE-BUCKETNOW\n/system/bin/am get-standby-bucket " + q + " 2>&1\n")
		b.WriteString("echo SFPULSE-END\n")
	}
	return b.String()
}

// wakeMode is the app op mode a sleeping app gets back. "default" is what
// parseAppopsMode saves when the app had no mode of its own; written to
// Android it would be a mode of its own, which counts as restricted in the
// background (no foreground services). So it is written as "allow", which is
// Android's default for these app ops and what its battery page writes.
func wakeMode(e *sleepEntry, op string) string {
	if mode := e.Ops[op]; appopsModes[mode] && mode != "default" {
		return mode
	}
	return "allow"
}

// wakeScript gives the saved settings back. SFPULSE-WOKE is only printed when
// that worked, so a wake that Android did not take is tried again. Every
// "case" pattern has its opening bracket because the script can also end up
// inside $( ) (restoreHookScript).
func wakeScript(pkg string, e *sleepEntry) string {
	var b strings.Builder
	q := "'" + pkg + "'"
	set := func(op string) string {
		return "/system/bin/cmd appops set " + q + " " + op + " " + wakeMode(e, op) + " >/dev/null 2>&1 || ok=0\n"
	}
	b.WriteString("ok=1\ncase \"$(/system/bin/cmd appops get " + q + " " + opRunAny + " 2>&1)\" in\n")
	b.WriteString("(*\"" + opRunAny + ": ignore\"*)\n" + set(opRunIn))
	if e.Allow {
		b.WriteString("/system/bin/cmd deviceidle whitelist '+" + pkg + "' >/dev/null 2>&1 || ok=0\n")
	}
	// last, so that a wake that failed half way still counts as asleep
	b.WriteString("[ $ok = 1 ] && { " + strings.TrimSuffix(set(opRunAny), "\n") + "; }\n;;\n")
	// changed on Android's battery page while it slept: that choice stays. The
	// page sets RUN_IN_BACKGROUND too, but only for old apps; the others ignore it.
	b.WriteString("(*\"" + opRunAny + ": \"*|*\"No operations\"*)\n" +
		"/system/bin/cmd appops set " + q + " " + opRunIn + " allow >/dev/null 2>&1 || ok=0\n;;\n")
	b.WriteString("(*\"No UID for\"*|*\"Unknown package\"*) ;;\n") // no longer installed: nothing to restore
	b.WriteString("(*) ok=0 ;;\nesac\n")
	if name, ok := bucketByNum[e.Bucket]; e.SetBucket && ok {
		b.WriteString("/system/bin/am set-standby-bucket " + q + " " + name + " >/dev/null 2>&1\n")
	}
	b.WriteString("if [ $ok = 1 ]; then echo 'SFPULSE-WOKE " + pkg + "'; else echo SFPULSE-NOT-RESTORED; fi\n")
	return b.String()
}

func forceStopScript(pkgs []string) string {
	var b strings.Builder
	for _, p := range pkgs {
		b.WriteString("/system/bin/am force-stop '" + p + "' >/dev/null 2>&1\n")
	}
	return b.String()
}

// sleepReapplyLines sets the app ops of the sleeping apps again; the boot
// guard runs them at each App Support start. No force-stop: Android keeps
// the stopped state across restarts and no app runs yet.
func sleepReapplyLines(pkgs []string) string {
	var b strings.Builder
	for _, p := range pkgs {
		if !pkgRe.MatchString(p) {
			continue
		}
		b.WriteString("case \"$(/system/bin/cmd appops get '" + p + "' " + opRunAny + " 2>&1)\" in\n(*\"" + opRunAny + ": ignore\"*)\n")
		for _, op := range sleepOps {
			b.WriteString("/system/bin/cmd appops set '" + p + "' " + op + " ignore >/dev/null 2>&1\n")
		}
		b.WriteString("/system/bin/am set-standby-bucket '" + p + "' restricted >/dev/null 2>&1\n;;\nesac\n")
	}
	return b.String()
}

// ---------- parsing ----------

type sleepResult struct {
	ops       map[string]string
	bucket    int
	bucketNow int
	allow     bool // on the battery allow list, put there by the user
	unread    bool // its settings could not be read, nothing was done
	stopped   bool
	opsSet    int
}

// parseAppopsMode reads the package mode of one app op from the output of
// "cmd appops get <pkg> <op>". Anything unclear counts as "default", which
// wakeMode restores as "allow".
func parseAppopsMode(out, op string) string {
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, op+":") {
			continue // also skips "Uid mode: ..." lines
		}
		v := strings.TrimSpace(l[len(op)+1:])
		if i := strings.IndexAny(v, "; \t"); i >= 0 {
			v = v[:i]
		}
		if appopsModes[v] {
			return v
		}
	}
	return "default"
}

func parseBucket(out string) int {
	s := firstIntRe.FindString(out)
	if s == "" {
		return 0
	}
	n, _ := strconv.Atoi(s)
	return n
}

func parseSleepOutput(out string) map[string]*sleepResult {
	res := map[string]*sleepResult{}
	var cur *sleepResult
	section, body := "", ""
	flush := func() {
		if cur == nil {
			return
		}
		switch {
		case strings.HasPrefix(section, "OP "):
			op := section[3:]
			cur.ops[op] = parseAppopsMode(body, op)
		case section == "ALLOW":
			cur.allow = strings.TrimSpace(body) == "true"
		case section == "BUCKET":
			cur.bucket = parseBucket(body)
		case section == "BUCKETNOW":
			cur.bucketNow = parseBucket(body)
		}
		section, body = "", ""
	}
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "SFPULSE-") {
			body += l + "\n"
			continue
		}
		flush()
		switch {
		case strings.HasPrefix(t, "SFPULSE-PKG "):
			cur = &sleepResult{ops: map[string]string{}}
			res[t[len("SFPULSE-PKG "):]] = cur
		case cur == nil:
		case strings.HasPrefix(t, "SFPULSE-OP "):
			section = "OP " + t[len("SFPULSE-OP "):]
		case t == "SFPULSE-ALLOW":
			section = "ALLOW"
		case t == "SFPULSE-BUCKET":
			section = "BUCKET"
		case t == "SFPULSE-BUCKETNOW":
			section = "BUCKETNOW"
		case t == "SFPULSE-UNREADABLE":
			cur.unread = true
		case t == "SFPULSE-STOPPED":
			cur.stopped = true
		case strings.HasPrefix(t, "SFPULSE-SET "):
			cur.opsSet++
		}
	}
	flush()
	return res
}

// parseActivities returns the packages that have an activity record in the
// output of "dumpsys activity activities".
func parseActivities(out string) map[string]bool {
	res := map[string]bool{}
	for _, m := range activityRe.FindAllStringSubmatch(out, -1) {
		res[m[1]] = true
	}
	return res
}

// ---------- actions ----------

// put stops the packages and keeps them asleep. A package that was already
// asleep keeps the values saved when it was first put to sleep.
func (m *sleepMgr) put(pkgs []string) error {
	for _, p := range pkgs {
		if !pkgRe.MatchString(p) {
			return fmt.Errorf("bad package name")
		}
	}
	if len(pkgs) == 0 {
		return nil
	}
	m.op.Lock()
	defer m.op.Unlock()
	out, err := m.shell(sleepTimeout+time.Duration(len(pkgs))*5*time.Second, sleepScript(pkgs))
	res := parseSleepOutput(out)
	var failed []string
	unread := false
	m.mu.Lock()
	for _, p := range pkgs {
		r := res[p]
		if r == nil || !r.stopped {
			failed = append(failed, p)
			unread = unread || r != nil && r.unread
			continue
		}
		if r.opsSet < len(sleepOps) {
			log.Printf("asleep: %s stopped, but Android refused %d of its background app ops; it is kept asleep by stopping it again",
				p, len(sleepOps)-r.opsSet)
		}
		if e := m.store.Asleep[p]; e != nil {
			// stopped in Pulse again: try keeping it asleep from the start
			if e.GaveUp { // it was running in between
				e.Since, e.Remind = m.now().Format(time.RFC3339), ""
			}
			e.GaveUp, e.Reason, e.Restarts = false, "", nil
			if mode := r.ops[opRunAny]; mode != "" && mode != "ignore" {
				// changed on Android's battery page while it slept
				ops := map[string]string{opRunIn: mode, opRunAny: mode}
				e.Ops, e.Allow = ops, r.allow
			} else if r.allow {
				e.Allow = true // it asked to be put on the allow list, or 1.6 left it there
			}
		} else {
			m.store.Asleep[p] = &sleepEntry{Since: time.Now().Format(time.RFC3339), Ops: r.ops, Bucket: r.bucket, Allow: r.allow,
				SetBucket: r.bucket != 0 && r.bucket != bucketRestricted && r.bucketNow == bucketRestricted}
		}
		delete(m.bgSeen, p)
		log.Printf("asleep: %s (standby bucket %d -> %d)", p, r.bucket, r.bucketNow)
	}
	m.saveLocked()
	m.mu.Unlock()
	if len(failed) > 0 {
		if err != nil && len(res) == 0 {
			return errNoAndroid
		}
		if unread {
			return fmt.Errorf("Android did not answer, not stopped: %s", strings.Join(failed, ", "))
		}
		return fmt.Errorf("could not stop %s: %s", strings.Join(failed, ", "), strings.TrimSpace(lastLine(out)))
	}
	return nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// restoreLocked gives a sleeping package its saved background settings back
// and drops it from the list; m.op is held.
func (m *sleepMgr) restoreLocked(pkg string) error {
	m.mu.Lock()
	e := m.store.Asleep[pkg]
	m.mu.Unlock()
	if e == nil {
		return fmt.Errorf("not asleep")
	}
	out, err := m.shell(sleepTimeout, wakeScript(pkg, e))
	if !strings.Contains(out, "SFPULSE-WOKE "+pkg) {
		if err != nil && strings.TrimSpace(out) == "" {
			return errNoAndroid
		}
		return fmt.Errorf("Android did not take its background settings back, try again in a moment")
	}
	m.mu.Lock()
	delete(m.store.Asleep, pkg)
	delete(m.bgSeen, pkg)
	m.saveLocked()
	m.mu.Unlock()
	return nil
}

// wakeLocked restores a package the user opened; m.op is held.
func (m *sleepMgr) wakeLocked(pkg string) {
	if err := m.restoreLocked(pkg); err != nil {
		log.Printf("asleep: %s was opened, %v (tried again next time)", pkg, err)
		return
	}
	log.Printf("asleep: %s opened by the user, awake again", pkg)
}

// wake is the Wake action: the package gets its background settings back
// without being opened.
func (m *sleepMgr) wake(pkg string) error {
	if !pkgRe.MatchString(pkg) {
		return fmt.Errorf("bad package name")
	}
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.restoreLocked(pkg); err != nil {
		return err
	}
	log.Printf("asleep: %s woken in Pulse", pkg)
	return nil
}

type sleepInfo struct {
	Pkg    string
	Since  string
	GaveUp bool
	Reason string
	Remind string
}

// list gives the sleeping packages, sorted.
func (m *sleepMgr) list() []sleepInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]sleepInfo, 0, len(m.store.Asleep))
	for p, e := range m.store.Asleep {
		out = append(out, sleepInfo{Pkg: p, Since: e.Since, GaveUp: e.GaveUp, Reason: e.Reason, Remind: e.Remind})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pkg < out[j].Pkg })
	return out
}

// entry returns a copy of a package's entry, nil when it is not asleep.
func (m *sleepMgr) entry(pkg string) *sleepEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.store.Asleep[pkg]
	if e == nil {
		return nil
	}
	c := *e
	return &c
}

// reasonScript reads the settings that make Android bind an app on its own.
func reasonScript() string {
	return "echo SFPULSE-AUTOFILL\n/system/bin/settings get secure autofill_service 2>&1\n" +
		"echo SFPULSE-A11Y\n/system/bin/settings get secure enabled_accessibility_services 2>&1\n" +
		"echo SFPULSE-NOTIF\n/system/bin/settings get secure enabled_notification_listeners 2>&1\n" +
		"echo SFPULSE-IME\n/system/bin/settings get secure default_input_method 2>&1\n" +
		"echo SFPULSE-END\n"
}

// parseRestartReason tells which of those settings names the package. The
// values are lists of "package/class" separated by colons.
func parseRestartReason(out, pkg string) string {
	names := map[string]string{"SFPULSE-AUTOFILL": "autofill", "SFPULSE-A11Y": "accessibility",
		"SFPULSE-NOTIF": "notifications", "SFPULSE-IME": "keyboard"}
	section := ""
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		if r, ok := names[t]; ok {
			section = r
			continue
		}
		if t == "SFPULSE-END" {
			section = ""
			continue
		}
		if section == "" {
			continue
		}
		for _, c := range strings.Split(t, ":") {
			if strings.HasPrefix(c, pkg+"/") {
				return section
			}
		}
	}
	return ""
}

// restarted notes that a package was found started in the background again.
// It returns true when Pulse should stop force-stopping it.
func (m *sleepMgr) restarted(pkg string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.store.Asleep[pkg]
	if e == nil {
		return false
	}
	cut := now.Add(-sleepGiveUpWindow).Unix()
	keep := e.Restarts[:0]
	for _, t := range e.Restarts {
		if t >= cut {
			keep = append(keep, t)
		}
	}
	e.Restarts = append(keep, now.Unix())
	if len(e.Restarts) >= sleepGiveUpCount {
		e.GaveUp, e.Restarts = true, nil
	}
	m.saveLocked()
	return e.GaveUp
}

// check is one round of keeping apps asleep (see the top of this file). It
// asks nothing of Android unless a sleeping app has a process.
func (m *sleepMgr) check() {
	m.op.Lock()
	defer m.op.Unlock()
	pkgs := m.packages()
	if len(pkgs) == 0 {
		return
	}
	if inst := m.installed(); len(inst) > 0 {
		m.mu.Lock()
		dropped := false
		for _, p := range pkgs {
			if !inst[p] {
				delete(m.store.Asleep, p)
				delete(m.bgSeen, p)
				dropped = true
				log.Printf("asleep: %s is no longer installed, forgotten", p)
			}
		}
		if dropped {
			m.saveLocked()
		}
		m.mu.Unlock()
	}
	run := m.running()
	m.round++
	slowRound := m.round%sleepGaveUpEvery == 0
	var live []string
	m.mu.Lock()
	for _, p := range pkgs {
		e := m.store.Asleep[p]
		if e == nil {
			continue
		}
		if e.GaveUp && !slowRound {
			continue // backed off: only looked at now and then, to see the user open it
		}
		if run[p] {
			live = append(live, p)
		} else {
			delete(m.bgSeen, p)
		}
	}
	m.mu.Unlock()
	if len(live) == 0 {
		return
	}
	out, err := m.shell(sleepTimeout, "/system/bin/dumpsys activity activities\n")
	if err != nil && !strings.Contains(out, "ActivityRecord") {
		return // App Support is going away or not answering: next round
	}
	acts := parseActivities(out)
	var again, gaveUp []string
	for _, p := range live {
		if acts[p] {
			m.wakeLocked(p)
			continue
		}
		m.mu.Lock()
		backedOff := m.store.Asleep[p] != nil && m.store.Asleep[p].GaveUp
		strike := false
		if !backedOff {
			m.bgSeen[p]++
			if m.bgSeen[p] >= sleepBgStrikes {
				strike = true
				delete(m.bgSeen, p)
			}
		}
		m.mu.Unlock()
		if !strike {
			continue
		}
		if m.restarted(p, m.now()) {
			gaveUp = append(gaveUp, p)
		} else {
			again = append(again, p)
		}
	}
	if len(gaveUp) > 0 {
		out, _ := m.shell(sleepTimeout, reasonScript())
		m.mu.Lock()
		for _, p := range gaveUp {
			if e := m.store.Asleep[p]; e != nil {
				e.Reason = parseRestartReason(out, p)
			}
		}
		m.saveLocked()
		m.mu.Unlock()
		for _, p := range gaveUp {
			why := m.entry(p)
			reason := "reason unknown"
			if why != nil && why.Reason != "" {
				reason = "it is the selected " + why.Reason + " service"
			}
			log.Printf("asleep: Android keeps starting %s (%s); it is no longer stopped again", p, reason)
		}
	}
	if len(again) > 0 {
		_, _ = m.shell(sleepTimeout, forceStopScript(again))
		log.Printf("asleep: started in the background, stopped again: %s", strings.Join(again, ", "))
	}
}

// loop runs check every few seconds for as long as the helper runs.
func (m *sleepMgr) loop() {
	for {
		time.Sleep(sleepInterval)
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("asleep: panic: %v", r)
				}
			}()
			m.check()
		}()
	}
}

// wakeAllScript restores every sleeping app; used when Pulse is removed.
func wakeAllScript(st sleepStore) string {
	var b strings.Builder
	for p, e := range st.Asleep {
		if e != nil && pkgRe.MatchString(p) {
			b.WriteString(wakeScript(p, e))
		}
	}
	return b.String()
}
