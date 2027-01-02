package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Which app a process belongs to. The first that fits decides:
//
//  1. what it can only be: this helper, a kernel thread, the home screen. In
//     Android the owner of the process, as nearly every app has a user id of
//     its own.
//  2. a systemd unit of the user that is named like a launcher entry. An entry
//     the user made has to start the unit's main process too.
//  3. a sandbox (firejail) whose command is the program of an entry.
//  4. its own command line: the program of an entry, or its script.
//  5. its parent: the nearest ancestor that one of these tells something about.
//
// Everything else is Sailfish OS. Boosters are processes that wait to become an
// app: they stay Sailfish OS until they do, or every app that could be started
// quickly would look like a running one.
//
// A process is looked at once and again when its name, its parent or the
// launcher entries change: a booster becomes the app in the same process.

// evidence is what tells whose a process is.
type evidence byte

const (
	evNone    evidence = iota // nothing of its own: it is what its parent is
	evFixed                   // it cannot be anything else
	evUnit                    // the systemd unit
	evSandbox                 // the command of its sandbox
	evCommand                 // its command line
)

type boosterPart byte

const (
	noBooster      boosterPart = iota
	boosterDaemon              // starts the waiting ones; also the sandbox around it
	boosterWaiting             // becomes an app
)

// procEntry is what we know about one process; kept while it lives.
type procEntry struct {
	start    uint64 // starttime from /proc/PID/stat, tells a reused pid apart
	ppid     int
	comm     string
	gen      uint64 // of the index it was decided with
	kernel   bool
	uid      uint32
	sameUser bool   // all its user ids are uid: no set-user-id program
	android  bool   // runs inside App Support
	unit     string // "system:x.service" or "user:x.service", "" if none
	passing  bool   // the unit was made for this run only (systemd-run)
	locked   bool   // installed, and the Services tab does not stop it
	window   bool   // the app itself in its unit, and not what belongs to it
	prestart bool

	starts string // the entry that starts its program, "" if none

	group string // battery / apps group id
	ev    evidence
	own   string // the group its own evidence tells, "" for evNone

	booster boosterPart
	app     string // a daemon that starts only this app: its group
	space   int    // length of the command line's memory
	full    bool   // and whether the command line fills it

	unsure bool // no name yet
	looks  int  // how many more scans look at it again for that
	asked  bool // its uid_map was read

	ticks uint64  // processor time at the last scan
	spent []spell // of its earlier groups, until the recorder books it
}

// spell is the time a process was in a group, up to a count of ticks.
type spell struct {
	group string
	upTo  uint64
}

const looksForName = 3

// read reads one file of a process. Every read of a scan goes through here.
func (t *procTable) read(pid int, name string) []byte {
	t.reads++
	return readProc(filepath.Join(t.root, strconv.Itoa(pid), name))
}

// look reads what a process says about itself.
func (t *procTable) look(pid int, st procStat) (*procEntry, []string) {
	e := &procEntry{start: st.start, ppid: st.ppid, comm: st.comm, kernel: st.kernel, gen: t.ix.gen}
	if st.kernel {
		return e, nil
	}
	e.unit, e.android = parseCgroup(string(t.read(pid, "cgroup")))
	e.uid, e.sameUser = parseUIDs(string(t.read(pid, "status")))
	line := t.read(pid, "cmdline")
	args := splitCmdline(line)
	e.space = len(line)
	e.full = e.space < 2 || line[e.space-2] != 0
	for _, a := range args {
		if a == "-prestart" {
			e.prestart = true
		}
	}
	e.booster, e.app = t.boosterOf(args) // here, as its children are decided by it
	if e.booster == noBooster {
		if a := t.ix.entryOf(programOf(jailed(args))); a != nil {
			e.starts = a.id
		}
	}
	if strings.HasPrefix(e.unit, "user:") {
		_, err := os.Stat(filepath.Join(t.transient, e.unit[5:]))
		e.passing = err == nil && !t.installed(e.unit[5:])
	}
	return e, args
}

// parseUIDs reads the user from /proc/PID/status. The owner of /proc/PID is not
// the same: it is root for every process that gave up being root on its own.
func parseUIDs(status string) (uid uint32, same bool) {
	i := strings.Index(status, "\nUid:")
	if i < 0 {
		return 0, false
	}
	line, _, _ := strings.Cut(status[i+5:], "\n")
	ids := strings.Fields(line)
	if len(ids) != 4 {
		return 0, false
	}
	n, err := strconv.ParseUint(ids[0], 10, 32)
	return uint32(n), err == nil && ids[1] == ids[0] && ids[2] == ids[0] && ids[3] == ids[0]
}

// identify decides by the process's own evidence. Only for an installed unit
// it looks up whether the Services tab can stop it.
func (t *procTable) identify(pid int, e *procEntry, args []string, find func(pid int) *procEntry) {
	e.ev, e.own = evFixed, idSystem
	switch {
	case e.kernel, pid == 1, strings.HasPrefix(e.unit, "system:user@"): // the systemd of the phone and of the user
	case pid == t.self:
		e.own = idSelf
	case e.android:
		name := ""
		if len(args) > 0 {
			name = strings.TrimSpace(args[0])
		}
		e.unsure = androidUnnamed(name)
		e.own = t.androidApp(e.uid, name)
	case len(args) == 0:
		e.ev, e.own, e.unsure = evNone, "", true // just replaced by another program, or dead
	default:
		e.ev, e.own = t.hostApp(e, args, find)
	}
}

