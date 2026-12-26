package main

import (
	"fmt"
	"log"
	"regexp"
	"strings"
)

// Background use of an Android app: Android's own setting, not one of Pulse.
//
// Android's app battery page knows three choices and stores them in two
// places. What its Settings app writes for each (AOSP 15, BatteryOptimizeUtils
// and BatteryUtils.setForceAppStandby), and what is written here:
//
//	              battery allow list   RUN_ANY_IN_BACKGROUND
//	Unrestricted  on it                allow
//	Optimized     not on it            allow
//	Restricted    not on it            ignore
//
// Apps made for Android 7 or older get RUN_IN_BACKGROUND set the same way.
// Pulse keeps no copy: every reply is read from Android, also after a change,
// so a change made on Android's page shows here and the other way round.
//
// Other combinations exist (an app asked to be put on the allow list while it
// is restricted, or the app op stands on "default"). Android's page has no
// name for them; Android itself treats every mode but "allow" as restricted in
// the background. They are reported as unclear and stay as they are until the
// user chooses.
//
// An app Pulse keeps asleep (sleep.go) has both app ops on "ignore" and is off
// the allow list, which would look like Restricted. It is reported as asleep,
// together with the choice it goes back to when it wakes. A choice made
// while it sleeps is put with the values to restore, so it neither wakes the
// app nor gets lost.
const (
	bgUnrestricted = "unrestricted"
	bgOptimized    = "optimized"
	bgRestricted   = "restricted"
	bgUnclear      = "unclear"

	opRunAny = "RUN_ANY_IN_BACKGROUND"
	opRunIn  = "RUN_IN_BACKGROUND"

	// apps built for a lower Android version than this one (8) also have
	// RUN_IN_BACKGROUND set
	sdkBackgroundLimits = 26
)

type bgReply struct {
	OK          bool   `json:"ok"`
	State       string `json:"state"`       // the choice in force, or the one an app asleep goes back to
	Listed      bool   `json:"listed"`      // on Android's battery allow list (tells the unclear states apart)
	Asleep      bool   `json:"asleep"`      // kept asleep by Pulse
	Fixed       bool   `json:"fixed"`       // Android decides, cannot be changed
	CanRestrict bool   `json:"canRestrict"` // false for the few apps the phone itself needs
	Code        string `json:"code"`        // why not ok: not-running, system, no-answer, refused
	Error       string `json:"error"`
}

func bgError(code, msg string) bgReply { return bgReply{Code: code, Error: msg} }

// bgState is what Android says about one app.
type bgState struct {
	mode   string // RUN_ANY_IN_BACKGROUND
	listed bool   // on the allow list, by the user or the system
	fixed  bool   // on it by the system, or the phone or message app
	sdk    int    // target Android version, 0 when not asked or unknown
	refuse bool   // a command of the change failed
}

func classifyBg(mode string, listed bool) string {
	switch {
	case mode == "allow" && listed:
		return bgUnrestricted
	case mode == "allow":
		return bgOptimized
	case mode == "ignore" && !listed:
		return bgRestricted
	}
	return bgUnclear
}

// ---------- scripts (package names are checked with pkgRe, which allows no quotes) ----------

func bgReadScript(pkg string) string {
	return "echo SFPULSE-BG-OP\n/system/bin/cmd appops get '" + pkg + "' " + opRunAny + " 2>&1\n" +
		"echo SFPULSE-BG-LIST\n/system/bin/cmd deviceidle whitelist 2>&1 && echo SFPULSE-BG-LISTED\n" +
		"echo SFPULSE-BG-ROLES\n" +
		"/system/bin/cmd role get-role-holders android.app.role.DIALER 2>/dev/null\n" +
		"/system/bin/cmd role get-role-holders android.app.role.SMS 2>/dev/null\n" +
		"echo SFPULSE-BG-END\n"
}

// bgSetScript writes a choice the way Android's page does, then reads it back.
func bgSetScript(pkg, choice string) string {
	mode, sign := "allow", "-"
	switch choice {
	case bgRestricted:
		mode = "ignore"
	case bgUnrestricted:
		sign = "+"
	}
	q := "'" + pkg + "'"
	return bgSdkLines(pkg) +
		fmt.Sprintf("if [ \"$sdk\" -lt %d ]; then /system/bin/cmd appops set %s %s %s >/dev/null 2>&1 || echo SFPULSE-BG-REFUSED; fi\n",
			sdkBackgroundLimits, q, opRunIn, mode) +
		"/system/bin/cmd appops set " + q + " " + opRunAny + " " + mode + " >/dev/null 2>&1 || echo SFPULSE-BG-REFUSED\n" +
		"/system/bin/cmd deviceidle whitelist '" + sign + pkg + "' >/dev/null 2>&1 || echo SFPULSE-BG-REFUSED\n" +
		bgReadScript(pkg)
}

