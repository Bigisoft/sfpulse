package main

import (
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

const attachCmd = "/usr/sbin/appsupport-attach"

var pkgRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z0-9_]+)+$`)

// isAppGroup: groups shown on the Apps tab.
func isAppGroup(id string) bool {
	return strings.HasPrefix(id, "a:") || strings.HasPrefix(id, "s:") || id == idAndroidSys
}

// locked: groups that are never stopped, whatever the UI asks.
func (h *helper) locked(id string) bool {
	switch {
	case id == idHome, id == idSelf, id == idAndroidSys, id == idSystem, id == idScreen, id == idStandby:
		return true
	case strings.HasPrefix(id, "a:"):
		pkg := id[2:]
		return protectedPackages[pkg] || !h.procs.ix.thirdParty[pkg]
	case strings.HasPrefix(id, "s:"):
		for _, e := range h.procs.cache {
			if e.group == id && e.prestart {
				return true // kept running by the system (Phone)
			}
		}
		return false
	}
	return true
}

func (h *helper) stoppable(id string) bool {
	return (strings.HasPrefix(id, "a:") || strings.HasPrefix(id, "s:")) && !h.locked(id)
}

type appJSON struct {
	ID     string  `json:"id"`
	Kind   string  `json:"kind"`
	Name   string  `json:"name"`
	Icon   string  `json:"icon"`
	PID    int     `json:"pid"`
	Procs  int     `json:"procs"`
	CPU    float64 `json:"cpu"`
	MemKb  int64   `json:"memKb"`
	Locked bool    `json:"locked"`
}

type appsJSON struct {
	OK         bool      `json:"ok"`
	CPUPct     float64   `json:"cpuPct"`
	MemUsedKb  int64     `json:"memUsedKb"`
	MemTotalKb int64     `json:"memTotalKb"`
	Apps       []appJSON `json:"apps"`
}

type groupLive struct {
	procs   []sample
	cpu     float64
	mainPID int
	mainRSS uint64
}

func groupSnapshot(snap liveSnapshot, keep func(string) bool) map[string]*groupLive {
	g := map[string]*groupLive{}
	for _, p := range snap.samples {
		if !keep(p.e.group) {
			continue
		}
		gl := g[p.e.group]
		if gl == nil {
			gl = &groupLive{}
			g[p.e.group] = gl
		}
		gl.procs = append(gl.procs, p)
		gl.cpu += snap.cpuPct[p.pid]
		if p.rssKb > gl.mainRSS {
			gl.mainRSS, gl.mainPID = p.rssKb, p.pid
		}
	}
	return g
}

func (h *helper) appsReply(sortBy string) appsJSON {
	snap := h.snapshot()
	groups := groupSnapshot(snap, isAppGroup)
	total, avail := meminfo()
	rep := appsJSON{OK: true, CPUPct: round1(snap.total), MemUsedKb: total - avail, MemTotalKb: total, Apps: []appJSON{}}
	budget := 14
	for id, gl := range groups {
		m := h.procs.ix.meta(id)
		mem := h.pss.memKb(gl.procs, &budget)
		rep.Apps = append(rep.Apps, appJSON{ID: id, Kind: m.Kind, Name: m.Name, Icon: m.Icon, PID: gl.mainPID,
			Procs: len(gl.procs), CPU: round1(gl.cpu), MemKb: int64(mem), Locked: h.locked(id)})
	}
	sort.Slice(rep.Apps, func(i, j int) bool {
		a, b := rep.Apps[i], rep.Apps[j]
		if sortBy == "cpu" && a.CPU != b.CPU {
			return a.CPU > b.CPU
		}
		if a.MemKb != b.MemKb {
			return a.MemKb > b.MemKb
		}
		return a.ID < b.ID
	})
	return rep
}

// ---------- Detail ----------

type detailJSON struct {
	OK        bool    `json:"ok"`
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	Name      string  `json:"name"`
	Icon      string  `json:"icon"`
	Desc      string  `json:"desc"`
	Running   bool    `json:"running"`
	Stoppable bool    `json:"stoppable"`
	Locked    bool    `json:"locked"`
	Pct       float64 `json:"pct"`
	Mah       float64 `json:"mah"`
	Fg        int64   `json:"fg"`
	Bg        int64   `json:"bg"`
	CPU       int64   `json:"cpu"`
	CPUNow    float64 `json:"cpuNow"`
	MemKb     int64   `json:"memKb"`
	Procs     int     `json:"procs"`
	Conns     int     `json:"conns"`
	BootKnown bool    `json:"bootKnown"`
	BootOn    bool    `json:"bootOn"`
	Asleep    bool    `json:"asleep"` // stopped in Pulse, stays stopped until opened
	// Android keeps starting it, so Pulse no longer stops it again (sleep.go)
	SleepGaveUp bool   `json:"sleepGaveUp"`
	SleepReason string `json:"sleepReason"` // autofill, accessibility, notifications, keyboard or ""
}

func (h *helper) detailReply(id string) detailJSON {
	m := h.procs.ix.meta(id)
	rep := detailJSON{OK: true, ID: id, Kind: m.Kind, Name: m.Name, Icon: m.Icon, Desc: m.Desc}
	if s := h.bat.st.Cur; s != nil {
		_, factor := h.bat.scale(s, h.bat.last)
		for _, c := range h.consumers(s, factor) {
			if c.ID == id {
				rep.Pct, rep.Mah, rep.Fg, rep.Bg, rep.CPU = c.Pct, c.Mah, c.Fg, c.Bg, c.CPU
				if c.Name != "" {
					rep.Name, rep.Icon = c.Name, c.Icon
				}
				break
			}
		}
	}
	if id != idScreen && id != idStandby {
		snap := h.snapshot()
		groups := groupSnapshot(snap, func(g string) bool { return g == id })
		if gl := groups[id]; gl != nil {
			budget := 8
			rep.Running = true
			rep.Procs = len(gl.procs)
			rep.CPUNow = round1(gl.cpu)
			rep.MemKb = int64(h.pss.memKb(gl.procs, &budget))
			rep.Conns = h.countConns(id, gl.procs)
		}
	}
	rep.Locked = h.locked(id)
	rep.Stoppable = rep.Running && h.stoppable(id)
	if strings.HasPrefix(id, "a:") {
		if on, known := h.boot.state(id[2:]); known {
			rep.BootKnown, rep.BootOn = true, on
		}
		if e := h.sleep.entry(id[2:]); e != nil {
			rep.Asleep, rep.SleepGaveUp, rep.SleepReason = true, e.GaveUp, e.Reason
		}
	}
	return rep
}

// ---------- Sleeping ----------

type sleepingAppJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Icon   string `json:"icon"`
	Since  string `json:"since"` // RFC 3339
	GaveUp bool   `json:"gaveUp"`
	Reason string `json:"reason"`
}

type sleepingJSON struct {
	OK   bool              `json:"ok"`
	Apps []sleepingAppJSON `json:"apps"`
}

func (h *helper) sleepingReply() sleepingJSON {
	rep := sleepingJSON{OK: true, Apps: []sleepingAppJSON{}}
	for _, e := range h.sleep.list() {
		m := h.procs.ix.androidMeta(e.Pkg)
		rep.Apps = append(rep.Apps, sleepingAppJSON{ID: "a:" + e.Pkg, Name: m.Name, Icon: m.Icon, Since: e.Since,
			GaveUp: e.GaveUp, Reason: e.Reason})
	}
	sort.SliceStable(rep.Apps, func(i, j int) bool {
		return strings.ToLower(rep.Apps[i].Name) < strings.ToLower(rep.Apps[j].Name)
	})
	return rep
}

// remindSleeping looks once a minute whether the reminder for sleeping apps
// (reminder.go) is due or no longer true. The helper lock is held.
func (h *helper) remindSleeping(now int64) {
	names := map[string]string{}
	for _, e := range h.sleep.list() {
		names[e.Pkg] = cleanName(h.procs.ix.androidMeta(e.Pkg).Name)
	}
	// the home screen may take its time
	go h.remind.update(now, h.bat.screen.on && !h.inCall.Load(), names)
}

// ---------- StopApp ----------

// keptOnStopAll: stoppable on their own, but left running by stop all.
// app/qml/sfpulse.qml keeps their rows shown after stop all.
var keptOnStopAll = map[string]bool{
	"com.android.vending": true, // microG's companion: purchase and licence checks
}

// stopAllPackages gives the Android packages stop all puts to sleep, each once,
// from the processes' groups.
func stopAllPackages(groups []string, stoppable func(string) bool) []string {
	var pkgs []string
	seen := map[string]bool{}
	for _, g := range groups {
		if !strings.HasPrefix(g, "a:") || seen[g] || keptOnStopAll[g[2:]] || !stoppable(g) {
			continue
		}
		seen[g] = true
		pkgs = append(pkgs, g[2:])
	}
	return pkgs
}

// stopApp is called with h.mu held; it releases the lock around slow commands.
func (h *helper) stopApp(id string) error {
	samples := h.procs.scan()
	switch {
	case id == "a:*":
		groups := make([]string, len(samples))
		for i, p := range samples {
			groups[i] = p.e.group
		}
		pkgs := stopAllPackages(groups, h.stoppable)
		h.mu.Unlock()
		defer h.mu.Lock()
		// one attach for all of them; each stays asleep until opened (sleep.go)
		err := h.sleep.put(pkgs)
		log.Printf("stopped %d Android apps, kept asleep until opened", len(pkgs))
		return err
	case strings.HasPrefix(id, "a:"):
		if !h.stoppable(id) {
			return fmt.Errorf("%s is a system component and cannot be stopped", h.procs.ix.meta(id).Name)
		}
		h.mu.Unlock()
		defer h.mu.Lock()
		log.Printf("stop %s, kept asleep until opened", id[2:])
		return h.sleep.put([]string{id[2:]})
	case strings.HasPrefix(id, "s:"):
		if !h.stoppable(id) {
			return fmt.Errorf("%s is a system component and cannot be stopped", h.procs.ix.meta(id).Name)
		}
		type target struct {
			pid   int
			start uint64
		}
		var ts []target
		for _, p := range samples {
			// only the user's own processes of this app, never root or system ones
			if p.e.group == id && p.e.uid == userUID && p.pid > 1 && p.pid != h.procs.self && !p.e.android &&
				usersProcess(p.pid, p.e.start) {
				ts = append(ts, target{p.pid, p.e.start})
			}
		}
		if len(ts) == 0 {
			return fmt.Errorf("not running")
		}
		for _, t := range ts {
			_ = syscall.Kill(t.pid, syscall.SIGTERM)
		}
		log.Printf("stop %s: SIGTERM to %d processes", id, len(ts))
		go func() {
			time.Sleep(4 * time.Second)
			for _, t := range ts {
				if usersProcess(t.pid, t.start) {
					_ = syscall.Kill(t.pid, syscall.SIGKILL)
				}
			}
		}()
		return nil
	}
	return fmt.Errorf("%s cannot be stopped", id)
}

// usersProcess looks again right before a signal: the scan remembers whose a
// process was when it was first seen, and it may have become root's since.
func usersProcess(pid int, start uint64) bool {
	status, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if uid, same := parseUIDs(string(status)); uid != userUID || !same {
		return false
	}
	now, err := readStatStart(pid)
	return err == nil && now == start
}

func readStatStart(pid int) (uint64, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}
	st, ok := parseStat(b)
	if !ok {
		return 0, fmt.Errorf("bad stat")
	}
	return st.start, nil
}
