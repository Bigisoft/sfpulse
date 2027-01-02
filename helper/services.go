package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Our own add-ons. Each registers for update checks in reposDir with one
// line "<package> <owner/repo> <title>"; that list is read at each call, so
// a newly installed add-on shows up without a Pulse update. builtinAddons is
// the fallback when the directory is missing.
const reposDir = "/usr/share/sfupdate/repos.d"

var builtinAddons = addonSet{
	"sftorch": "Flashlight", "sfeq": "Equalizer", "sfalarmkeys": "Alarm keys", "sfbridge": "Watch bridge",
	"sfwallhaven": "Wallhaven", "sfpulse": "Pulse",
}

// addonNamesShown are the Startup names of the add-on services that have one
// nicer than their package title.
var addonNamesShown = map[string]string{
	"sftorch": "Flashlight", "sfalarmkeys": "Alarm keys", "sfbridge": "Notification bridge",
	"sfeq": "Equalizer", "sfwallhaven": "Wallpapers",
}

var addonPkgRe = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// addonSet maps an add-on package to its title.
type addonSet map[string]string

func (a addonSet) has(pkg string) bool { _, ok := a[pkg]; return ok }

// of tells which add-on a unit belongs to: "<pkg>.service" or
// "<pkg>-<part>.service", but not the update checks ("<pkg>-update").
func (a addonSet) of(unit string) (pkg string, ok bool) {
	base := unitBase(unit)
	if strings.HasSuffix(base, "-update") {
		return "", false
	}
	if a.has(base) {
		return base, true
	}
	if i := strings.IndexByte(base, '-'); i > 0 && a.has(base[:i]) {
		return base[:i], true
	}
	return "", false
}

func readAddons(dir string) addonSet {
	a := addonSet{}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if f.IsDir() || !addonPkgRe.MatchString(f.Name()) {
			continue
		}
		fs := strings.Fields(readTrim(filepath.Join(dir, f.Name())))
		if len(fs) < 2 || fs[0] != f.Name() {
			continue
		}
		title := f.Name()
		if len(fs) > 2 {
			title = strings.Join(fs[2:], " ")
		}
		a[f.Name()] = title
	}
	if len(a) == 0 {
		return builtinAddons
	}
	return a
}

var (
	unitDirs = map[string][]string{
		"system": {"/etc/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"},
		"user":   {"/etc/systemd/user", "/usr/lib/systemd/user"},
	}
	// a package that puts its own wants link here starts the unit whatever
	// is enabled, and a disable cannot change that
	vendorDirs = map[string][]string{
		"system": {"/usr/lib/systemd/system", "/lib/systemd/system"},
		"user":   {"/usr/lib/systemd/user"},
	}
)

func vendorWanted(scope, unit string, dirs map[string][]string) bool {
	for _, d := range dirs[scope] {
		if m, _ := filepath.Glob(filepath.Join(d, "*.wants", unit)); len(m) > 0 {
			return true
		}
	}
	return false
}

// unitDescription reads Description= of a unit file, without a trailing
// " (<package>)".
func unitDescription(path string) string {
	b, err := os.ReadFile(path)
	if err != nil || len(b) > 1<<16 {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "Description=") {
			d := strings.TrimSpace(strings.TrimPrefix(l, "Description="))
			if i := strings.LastIndex(d, " ("); i > 0 && strings.HasSuffix(d, ")") {
				d = d[:i]
			}
			return d
		}
	}
	return ""
}

// discoverAddonUnits lists the add-ons' services for the Startup tab. Pulse's
// own helper is left out: switching it off at boot belongs in Settings.
func discoverAddonUnits(a addonSet, dirs, vendor map[string][]string) []bootUnit {
	var out []bootUnit
	seen := map[string]bool{}
	for _, scope := range []string{"system", "user"} {
		for _, d := range dirs[scope] {
			files, _ := filepath.Glob(filepath.Join(d, "*.service"))
			sort.Strings(files)
			for _, f := range files {
				unit := filepath.Base(f)
				pkg, ok := a.of(unit)
				if !ok || unit == "sfpulse.service" || seen[scope+":"+unit] || !unitRe.MatchString(unit) {
					continue
				}
				seen[scope+":"+unit] = true
				name := ""
				if unitBase(unit) == pkg {
					name = addonNamesShown[pkg]
					if name == "" {
						name = a[pkg]
					}
				}
				if name == "" {
					name = unitDescription(f)
				}
				if name == "" {
					name = unitBase(unit)
				}
				out = append(out, bootUnit{scope: scope, unit: unit, name: name, icon: "icon-m-setting",
					group: "addons", pkg: pkg, fixed: vendorWanted(scope, unit, vendor)})
			}
		}
	}
	return out
}