// bgHoldScript keeps a sleeping app as Pulse put it to sleep, also when
// Android's page changed it in the meantime.
func bgHoldScript(pkg string) string {
	var b strings.Builder
	b.WriteString(bgSdkLines(pkg))
	for _, op := range sleepOps {
		b.WriteString("/system/bin/cmd appops set '" + pkg + "' " + op + " ignore >/dev/null 2>&1 || echo SFPULSE-BG-REFUSED\n")
	}
	b.WriteString("/system/bin/cmd deviceidle whitelist '-" + pkg + "' >/dev/null 2>&1 || echo SFPULSE-BG-REFUSED\n")
	b.WriteString(bgReadScript(pkg))
	return b.String()
}

// bgSdkLines sets $sdk to the Android version the app was made for; an
// unknown one counts as new, like nearly every app is.
func bgSdkLines(pkg string) string {
	return "sdk=$(/system/bin/dumpsys package '" + pkg + "' 2>/dev/null | /system/bin/grep -m1 -o 'targetSdk=[0-9][0-9]*')\n" +
		"sdk=${sdk#targetSdk=}\n[ -n \"$sdk\" ] || sdk=10000\necho \"SFPULSE-BG-SDK $sdk\"\n"
}

// ---------- parsing ----------

var (
	allowLineRe = regexp.MustCompile(`^(system-excidle|system|user),([A-Za-z0-9_.]+),\d+$`)
	appopLineRe = regexp.MustCompile(`^(Uid mode: )?([A-Z_]+): ([a-z]+)`)
	roleSplitRe = regexp.MustCompile(`[;\s]+`)
)

// parseAllowList reads "cmd deviceidle whitelist". known is false when it holds
// not one entry: Android always has some, so that is an error message. The
// system-excidle entries are only exempt from part of the limits, and
// Android's page does not count them either.
func parseAllowList(out string) (user, system map[string]bool, known bool) {
	user, system = map[string]bool{}, map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		m := allowLineRe.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil {
			continue
		}
		known = true
		switch m[1] {
		case "user":
			user[m[2]] = true
		case "system":
			system[m[2]] = true
		}
	}
	return user, system, known
}

// parseEffectiveMode reads the mode in force from "cmd appops get <pkg> <op>";
// "" when the output is something else. A mode of the whole uid other than the
// default (allow) goes before the one of the package. "default" is a mode of
// its own in Android and not the same as having none.
func parseEffectiveMode(out, op string) string {
	uid, pkg, none := "", "", ""
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "No operations." && none == "" {
			none = "allow" // Android's default for both background app ops
		}
		if d := strings.TrimPrefix(l, "Default mode: "); d != l && appopsModes[d] {
			none = d
		}
		m := appopLineRe.FindStringSubmatch(l)
		if m == nil || m[2] != op || !appopsModes[m[3]] {
			continue
		}
		if m[1] != "" {
			uid = m[3]
		} else {
			pkg = m[3]
		}
	}
	switch {
	case uid != "" && uid != "allow":
		return uid
	case pkg != "":
		return pkg
	case uid != "":
		return uid
	}
	return none
}

// parseBg reads the output of bgReadScript for one package. An incomplete or
// unknown answer is an error, never a state.
func parseBg(out, pkg string) (bgState, error) {
	var st bgState
	sect := map[string]string{}
	name, listOK, done := "", false, false
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "SFPULSE-BG-REFUSED":
			st.refuse = true
		case t == "SFPULSE-BG-LISTED":
			listOK = true
		case t == "SFPULSE-BG-END":
			done = true
		case strings.HasPrefix(t, "SFPULSE-BG-SDK "):
			_, _ = fmt.Sscanf(t, "SFPULSE-BG-SDK %d", &st.sdk)
		case strings.HasPrefix(t, "SFPULSE-BG-"):
			name = t
		default:
			sect[name] += l + "\n"
		}
	}
	user, system, known := parseAllowList(sect["SFPULSE-BG-LIST"])
	st.mode = parseEffectiveMode(sect["SFPULSE-BG-OP"], opRunAny)
	if !done || !listOK || !known || st.mode == "" {
		return st, fmt.Errorf("Android did not answer, try again in a moment")
	}
	st.fixed = system[pkg]
	for _, h := range roleSplitRe.Split(sect["SFPULSE-BG-ROLES"], -1) {
		if h == pkg {
			st.fixed = true // Android's page: "This app requires unrestricted battery usage"
		}
	}
	st.listed = user[pkg] || st.fixed
	return st, nil
}