// androidApp names the app by the owner of the process, and by its name when
// packages share the owner or the owner is nobody's (an isolated process).
func (t *procTable) androidApp(uid uint32, name string) string {
	if i := strings.IndexByte(name, ':'); i > 0 {
		name = name[:i]
	}
	if ids := t.ix.owners[t.ids.inside(uid)]; len(ids) > 0 {
		for _, id := range ids {
			if id == "a:"+name {
				return id
			}
		}
		return ids[0]
	}
	if t.ix.thirdParty[name] {
		return "a:" + name
	}
	return idAndroidSys
}

// Android process names that are not a package yet (fresh zygote forks).
func androidUnnamed(n string) bool {
	return n == "" || n == "zygote64" || n == "zygote" || n == "<pre-initialized>" || n == "usap64" || n == "usap32"
}

// mainOf is the first process of its unit, as far as its ancestors tell.
func (e *procEntry) mainOf(find func(pid int) *procEntry) *procEntry {
	for depth := 0; depth < 64; depth++ {
		p := find(e.ppid)
		if p == nil || p.unit != e.unit {
			break
		}
		e = p
	}
	return e
}

func (t *procTable) hostApp(e *procEntry, args []string, find func(pid int) *procEntry) (evidence, string) {
	base := filepath.Base(args[0])
	if base == "lipstick" {
		return evFixed, idHome
	}
	if strings.HasPrefix(e.unit, "user:") {
		if a := t.ix.sfByID["s:"+strings.TrimSuffix(e.unit[5:], ".service")]; a != nil && (!a.mine || a.copied || e.mainOf(find).starts == a.id) {
			e.locked = !e.passing && t.refused(e.unit[5:])
			e.window = e.starts == a.id && !a.hidden
			return evUnit, a.id
		}
	}
	if e.booster != noBooster {
		return evNone, ""
	}
	p := programOf(jailed(args))
	if base == "firejail" {
		if a := t.ix.entryOf(p); a != nil {
			return evSandbox, a.id
		}
		return evNone, ""
	}
	if wrappers[base] != nil {
		return evNone, "" // waits for the program it started
	}
	if a := t.ix.entryOf(p); a != nil {
		return evCommand, a.id
	}
	// A booster has room for a command line only as long as its own was.
	whole := 1 // the program is the last thing in it
	if base == qmlRunner {
		whole = 2
	}
	if len(args) == whole && e.full && strings.HasPrefix(args[0], "/") {
		if b := find(e.ppid); b != nil && b.booster == boosterDaemon && b.space == e.space {
			if a := t.ix.entryStarting(p.key); a != nil {
				return evCommand, a.id
			}
		}
	}
	return evNone, ""
}

// jailed is the command inside a sandbox, or the command line itself.
func jailed(args []string) []string {
	if len(args) > 0 && filepath.Base(args[0]) == "firejail" {
		for i, a := range args {
			if a == "--" {
				return args[i+1:]
			}
		}
	}
	return args
}

// boosterOf tells a booster, also through its sandbox, and the only app a
// daemon starts if it has one (--application=).
func (t *procTable) boosterOf(line []string) (boosterPart, string) {
	args := jailed(line)
	if len(args) == 0 {
		return noBooster, ""
	}
	if strings.HasPrefix(args[0], "booster [") {
		return boosterWaiting, ""
	}
	if !strings.HasPrefix(filepath.Base(args[0]), "booster-") {
		return noBooster, ""
	}
	if len(args) < len(line) {
		return boosterDaemon, "" // only what the booster inside starts is the app
	}
	for _, a := range args[1:] {
		if name, ok := strings.CutPrefix(a, "--application="); ok {
			if a := t.ix.sfByID["s:"+name]; a != nil && (!a.mine || a.copied) {
				return boosterDaemon, a.id
			}
			if a := t.ix.byBin[filepath.Base(name)]; a != nil && (!a.mine || a.shared) {
				return boosterDaemon, a.id
			}
		}
	}
	return boosterDaemon, ""
}

// groupOf settles the group of a process: its own, or the one of its nearest
// ancestor with evidence.
func (e *procEntry) groupOf(find func(pid int) *procEntry) string {
	if e.ev != evNone {
		return e.own
	}
	if e.booster != noBooster {
		return idSystem
	}
	for pid, depth := e.ppid, 0; pid > 1 && depth < 64; depth++ {
		a := find(pid)
		switch {
		case a == nil:
			return idSystem
		case a.booster != noBooster:
			if a.app != "" {
				return a.app // no longer waiting, so it is what the booster is for
			}
			return idSystem
		case a.ev == evFixed && a.own != idSelf:
			return idSystem
		case a.ev != evNone:
			return a.own
		}
		pid = a.ppid
	}
	return idSystem
}

// learnIDs finds out how Android's user ids map to the phone's, once per run of
// Android: an update may change the numbers. They stay known when it stops.
func (t *procTable) learnIDs() {
	if e := t.cache[t.idsPid]; e != nil && e.android && e.start == t.idsStart {
		return
	}
	for pid, e := range t.cache {
		if !e.android || e.asked {
			continue
		}
		e.asked = true
		ids := parseUidMap(string(t.read(pid, "uid_map")))
		if len(ids) == 0 {
			continue
		}
		t.ids, t.idsPid, t.idsStart = ids, pid, e.start
		return
	}
}