// Optional units outside the add-ons that may be restarted or stopped. Everything
// else is treated as core and locked.
var unlockedUnits = map[string]bool{
	"user:mpris-proxy.service":   true,
	"user:localsearch-3.service": true,
}

func unitBase(unit string) string {
	return strings.TrimSuffix(strings.TrimSuffix(unit, ".service"), ".socket")
}

// serviceLocked: core services, Pulse's own helper (stopping it would stop
// this app) and add-on units their package wires in directly (guards that
// must run) cannot be restarted or stopped here.
func serviceLocked(scope, unit string, addons addonSet) bool {
	if _, ok := addons.of(unit); ok {
		return unit == "sfpulse.service" || vendorWanted(scope, unit, vendorDirs)
	}
	return !unlockedUnits[scope+":"+unit]
}

type unitRow struct {
	Name, Desc, Load, Active, Sub, Following string
	Path                                     dbus.ObjectPath
	JobID                                    uint32
	JobType                                  string
	JobPath                                  dbus.ObjectPath
}

// unlocked runs f, which waits for others, without the lock that is held.
func (h *helper) unlocked(f func()) {
	h.mu.Unlock()
	defer h.mu.Lock()
	f()
}

// busOf gives the bus where the systemd of a scope is; h.mu is held.
func (h *helper) busOf(scope string) *dbus.Conn {
	if scope == "user" {
		return h.sess
	}
	return h.sys
}

func listUnits(c *dbus.Conn) ([]unitRow, error) {
	if c == nil {
		return nil, fmt.Errorf("not connected")
	}
	var rows []unitRow
	err := busCall(c, systemdName, "/org/freedesktop/systemd1", systemdName+".Manager.ListUnits").Store(&rows)
	return rows, err
}

func unitFileState(ctx context.Context, c *dbus.Conn, unit string) string {
	if c == nil {
		return ""
	}
	var st string
	err := c.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").
		CallWithContext(ctx, "org.freedesktop.systemd1.Manager.GetUnitFileState", 0, unit).Store(&st)
	if err != nil {
		return ""
	}
	return st
}

type serviceJSON struct {
	ID     string  `json:"id"`
	Unit   string  `json:"unit"`
	Scope  string  `json:"scope"`
	Name   string  `json:"name"`
	Desc   string  `json:"desc"`
	State  string  `json:"state"`
	CPU    float64 `json:"cpu"`
	MemKb  int64   `json:"memKb"`
	Locked bool    `json:"locked"`
	Group  string  `json:"group"`
}

type servicesJSON struct {
	OK       bool          `json:"ok"`
	Services []serviceJSON `json:"services"`
}

var groupRank = map[string]int{"addons": 0, "user": 1, "system": 2}