// ---------- actions ----------

// checkBgPackage: only apps the user installed. For the parts of Android
// itself Android decides.
func (m *sleepMgr) checkBgPackage(pkg string) *bgReply {
	if !pkgRe.MatchString(pkg) {
		r := bgError("system", "unknown app")
		return &r
	}
	if !m.installed()[pkg] {
		r := bgError("system", "not an app you installed")
		return &r
	}
	return nil
}

// bgAsk runs a script and reads the state it ends with; m.op is held.
func (m *sleepMgr) bgAsk(pkg, script string) (bgState, *bgReply) {
	out, err := m.shell(sleepTimeout, script)
	if err != nil && !strings.Contains(out, "SFPULSE-BG-") {
		r := bgError("not-running", errNoAndroid.Error())
		return bgState{}, &r
	}
	st, perr := parseBg(out, pkg)
	if perr != nil {
		r := bgError("no-answer", perr.Error())
		return st, &r
	}
	return st, nil
}

// bgReplyFor turns Android's answer into the reply. For a sleeping app the
// state is the choice it wakes up to: the saved one, or what was chosen on
// Android's page since (wakeScript follows the same rule).
func (m *sleepMgr) bgReplyFor(pkg string, st bgState) bgReply {
	rep := bgReply{OK: true, State: classifyBg(st.mode, st.listed), Listed: st.listed, Fixed: st.fixed,
		CanRestrict: !protectedPackages[pkg]}
	if e := m.entry(pkg); e != nil {
		rep.Asleep = true
		if st.mode == "ignore" {
			rep.Listed = e.Allow || st.listed
			rep.State = classifyBg(wakeMode(e, opRunAny), rep.Listed)
		}
	}
	return rep
}

func (m *sleepMgr) background(pkg string) bgReply {
	if r := m.checkBgPackage(pkg); r != nil {
		return *r
	}
	m.op.Lock()
	defer m.op.Unlock()
	st, fail := m.bgAsk(pkg, bgReadScript(pkg))
	if fail != nil {
		return *fail
	}
	return m.bgReplyFor(pkg, st)
}

// setBackground writes one of the three choices and answers with what Android
// reports afterwards.
func (m *sleepMgr) setBackground(pkg, choice string) bgReply {
	if choice != bgUnrestricted && choice != bgOptimized && choice != bgRestricted {
		return bgError("refused", "unknown choice")
	}
	if r := m.checkBgPackage(pkg); r != nil {
		return *r
	}
	if choice == bgRestricted && protectedPackages[pkg] {
		return bgError("refused", "needed by the phone, cannot be restricted")
	}
	m.op.Lock()
	defer m.op.Unlock()
	st, fail := m.bgAsk(pkg, bgReadScript(pkg))
	if fail != nil {
		return *fail
	}
	if st.fixed {
		return bgError("refused", "Android decides this for the app itself")
	}
	asleep := m.entry(pkg) != nil
	script := bgSetScript(pkg, choice)
	if asleep {
		script = bgHoldScript(pkg)
	}
	if st, fail = m.bgAsk(pkg, script); fail != nil {
		return *fail
	}
	if asleep && !st.refuse && classifyBg(st.mode, st.listed) == bgRestricted {
		m.saveChoice(pkg, choice, st.sdk)
	}
	rep := m.bgReplyFor(pkg, st)
	if rep.State != choice {
		log.Printf("background use: %s: %s asked, Android reports %s", pkg, choice, rep.State)
		return bgError("refused", "Android did not accept the change")
	}
	log.Printf("background use: %s is now %s (asleep: %v)", pkg, choice, asleep)
	return rep
}

// saveChoice puts a choice with the values a sleeping app gets back.
func (m *sleepMgr) saveChoice(pkg, choice string, sdk int) {
	mode := "allow"
	if choice == bgRestricted {
		mode = "ignore"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.store.Asleep[pkg]
	if e == nil {
		return
	}
	ops := map[string]string{}
	for k, v := range e.Ops {
		ops[k] = v // a copy: entry() hands out the old map
	}
	ops[opRunAny] = mode
	if sdk > 0 && sdk < sdkBackgroundLimits {
		ops[opRunIn] = mode
	}
	e.Ops, e.Allow = ops, choice == bgUnrestricted
	m.saveLocked()
}
