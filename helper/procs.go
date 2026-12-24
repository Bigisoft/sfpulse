package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const clkTck = 100 // USER_HZ on this kernel (getconf CLK_TCK)

var pageKb = uint64(os.Getpagesize() / 1024)

// procEntry is what we know about one process; kept while it lives.
type procEntry struct {
	start    uint64 // starttime from /proc/PID/stat, tells a reused pid apart
	group    string // battery / apps group id
	unit     string // "system:x.service" or "user:x.service", "" if none
	uid      uint32
	comm     string
	android  bool // runs inside App Support
	prestart bool
	recheck  bool // Android process that was not named yet when first seen
}

// sample is one process in one scan.
type sample struct {
	pid   int
	ppid  int
	ticks uint64 // utime + stime
	rssKb uint64
	e     *procEntry
}

type procTable struct {
	ix    *appIndex
	cache map[int]*procEntry
	self  int
}

func newProcTable(ix *appIndex) *procTable {
	return &procTable{ix: ix, cache: map[int]*procEntry{}, self: os.Getpid()}
}

// parseStat reads the fields we need from /proc/PID/stat.
func parseStat(b []byte) (comm string, ppid int, ticks, start, rss uint64, ok bool) {
	o := bytes.IndexByte(b, '(')
	c := bytes.LastIndexByte(b, ')')
	if o < 0 || c < o {
		return
	}
	comm = string(b[o+1 : c])
	f := strings.Fields(string(b[c+1:]))
	if len(f) < 22 {
		return
	}
	pp, _ := strconv.Atoi(f[1])
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	sta, _ := strconv.ParseUint(f[19], 10, 64)
	rs, _ := strconv.ParseUint(f[21], 10, 64)
	return comm, pp, ut + st, sta, rs * pageKb, true
}

func cmdlineArgs(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(b) == 0 {
		return nil
	}
	b = bytes.TrimRight(b, "\x00")
	return strings.Split(string(b), "\x00")
}

// cgroupInfo returns the systemd unit of a process and whether it lives in
// the App Support container.
func cgroupInfo(pid int) (unit string, android bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	if err != nil {
		return "", false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "appsupport@") {
			android = true
		}
		if !strings.Contains(l, ":name=systemd:") {
			continue
		}
		path := l[strings.Index(l, ":name=systemd:")+len(":name=systemd:"):]
		parts := strings.Split(path, "/")
		user := false
		for _, p := range parts {
			if strings.HasPrefix(p, "user@") && strings.HasSuffix(p, ".service") {
				user = true
			}
		}
		for i := len(parts) - 1; i >= 0; i-- {
			p := parts[i]
			if strings.HasSuffix(p, ".service") || strings.HasSuffix(p, ".scope") {
				if strings.HasSuffix(p, ".scope") {
					break
				}
				if user && strings.HasPrefix(p, "user@") {
					unit = "system:" + p
				} else if user {
					unit = "user:" + p
				} else {
					unit = "system:" + p
				}
				break
			}
		}
	}
	return
}

func procUID(pid int) uint32 {
	st, err := os.Stat("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return 0
	}
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return s.Uid
	}
	return 0
}

// Android process names that are not a package yet (fresh zygote forks).
func androidUnnamed(n string) bool {
	return n == "" || n == "zygote64" || n == "zygote" || n == "<pre-initialized>" || n == "usap64" || n == "usap32"
}