func (h *helper) servicesReply() servicesJSON {
	type src struct {
		scope string
		conn  *dbus.Conn
	}
	rep := servicesJSON{OK: true, Services: []serviceJSON{}}
	addons := readAddons(reposDir)
	var rows []serviceJSON
	srcs := []src{{"system", h.sys}, {"user", h.sess}}
	units := map[string][]unitRow{}
	h.unlocked(func() {
		for _, s := range srcs {
			units[s.scope], _ = listUnits(s.conn)
		}
	})
	for _, s := range srcs {
		for _, u := range units[s.scope] {
			if !strings.HasSuffix(u.Name, ".service") || u.Active != "active" || u.Sub != "running" {
				continue
			}
			g := s.scope
			_, isAddon := addons.of(u.Name)
			if isAddon {
				g = "addons"
			}
			desc := u.Desc
			if i := strings.LastIndex(desc, " ("); i > 0 && strings.HasSuffix(desc, ")") && isAddon {
				desc = desc[:i] // "Flashlight ... (sftorch)": the name is already the title
			}
			rows = append(rows, serviceJSON{ID: s.scope + ":" + u.Name, Unit: u.Name, Scope: s.scope,
				Name: unitBase(u.Name), Desc: desc, State: u.Sub, Locked: serviceLocked(s.scope, u.Name, addons), Group: g})
		}
	}
	if len(rows) == 0 {
		return servicesJSON{OK: false, Services: []serviceJSON{}}
	}
	snap := h.snapshot()
	byUnit := map[string][]sample{}
	cpu := map[string]float64{}
	for _, p := range snap.samples {
		if p.e.unit != "" {
			byUnit[p.e.unit] = append(byUnit[p.e.unit], p)
			cpu[p.e.unit] += snap.cpuPct[p.pid]
		}
	}
	budget := 10
	for i := range rows {
		ps := byUnit[rows[i].ID]
		rows[i].CPU = round1(cpu[rows[i].ID])
		rows[i].MemKb = int64(h.pss.memKb(ps, &budget))
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if groupRank[a.Group] != groupRank[b.Group] {
			return groupRank[a.Group] < groupRank[b.Group]
		}
		if a.MemKb != b.MemKb {
			return a.MemKb > b.MemKb
		}
		return a.ID < b.ID
	})
	rep.Services = rows
	return rep
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._-]*\.(service|socket)$`)

func splitUnitID(id string) (scope, unit string, ok bool) {
	i := strings.IndexByte(id, ':')
	if i < 0 {
		return "", "", false
	}
	scope, unit = id[:i], id[i+1:]
	if scope != "system" && scope != "user" {
		return "", "", false
	}
	if !unitRe.MatchString(unit) {
		return "", "", false
	}
	return scope, unit, true
}

// serviceAction restarts or stops an unlocked service.
func serviceAction(sys, sess *dbus.Conn, id, action string) error {
	scope, unit, ok := splitUnitID(id)
	if !ok || !strings.HasSuffix(unit, ".service") {
		return fmt.Errorf("unknown service")
	}
	if serviceLocked(scope, unit, readAddons(reposDir)) {
		return fmt.Errorf("%s is a core service and cannot be stopped", unitBase(unit))
	}
	c := sys
	if scope == "user" {
		c = sess
	}
	return unitAction(c, scope, unit, action)
}

// unitAction lets the systemd of a scope restart or stop a unit, whatever it is.
func unitAction(c *dbus.Conn, scope, unit, action string) error {
	method := ""
	switch action {
	case "restart":
		method = "RestartUnit"
	case "stop":
		method = "StopUnit"
	default:
		return fmt.Errorf("unknown action")
	}
	id := scope + ":" + unit
	log.Printf("%s %s", action, id)
	if c != nil {
		var job dbus.ObjectPath
		err := busCall(c, systemdName, "/org/freedesktop/systemd1", systemdName+".Manager."+method, unit, "replace").Store(&job)
		if err == nil {
			return nil
		}
		log.Printf("%s %s over D-Bus: %v", action, id, err)
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("systemd did not answer") // it may still do it: not twice
		}
	}
	var out string
	var err error
	if scope == "user" {
		out, err = runUser(30*time.Second, "systemctl", "--user", action, unit)
	} else {
		out, err = run(30*time.Second, "/usr/bin/systemctl", action, unit)
	}
	if err != nil {
		return fmt.Errorf("%s failed: %s", action, strings.TrimSpace(out))
	}
	return nil
}

// ---------- Startup ----------

type bootUnit struct {
	scope, unit, name, icon, group string
	pkg                            string // the add-on it belongs to
	fixed                          bool   // its package starts it directly: shown, but cannot be switched
}

// addonIcons are theme icons for add-ons without an app of their own.
var addonIcons = map[string]string{
	"sftorch": "icon-m-flashlight", "sfalarmkeys": "icon-m-alarm", "sfbridge": "icon-m-notifications",
	"sfeq": "icon-m-levels", "sfwallhaven": "icon-m-image", "sfvolume": "icon-m-speaker", "sfbar": "icon-m-home",
}

// bootUnits are the units the Startup tab shows: the add-ons' services
// (found on the phone, see discoverAddonUnits) and a fixed list of core
// units that are only shown. SSH is deliberately not here: whether sshd
// starts is never changed by this helper, which answers anyone on the user's
// session bus.
func bootUnits() []bootUnit {
	out := discoverAddonUnits(readAddons(reposDir), unitDirs, vendorDirs)
	for i := range out {
		if ic := addonIcons[out[i].pkg]; ic != "" {
			out[i].icon = ic
		}
	}
	return append(out, []bootUnit{
		{scope: "system", unit: "connman.service", name: "Connection manager", icon: "icon-m-wlan", group: "core"},
		{scope: "system", unit: "ofono.service", name: "Mobile network", icon: "icon-m-mobile-network", group: "core"},
		{scope: "system", unit: "mce.service", name: "Mode control", icon: "icon-m-diagnostic", group: "core"},
		{scope: "system", unit: "dsme.service", name: "Device state", icon: "icon-m-device-lock", group: "core"},
		{scope: "system", unit: "bluetooth.service", name: "Bluetooth", icon: "icon-m-bluetooth", group: "core"},
		{scope: "system", unit: "appsupport@" + userName + ".service", name: "Android App Support", icon: "icon-m-android", group: "core"},
		{scope: "user", unit: "lipstick.service", name: "Home screen", icon: "icon-m-home", group: "core"},
		{scope: "user", unit: "pulseaudio.service", name: "Sound", icon: "icon-m-speaker", group: "core"},
	}...)
}

// androidSupport tells whether Android App Support is installed.
func androidSupport() bool { return unitFileExists("system", "appsupport@"+userName+".service") }

func unitFileExists(scope, unit string) bool {
	dirs := []string{"/etc/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"}
	if scope == "user" {
		dirs = []string{"/etc/systemd/user", "/usr/lib/systemd/user"}
	}
	name := unit
	if i := strings.IndexByte(unit, '@'); i > 0 {
		name = unit[:i+1] + "." + strings.TrimPrefix(filepath.Ext(unit), ".")
	}
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, name)); err == nil {
			return true
		}
	}
	return false
}

type startupJSON struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Group  string `json:"group"`
	Name   string `json:"name"`
	Desc   string `json:"desc"`
	Icon   string `json:"icon"`
	On     bool   `json:"on"`
	Locked bool   `json:"locked"`
}

type startupReplyJSON struct {
	OK    bool          `json:"ok"`
	Items []startupJSON `json:"items"`
}

func unitEnabled(ctx context.Context, c *dbus.Conn, unit string) (state string, on bool) {
	state = unitFileState(ctx, c, unit)
	switch state {
	case "enabled", "enabled-runtime", "static", "indirect", "generated", "alias", "linked", "linked-runtime":
		return state, true
	}
	return state, false
}

func findBootUnit(scope, unit string) *bootUnit {
	for _, b := range bootUnits() {
		if b.scope == scope && b.unit == unit {
			return &b
		}
	}
	return nil
}

func (h *helper) startupReply(androidItems []startupJSON) startupReplyJSON {
	rep := startupReplyJSON{OK: true, Items: []startupJSON{}}
	var core []startupJSON
	type found struct {
		bootUnit
		on bool
	}
	var units []found
	buses := map[string]*dbus.Conn{"system": h.sys, "user": h.sess}
	h.unlocked(func() {
		all := bootUnits()
		for _, scope := range []string{"system", "user"} {
			ctx, cancel := context.WithTimeout(context.Background(), busWait) // for all of them
			for _, b := range all {
				if b.scope != scope || !unitFileExists(b.scope, b.unit) {
					continue
				}
				if state, on := unitEnabled(ctx, buses[scope], b.unit); state != "" {
					units = append(units, found{b, on})
				}
			}
			cancel()
		}
	})
	for _, b := range units {
		on := b.on
		name, icon := b.name, b.icon
		if b.pkg != "" {
			if a, ok := h.procs.ix.sfByID["s:"+b.pkg]; ok && a.icon != "" {
				icon = a.icon // the add-on's own app icon
			}
		}
		it := startupJSON{ID: b.scope + ":" + b.unit, Kind: "service", Group: b.group, Name: name,
			Desc: b.unit, Icon: icon, On: on || b.fixed, Locked: b.group == "core" || b.fixed}
		if b.group == "core" {
			core = append(core, it)
		} else {
			rep.Items = append(rep.Items, it)
		}
	}
	rep.Items = append(rep.Items, androidItems...)
	rep.Items = append(rep.Items, core...)
	return rep
}

// setUnitStartup enables or disables an add-on or extra unit at boot.
func setUnitStartup(c *dbus.Conn, scope, unit string, on bool) (bool, error) {
	b := findBootUnit(scope, unit)
	if b == nil || b.group == "core" || b.fixed {
		return false, fmt.Errorf("%s cannot be changed", unitBase(unit))
	}
	verb := "disable"
	if on {
		verb = "enable"
	}
	log.Printf("%s %s:%s at boot", verb, scope, unit)
	var out string
	var err error
	if scope == "user" && on && b.group == "addons" {
		// the add-ons' packages enable their user services for every user
		// (systemctl --global enable); switching one back on does the same,
		// so the state matches what the package set up and what its
		// uninstall takes away, and drops a per-user link from older versions
		out, err = run(30*time.Second, "/usr/bin/systemctl", "--global", "enable", unit)
		if err == nil {
			_, _ = runUser(30*time.Second, "systemctl", "--user", "disable", unit)
			_, _ = runUser(30*time.Second, "systemctl", "--user", "daemon-reload")
		}
	} else if scope == "user" {
		out, err = runUser(30*time.Second, "systemctl", "--user", verb, unit)
		if err == nil && !on {
			// "systemctl --user disable" only removes the user's own links. A
			// unit enabled for every user (systemctl --global enable, links in
			// /etc/systemd/user) needs --global disable, as root.
			if globallyEnabled(unit) {
				out, err = run(30*time.Second, "/usr/bin/systemctl", "--global", "disable", unit)
			}
		}
		if err == nil && !on {
			// a package may also ship a wants link in the vendor directory,
			// which no disable removes (a package update brings it back)
			links, _ := filepath.Glob("/usr/lib/systemd/user/*.wants/" + unit)
			for _, l := range links {
				if t, e := os.Readlink(l); e == nil && filepath.Base(t) == unit {
					if e := os.Remove(l); e != nil {
						log.Printf("remove %s: %v", l, e)
					} else {
						log.Printf("removed the package's link %s", l)
					}
				}
			}
		}
		if !on {
			_, _ = runUser(30*time.Second, "systemctl", "--user", "daemon-reload")
		}
	} else {
		out, err = run(30*time.Second, "/usr/bin/systemctl", verb, unit)
	}
	if err != nil {
		return false, fmt.Errorf("%s failed: %s", verb, strings.TrimSpace(out))
	}
	ctx, cancel := context.WithTimeout(context.Background(), busWait)
	defer cancel()
	state, now := unitEnabled(ctx, c, unit)
	if state == "" {
		return on, nil // no answer; the command went well
	}
	if !on && now {
		// say so rather than pretend: e.g. a unit without an install section
		// that something else pulls in, or a link we could not remove
		return now, fmt.Errorf("%s still starts at boot (%s)", unitBase(unit), state)
	}
	return now, nil
}

// globallyEnabled tells whether a user unit is enabled for every user.
func globallyEnabled(unit string) bool {
	out, _ := run(15*time.Second, "/usr/bin/systemctl", "--global", "is-enabled", unit)
	first := strings.TrimSpace(out)
	if i := strings.IndexByte(first, '\n'); i >= 0 {
		first = strings.TrimSpace(first[:i])
	}
	return first == "enabled"
}
