package main

import (
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Android apps start at boot through their BOOT_COMPLETED (and
// LOCKED_BOOT_COMPLETED) broadcast receivers. Turning "start at boot" off
// disables exactly those receiver components with the package manager
// inside App Support (persistent, survives app updates and reboots); turning
// it on enables the components we disabled. The components we disabled are
// remembered in android-boot.json.
//
// Some apps switch their own boot receivers back on: AndroidX WorkManager,
// used by many apps, re-enables its RescheduleReceiver whenever the app
// schedules background work, and Android has no way to forbid an app that.
// Two things keep the user's choice in force anyway:
//
//   - the boot guard (bootguard.go) disables every remembered receiver again
//     at each App Support start, before Android sends the boot broadcasts.
//     This is what decides whether an app starts at boot;
//   - hold() tidies up in between: every few minutes it disables again what
//     an app turned back on, but only while that app is not running.
//     Disabling a component makes Android kill the app's processes (a
//     "package state change"), so doing it to a running app would close it
//     under the user's hands.
//
// A receiver the user turned off therefore counts as off even while the app
// has it switched on again: it will be off when it matters.
const bootFile = stateDir + "/android-boot.json"

var bootActions = []string{"android.intent.action.BOOT_COMPLETED", "android.intent.action.LOCKED_BOOT_COMPLETED"}

type bootStore struct {
	Disabled map[string][]string `json:"disabled"` // package -> components we disabled
}

type bootMgr struct {
	// op lets one change run at a time: hold() and set() both read the
	// remembered receivers, run the package manager and write them back, and
	// interleaved they could undo the user's switch (hold disabling what set
	// just turned on). It is held across the package manager calls, which is
	// fine: it guards nothing else, mu stays free for the replies, and
	// neither path takes op again while holding it.
	op      sync.Mutex
	mu      sync.Mutex
	store   bootStore
	enabled map[string][]string // package -> enabled boot receivers (third-party packages only)
	at      time.Time
	ok      bool
	running bool
	ix      func() map[string]bool // third-party packages
}

func newBootMgr(thirdParty func() map[string]bool) *bootMgr {
	m := &bootMgr{ix: thirdParty, enabled: map[string][]string{}}
	if err := readJSONFile(bootFile, &m.store); err != nil || m.store.Disabled == nil {
		m.store.Disabled = map[string][]string{}
	}
	// older versions could list a component more than once
	for pkg, cs := range m.store.Disabled {
		m.store.Disabled[pkg] = uniq(cs)
	}
	return m
}

func uniq(cs []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, c := range cs {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// remembered returns a copy of the receivers the user turned off.
func (m *bootMgr) remembered() map[string][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string][]string, len(m.store.Disabled))
	for pkg, cs := range m.store.Disabled {
		out[pkg] = append([]string(nil), cs...)
	}
	return out
}

// freeLocked counts the enabled boot receivers of a package that the user
// has not turned off. Receivers that are remembered as off do not count,
// even when the app has re-enabled them: the boot guard turns them off again
// before they can be used.
func (m *bootMgr) freeLocked(pkg string) int {
	off := map[string]bool{}
	for _, c := range m.store.Disabled[pkg] {
		off[c] = true
	}
	n := 0
	for _, c := range m.enabled[pkg] {
		if !off[c] {
			n++
		}
	}
	return n
}

// runningAndroid returns the names of the processes that carry a package
// name (argv[0] up to a ':'), which is how Android app processes look from
// the host.
func runningAndroid() map[string]bool {
	out := map[string]bool{}
	d, err := os.Open("/proc")
	if err != nil {
		return out
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	for _, n := range names {
		pid, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		args := cmdlineArgs(pid)
		if len(args) == 0 {
			continue
		}
		name := strings.TrimSpace(args[0])
		if i := strings.IndexByte(name, ':'); i > 0 {
			name = name[:i]
		}
		if pkgRe.MatchString(name) {
			out[name] = true
		}
	}
	return out
}

// holdLoop tidies up between App Support starts: at start and then every 5
// minutes it disables again the boot receivers that the user turned off and
// an app has turned back on, skipping apps that are running (see the top of
// this file). Nothing is asked of App Support when nothing was ever turned
// off.
func (m *bootMgr) holdLoop() {
	time.Sleep(30 * time.Second)
	for {
		m.hold()
		time.Sleep(5 * time.Minute)
	}
}

func (m *bootMgr) hold() {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	empty := len(m.store.Disabled) == 0
	m.mu.Unlock()
	if empty {
		return
	}
	if err := m.refreshNow(); err != nil {
		return // App Support is not running: the next round tries again
	}
	type re struct{ pkg, comp string }
	var back []re
	m.mu.Lock()
	for pkg, off := range m.store.Disabled {
		on := map[string]bool{}
		for _, c := range m.enabled[pkg] {
			on[c] = true
		}
		for _, c := range off {
			if on[c] {
				back = append(back, re{pkg, c})
			}
		}
	}
	m.mu.Unlock()
	if len(back) == 0 {
		return
	}
	running := runningAndroid()
	did := false
	for _, b := range back {
		if running[b.pkg] {
			continue // it would close the app in use; a later round or the boot guard does it
		}
		did = true
		if out, err := run(15*time.Second, attachCmd, "cmd", "package", "disable", "--user", "0", b.comp); err != nil {
			log.Printf("android boot start: %s switched %s back on, disabling again failed: %s", b.pkg, b.comp, strings.TrimSpace(out))
		} else {
			log.Printf("android boot start: %s switched %s back on, off again", b.pkg, b.comp)
		}
	}
	if did {
		_ = m.refreshNow()
	}
}

// queryReceivers asks the package manager for every enabled boot receiver.
func queryReceivers() (map[string][]string, error) {
	res := map[string][]string{}
	for _, a := range bootActions {
		out, err := run(15*time.Second, attachCmd, "cmd", "package", "query-receivers", "--components", "-a", a)
		if err != nil {
			return nil, fmt.Errorf("App Support is not running")
		}
		for _, l := range strings.Split(out, "\n") {
			l = strings.TrimSpace(l)
			i := strings.IndexByte(l, '/')
			if i <= 0 || strings.ContainsAny(l, " \t") {
				continue
			}
			pkg := l[:i]
			comp := l
			if strings.HasPrefix(l[i+1:], ".") {
				comp = pkg + "/" + pkg + l[i+1:]
			}
			if !compRe.MatchString(comp) { // apps choose these names
				continue
			}
			dup := false
			for _, c := range res[pkg] {
				if c == comp {
					dup = true
				}
			}
			if !dup {
				res[pkg] = append(res[pkg], comp)
			}
		}
	}
	return res, nil
}

func (m *bootMgr) refreshNow() error {
	r, err := queryReceivers()
	tp := m.ix()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.at = time.Now()
	if err != nil {
		m.ok = false
		return err
	}
	m.enabled = map[string][]string{}
	for pkg, cs := range r {
		if tp[pkg] {
			m.enabled[pkg] = cs
		}
	}
	m.ok = true
	return nil
}

// ensure refreshes in the background when the data is older than a minute.
// Replies never wait for the package manager (attaching to the container can
// take seconds); until the first answer the Android section is simply empty.
func (m *bootMgr) ensure() {
	m.mu.Lock()
	stale := time.Since(m.at) > time.Minute
	if !stale || m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.mu.Unlock()
	go func() {
		if err := m.refreshNow(); err != nil {
			log.Printf("android boot receivers: %v", err)
		}
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()
}

// state: whether a package starts at boot, and whether we know.
func (m *bootMgr) state(pkg string) (on, known bool) {
	m.ensure()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ok {
		return false, false
	}
	if m.freeLocked(pkg) > 0 {
		return true, true
	}
	if len(m.store.Disabled[pkg]) > 0 {
		return false, true
	}
	return false, false
}

func (m *bootMgr) items(meta func(string) appMeta) []startupJSON {
	m.ensure()
	type st struct {
		pkg string
		on  bool
	}
	var list []st
	m.mu.Lock()
	if m.ok {
		pkgs := map[string]bool{}
		for p := range m.enabled {
			pkgs[p] = true
		}
		for p, cs := range m.store.Disabled {
			if len(cs) > 0 {
				pkgs[p] = true
			}
		}
		for p := range pkgs {
			list = append(list, st{p, m.freeLocked(p) > 0})
		}
	}
	m.mu.Unlock()
	out := []startupJSON{}
	for _, x := range list {
		mt := meta(x.pkg)
		out = append(out, startupJSON{ID: "a:" + x.pkg, Kind: "android", Group: "android", Name: mt.Name,
			Desc: x.pkg, Icon: mt.Icon, On: x.on, Locked: protectedPackages[x.pkg]})
	}
	sort.Slice(out, func(i, j int) bool {
		if strings.ToLower(out[i].Name) != strings.ToLower(out[j].Name) {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Desc < out[j].Desc
	})
	return out
}

// set turns boot start of a third-party package on or off.
func (m *bootMgr) set(pkg string, on bool) (bool, error) {
	if protectedPackages[pkg] && !on {
		return false, fmt.Errorf("needed by the phone, cannot be turned off")
	}
	if !pkgRe.MatchString(pkg) || !m.ix()[pkg] {
		return false, fmt.Errorf("not an installed app")
	}
	m.op.Lock()
	defer m.op.Unlock()
	if err := m.refreshNow(); err != nil {
		return false, err
	}
	m.mu.Lock()
	enabled := append([]string(nil), m.enabled[pkg]...)
	disabled := append([]string(nil), m.store.Disabled[pkg]...)
	m.mu.Unlock()
	var failed []string
	if on {
		var still []string
		for _, c := range disabled {
			if out, err := run(15*time.Second, attachCmd, "cmd", "package", "enable", "--user", "0", c); err != nil {
				failed = append(failed, strings.TrimSpace(out))
				still = append(still, c)
			}
		}
		m.mu.Lock()
		if len(still) > 0 {
			m.store.Disabled[pkg] = still
		} else {
			delete(m.store.Disabled, pkg)
		}
		m.mu.Unlock()
		log.Printf("android boot start on: %s (%d receivers)", pkg, len(disabled)-len(still))
	} else {
		done := disabled
		for _, c := range enabled {
			if out, err := run(15*time.Second, attachCmd, "cmd", "package", "disable", "--user", "0", c); err != nil {
				failed = append(failed, strings.TrimSpace(out))
			} else {
				done = append(done, c)
			}
		}
		m.mu.Lock()
		if len(done) > 0 {
			m.store.Disabled[pkg] = uniq(done)
		}
		m.mu.Unlock()
		log.Printf("android boot start off: %s (%d receivers)", pkg, len(enabled))
	}
	m.mu.Lock()
	err := writeJSONAtomic(bootFile, &m.store)
	m.mu.Unlock()
	if err != nil {
		log.Printf("save %s: %v", bootFile, err)
	}
	_ = m.refreshNow()
	now, _ := m.state(pkg)
	if len(failed) > 0 {
		return now, fmt.Errorf("package manager: %s", strings.Join(failed, "; "))
	}
	return now, nil
}