func (t *procTable) classify(pid int, comm string) *procEntry {
	e := &procEntry{comm: comm}
	e.unit, e.android = cgroupInfo(pid)
	e.uid = procUID(pid)
	args := cmdlineArgs(pid)
	switch {
	case pid == t.self:
		e.group = idSystem
	case len(args) == 0:
		e.group = idSystem // kernel thread
	case e.android:
		name := strings.TrimSpace(args[0])
		if androidUnnamed(name) {
			e.recheck = name != "zygote64" && name != "zygote"
			e.group = idAndroidSys
			break
		}
		pkg := name
		if i := strings.IndexByte(pkg, ':'); i > 0 {
			pkg = pkg[:i]
		}
		if t.ix.thirdParty[pkg] {
			e.group = "a:" + pkg
		} else {
			e.group = idAndroidSys
		}
	default:
		base := filepath.Base(args[0])
		key := base
		if base == "sailfish-qml" && len(args) > 1 {
			key = "sailfish-qml:" + args[1]
		}
		for _, a := range args[1:] {
			if a == "-prestart" {
				e.prestart = true
			}
		}
		if base == "lipstick" {
			e.group = idHome
		} else if a, ok := t.ix.byBin[key]; ok {
			e.group = a.id
		} else {
			e.group = idSystem
		}
	}
	return e
}

