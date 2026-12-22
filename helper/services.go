package main

import (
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

// Our own add-on services.
var addonNames = map[string]bool{
	"sftorch": true, "sfeq": true, "sfalarmkeys": true, "sfbridge": true, "sfwallhaven": true, "sfpulse": true,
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

func serviceLocked(scope, unit string) bool {
	name := unitBase(unit)
	if addonNames[name] {
		return name == "sfpulse" // stopping the helper would stop this app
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

func listUnits(c *dbus.Conn) ([]unitRow, error) {
	if c == nil {
		return nil, fmt.Errorf("not connected")
	}
	var rows []unitRow
	err := c.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").
		Call("org.freedesktop.systemd1.Manager.ListUnits", 0).Store(&rows)
	return rows, err
}

func unitFileState(c *dbus.Conn, unit string) string {
	if c == nil {
		return ""
	}
	var st string
	err := c.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").
		Call("org.freedesktop.systemd1.Manager.GetUnitFileState", 0, unit).Store(&st)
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
	var rows []serviceJSON
	for _, s := range []src{{"system", h.sys}, {"user", h.sess}} {
		units, err := listUnits(s.conn)
		if err != nil {
			continue
		}
		for _, u := range units {
			if !strings.HasSuffix(u.Name, ".service") || u.Active != "active" || u.Sub != "running" {
				continue
			}
			g := s.scope
			if addonNames[unitBase(u.Name)] {
				g = "addons"
			}
			desc := u.Desc
			if i := strings.LastIndex(desc, " ("); i > 0 && strings.HasSuffix(desc, ")") && addonNames[unitBase(u.Name)] {
				desc = desc[:i] // "Flashlight ... (sftorch)": the name is already the title
			}
			rows = append(rows, serviceJSON{ID: s.scope + ":" + u.Name, Unit: u.Name, Scope: s.scope,
				Name: unitBase(u.Name), Desc: desc, State: u.Sub, Locked: serviceLocked(s.scope, u.Name), Group: g})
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
func (h *helper) serviceAction(id, action string) error {
	scope, unit, ok := splitUnitID(id)
	if !ok || !strings.HasSuffix(unit, ".service") {
		return fmt.Errorf("unknown service")
	}
	if serviceLocked(scope, unit) {
		return fmt.Errorf("%s is a core service and cannot be stopped", unitBase(unit))
	}
	method := ""
	switch action {
	case "restart":
		method = "RestartUnit"
	case "stop":
		method = "StopUnit"
	default:
		return fmt.Errorf("unknown action")
	}
	c := h.sys
	if scope == "user" {
		c = h.sess
	}
	log.Printf("%s %s", action, id)
	if c != nil {
		var job dbus.ObjectPath
		err := c.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").
			Call("org.freedesktop.systemd1.Manager."+method, 0, unit, "replace").Store(&job)
		if err == nil {
			return nil
		}
		log.Printf("%s %s over D-Bus: %v", action, id, err)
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
}

// bootUnits are the units the Startup tab shows; only the non-core ones can
// be switched. SSH is deliberately not here: whether sshd starts is never
// changed by this helper, which answers anyone on the user's session bus.
func bootUnits() []bootUnit {
	return []bootUnit{
		{"system", "sftorch.service", "Flashlight", "icon-m-flashlight", "addons"},
		{"system", "sfalarmkeys.service", "Alarm keys", "icon-m-alarm", "addons"},
		{"system", "sfbridge.service", "Notification bridge", "icon-m-notifications", "addons"},
		{"user", "sfeq.service", "Equalizer", "icon-m-levels", "addons"},
		{"user", "sfwallhaven.service", "Wallpapers", "icon-m-image", "addons"},
		{"system", "connman.service", "Connection manager", "icon-m-wlan", "core"},
		{"system", "ofono.service", "Mobile network", "icon-m-mobile-network", "core"},
		{"system", "mce.service", "Mode control", "icon-m-diagnostic", "core"},
		{"system", "dsme.service", "Device state", "icon-m-device-lock", "core"},
		{"system", "bluetooth.service", "Bluetooth", "icon-m-bluetooth", "core"},
		{"system", "appsupport@" + userName + ".service", "Android App Support", "icon-m-android", "core"},
		{"user", "lipstick.service", "Home screen", "icon-m-home", "core"},
		{"user", "pulseaudio.service", "Sound", "icon-m-speaker", "core"},
	}
}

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

func (h *helper) unitEnabled(scope, unit string) (state string, on bool) {
	c := h.sys
	if scope == "user" {
		c = h.sess
	}
	state = unitFileState(c, unit)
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
	for _, b := range bootUnits() {
		if !unitFileExists(b.scope, b.unit) {
			continue
		}
		state, on := h.unitEnabled(b.scope, b.unit)
		if state == "" {
			continue
		}
		name, icon := b.name, b.icon
		if strings.HasPrefix(b.unit, "sf") {
			if a, ok := h.procs.ix.sfByID["s:"+unitBase(b.unit)]; ok && a.icon != "" {
				icon = a.icon // the add-on's own app icon
			}
		}
		it := startupJSON{ID: b.scope + ":" + b.unit, Kind: "service", Group: b.group, Name: name,
			Desc: b.unit, Icon: icon, On: on, Locked: b.group == "core"}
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
func (h *helper) setUnitStartup(scope, unit string, on bool) (bool, error) {
	b := findBootUnit(scope, unit)
	if b == nil || b.group == "core" {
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
	state, now := h.unitEnabled(scope, unit)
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
