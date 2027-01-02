package main

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const clkTck = 100 // USER_HZ on this kernel (getconf CLK_TCK)

var pageKb = uint64(os.Getpagesize() / 1024)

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

	root      string                 // /proc
	transient string                 // where systemd keeps the units that are made for one run
	reads     int                    // files read
	installed func(unit string) bool // a unit of the user that came with the phone or a package
	refused   func(unit string) bool // one that the Services tab does not stop

	ids      uidMap // Android's user ids, and the process they are from
	idsPid   int
	idsStart uint64
}

func newProcTable(ix *appIndex) *procTable {
	return &procTable{ix: ix, cache: map[int]*procEntry{}, self: os.Getpid(), root: "/proc",
		transient: userRuntime + "/systemd/transient",
		installed: func(unit string) bool { return unitFileExists("user", unit) },
		refused:   func(unit string) bool { return serviceLocked("user", unit, readAddons(reposDir)) }}
}

// procStat is what we need from /proc/PID/stat.
type procStat struct {
	comm   string
	ppid   int
	kernel bool   // a kernel thread
	dead   bool   // only its number is left
	ticks  uint64 // utime + stime
	start  uint64
	rssKb  uint64
}

const pfKthread = 0x200000 // PF_KTHREAD in the kernel's flags of a task

func parseStat(b []byte) (p procStat, ok bool) {
	o := bytes.IndexByte(b, '(')
	c := bytes.LastIndexByte(b, ')')
	if o < 0 || c < o {
		return
	}
	p.comm = string(b[o+1 : c])
	f := strings.Fields(string(b[c+1:]))
	if len(f) < 22 {
		return
	}
	num := func(i int) uint64 {
		n, _ := strconv.ParseUint(f[i], 10, 64)
		return n
	}
	p.dead = f[0] == "Z" || f[0] == "X"
	p.ppid = int(num(1))
	p.kernel = num(6)&pfKthread != 0
	p.ticks = num(11) + num(12)
	p.start = num(19)
	p.rssKb = num(21) * pageKb
	return p, true
}

// maxProcFile caps what is read of one file in /proc: a command line can be
// megabytes long, and what tells whose it is stands at its beginning.
const maxProcFile = 64 << 10

func readProc(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxProcFile))
	if err != nil {
		return nil
	}
	return b
}

func cmdlineArgs(pid int) []string {
	b := readProc("/proc/" + strconv.Itoa(pid) + "/cmdline")
	return splitCmdline(b)
}

func splitCmdline(b []byte) []string {
	if b = bytes.TrimRight(b, "\x00"); len(b) == 0 {
		return nil
	}
	return strings.Split(string(b), "\x00")
}

// parseCgroup reads from /proc/PID/cgroup the systemd unit of a process and
// whether it lives in the App Support container.
func parseCgroup(text string) (unit string, android bool) {
	for _, l := range strings.Split(text, "\n") {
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
					if p == "init.scope" && i > 0 && strings.HasPrefix(parts[i-1], "user@") {
						unit = "system:" + parts[i-1] // the user's systemd itself
					}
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

// scan reads every process once: one stat file each, and more only of those
// not seen before or changed since.
func (t *procTable) scan() []sample {
	t.ix.refresh(false)
	d, err := os.Open(t.root)
	if err != nil {
		return nil
	}
	names, _ := d.Readdirnames(-1)
	d.Close()
	out := make([]sample, 0, len(names))
	seen := make(map[int]bool, len(names))
	type looked struct {
		pid  int
		e    *procEntry
		args []string
	}
	var news []looked
	for _, n := range names {
		if n[0] < '0' || n[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		st, ok := parseStat(t.read(pid, "stat"))
		if !ok {
			continue
		}
		e := t.cache[pid]
		same := e != nil && e.start == st.start
		// the kernel's workers are renamed for every piece of work
		changed := !same || !e.kernel && (e.comm != st.comm || e.ppid != st.ppid || e.gen != t.ix.gen)
		if changed || e.looks > 0 {
			old := e
			var args []string
			e, args = t.look(pid, st)
			e.looks = looksForName
			if same {
				e.group, e.ticks, e.spent, e.asked = old.group, old.ticks, old.spent, old.asked
				if !changed {
					e.looks = old.looks - 1
				}
			}
			t.cache[pid] = e
			news = append(news, looked{pid, e, args})
		}
		seen[pid] = true
		out = append(out, sample{pid: pid, ppid: st.ppid, ticks: st.ticks, rssKb: st.rssKb, e: e})
	}
	for pid := range t.cache {
		if !seen[pid] {
			delete(t.cache, pid)
		}
	}
	find := func(pid int) *procEntry { return t.cache[pid] }
	t.learnIDs()
	for _, n := range news {
		t.identify(n.pid, n.e, n.args, find)
		if !n.e.unsure {
			n.e.looks = 0
		}
	}
	for _, p := range out {
		e, g := p.e, p.e.groupOf(find)
		if e.group != "" && e.group != g {
			e.spent = append(e.spent, spell{e.group, e.ticks})
		}
		e.group, e.ticks = g, p.ticks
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