// scan reads every process once: one stat file each, plus cmdline and
// cgroup for processes not seen before.
func (t *procTable) scan() []sample {
	t.ix.refresh(false)
	d, err := os.Open("/proc")
	if err != nil {
		return nil
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	out := make([]sample, 0, len(names))
	seen := make(map[int]bool, len(names))
	for _, n := range names {
		if n[0] < '0' || n[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + n + "/stat")
		if err != nil {
			continue
		}
		comm, ppid, ticks, start, rss, ok := parseStat(b)
		if !ok {
			continue
		}
		e := t.cache[pid]
		if e == nil || e.start != start || e.recheck {
			e = t.classify(pid, comm)
			e.start = start
			t.cache[pid] = e
		}
		seen[pid] = true
		out = append(out, sample{pid: pid, ppid: ppid, ticks: ticks, rssKb: rss, e: e})
	}
	for pid := range t.cache {
		if !seen[pid] {
			delete(t.cache, pid)
		}
	}
	return out
}

// ---------- CPU deltas for the live views ----------

type cpuMark struct {
	start uint64
	ticks uint64
}

// cpuTracker turns two scans into per-process CPU percentages (of the whole
// machine, all cores = 100 %).
type cpuTracker struct {
	last      map[int]cpuMark
	lastTime  time.Time
	lastBusy  uint64
	lastTotal uint64
	ncpu      int

	// the figures of the last scan that measured, given again by a scan
	// within minCPUInterval of it; nil after mark
	lastPct      map[int]float64
	lastTotalPct float64
}

// minCPUInterval: two scans closer than this measure noise, not CPU use (a
// refresh right after a stop or a sort change follows the timer's scan).
const minCPUInterval = time.Second

// minMarkAge: a scan this soon after a mark measures noise too.
const minMarkAge = 250 * time.Millisecond

func newCPUTracker() *cpuTracker {
	return &cpuTracker{last: map[int]cpuMark{}, ncpu: numCPU()}
}

// liveSnapshot is one scan with CPU use since the previous one.
type liveSnapshot struct {
	samples []sample
	cpuPct  map[int]float64
	total   float64
}

// snapshot scans, and when the previous scan is missing or old takes a
// short second look so the first reply already has CPU figures.
func (h *helper) snapshot() liveSnapshot {
	tr := h.cpu
	if tr.lastTime.IsZero() || time.Since(tr.lastTime) > 20*time.Second {
		s := h.procs.scan()
		busy, total := cpuTotals()
		tr.mark(s, busy, total, time.Now())
		h.mu.Unlock()
		time.Sleep(500 * time.Millisecond)
		h.mu.Lock()
	}
	s := h.procs.scan()
	busy, total := cpuTotals()
	snap := liveSnapshot{samples: s}
	snap.cpuPct, snap.total = tr.rates(s, busy, total, time.Now())
	alive := make(map[int]bool, len(s))
	for _, p := range s {
		alive[p.pid] = true
	}
	h.pss.prune(alive)
	return snap
}

// rates gives each sampled process's CPU share, and the machine's, since the
// previous scan, and makes this scan the base of the next. Within
// minCPUInterval of the last scan that measured, it gives that scan's figures
// again (not for a pid reused since) and keeps the older base. Within
// minMarkAge of a mark (another caller during snapshot's second look) it gives
// no figures and keeps the mark as the base.
func (tr *cpuTracker) rates(s []sample, busy, total uint64, now time.Time) (map[int]float64, float64) {
	pct := make(map[int]float64, len(s))
	if tr.lastPct == nil && !tr.lastTime.IsZero() && now.Sub(tr.lastTime) < minMarkAge {
		return pct, 0
	}
	if tr.lastPct != nil && now.Sub(tr.lastTime) < minCPUInterval {
		for _, p := range s {
			if v, ok := tr.lastPct[p.pid]; ok && tr.last[p.pid].start == p.e.start {
				pct[p.pid] = v
			}
		}
		return pct, tr.lastTotalPct
	}
	if dt := now.Sub(tr.lastTime).Seconds(); !tr.lastTime.IsZero() && dt > 0 {
		for _, p := range s {
			if m, ok := tr.last[p.pid]; ok && m.start == p.e.start && p.ticks >= m.ticks {
				pct[p.pid] = float64(p.ticks-m.ticks) / clkTck / dt / float64(tr.ncpu) * 100
			}
		}
	}
	var totalPct float64
	if total > tr.lastTotal {
		totalPct = float64(busy-tr.lastBusy) / float64(total-tr.lastTotal) * 100
	}
	last := make(map[int]cpuMark, len(s))
	for _, p := range s {
		last[p.pid] = cpuMark{start: p.e.start, ticks: p.ticks}
	}
	tr.last, tr.lastTime = last, now
	tr.lastBusy, tr.lastTotal = busy, total
	tr.lastPct, tr.lastTotalPct = pct, totalPct
	return pct, totalPct
}

// mark makes a scan, and the machine's counters, the base of the next
// measurement without measuring, and drops the cached figures.
func (tr *cpuTracker) mark(s []sample, busy, total uint64, now time.Time) {
	last := make(map[int]cpuMark, len(s))
	for _, p := range s {
		last[p.pid] = cpuMark{start: p.e.start, ticks: p.ticks}
	}
	tr.last, tr.lastTime = last, now
	tr.lastBusy, tr.lastTotal = busy, total
	tr.lastPct = nil
}

// ---------- memory: proportional set size, cached ----------

type pssEntry struct {
	start uint64
	kb    uint64
	at    time.Time
}

// pssCache reads smaps_rollup (shared pages split between users) for a few
// processes per call and remembers the value for a minute, so the 3 s
// refresh stays cheap. Until a process is read its RSS stands in.
type pssCache struct {
	m map[int]pssEntry
}

func readPss(pid int) (uint64, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/smaps_rollup")
	if err != nil {
		return 0, false
	}
	i := bytes.Index(b, []byte("\nPss:"))
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(string(b[i+5 : i+5+bytes.IndexByte(b[i+5:], '\n')]))
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseUint(f[0], 10, 64)
	return v, err == nil
}

// memKb returns the memory of the given processes, refreshing at most
// budget stale entries.
func (c *pssCache) memKb(ps []sample, budget *int) uint64 {
	var sum uint64
	for _, p := range ps {
		e, ok := c.m[p.pid]
		if (!ok || e.start != p.e.start || time.Since(e.at) > time.Minute) && *budget > 0 {
			*budget--
			if v, ok2 := readPss(p.pid); ok2 {
				e = pssEntry{start: p.e.start, kb: v, at: time.Now()}
				c.m[p.pid] = e
				ok = true
			}
		}
		if ok && e.start == p.e.start {
			sum += e.kb
		} else {
			sum += p.rssKb
		}
	}
	return sum
}

func (c *pssCache) prune(alive map[int]bool) {
	for pid := range c.m {
		if !alive[pid] {
			delete(c.m, pid)
		}
	}
}
