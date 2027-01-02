package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// Stopping a Sailfish app. What belongs to it was decided in some scan before.
// Right before a signal that is decided again from /proc, with the launcher
// entries as last read. Once the app has ended nothing tells any more what it
// started: then only the process has to be the same and no app itself. Of a
// unit one process is checked, and systemd is asked about the unit. The app is
// asked to end first, what it started only if it is still there when the app
// is gone.

// stopPatience is how long a process may take to end when asked to.
var stopPatience = 4 * time.Second

type target struct {
	pid   int
	start uint64
	comm  string
	left  bool // started by the app, and nothing of its own says so
	alone bool // and the app has ended since
}

type stopPlan struct {
	units []target // one process each of the units made for this run of the app
	own   []target
	left  []target
}

// mayStop: only what runs as the user and only as the user, and is not kept
// ready by the system (-prestart) or fixed. In an installed unit that is named
// like its app, only the app itself, and only if the Services tab leaves the
// unit alone: a unit that it can stop is stopped there.
func (e *procEntry) mayStop() bool {
	if e.uid != userUID || !e.sameUser || e.ev == evFixed || e.prestart {
		return false
	}
	return e.ev != evUnit || e.passing || e.locked && e.window
}

// service: it runs in an installed unit that the Services tab can stop.
func (e *procEntry) service() bool { return e.ev == evUnit && !e.passing && !e.locked }

// lock tells whether a group is never stopped, whatever the UI asks, and
// whether that is because only a service of it runs that the Services tab can stop.
func (h *helper) lock(id string) (locked, service bool) {
	switch {
	case id == idHome, id == idSelf, id == idAndroidSys, id == idSystem, id == idScreen, id == idStandby:
		return true, false
	case strings.HasPrefix(id, "a:"):
		pkg := id[2:]
		return protectedPackages[pkg] || !h.procs.ix.thirdParty[pkg], false
	case strings.HasPrefix(id, "s:"):
		runs, may := false, false
		for _, e := range h.procs.cache {
			if e.group != id {
				continue
			}
			if e.prestart {
				return true, false // kept running by the system (Phone)
			}
			runs, may, service = true, may || e.mayStop(), service || e.service()
		}
		return runs && !may, runs && !may && service
	}
	return true, false
}

func (h *helper) locked(id string) bool {
	locked, _ := h.lock(id)
	return locked
}

func (h *helper) stoppable(id string) bool {
	return (strings.HasPrefix(id, "a:") || strings.HasPrefix(id, "s:")) && !h.locked(id)
}

// refusal is why a locked app is not stopped.
func (h *helper) refusal(id string) error {
	name := h.procs.ix.meta(id).Name
	if _, service := h.lock(id); service {
		return fmt.Errorf("%s runs as a service, see Services", name)
	}
	return fmt.Errorf("%s is a system component and cannot be stopped", name)
}

// planStop sorts out what to stop of an app.
func (h *helper) planStop(id string, samples []sample) stopPlan {
	var p stopPlan
	units := map[string]bool{}
	for _, s := range samples {
		e := s.e
		if e.group != id || s.pid <= 1 || s.pid == h.procs.self || !e.mayStop() {
			continue
		}
		t := target{pid: s.pid, start: e.start, comm: e.comm, left: e.ev == evNone}
		switch {
		case e.ev == evUnit && e.passing:
			if !units[e.unit] {
				units[e.unit] = true
				p.units = append(p.units, t)
			}
		case t.left:
			p.left = append(p.left, t)
		default:
			p.own = append(p.own, t)
		}
	}
	return p
}

// now decides again whose a process is and takes nothing from earlier scans.
func (t *procTable) now(pid int) *procEntry {
	seen := map[int]*procEntry{}
	var find func(pid int) *procEntry
	find = func(pid int) *procEntry {
		if e, ok := seen[pid]; ok {
			return e
		}
		seen[pid] = nil
		st, ok := parseStat(t.read(pid, "stat"))
		if !ok {
			return nil
		}
		e, args := t.look(pid, st)
		seen[pid] = e
		t.identify(pid, e, args, find)
		return e
	}
	e := find(pid)
	if e != nil {
		e.group = e.groupOf(find)
	}
	return e
}

// still is the process if it is what it was when it was picked, else nil. The
// helper lock is held.
func (h *helper) still(t target, id string) *procEntry {
	e := h.procs.now(t.pid)
	if e == nil || e.start != t.start || !e.mayStop() || t.pid == h.procs.self {
		return nil
	}
	if t.alone {
		// it has lost the parent that told whose it is: it only must not have
		// become something else
		if e.ev != evNone || e.comm != t.comm {
			return nil
		}
	} else if e.group != id {
		return nil
	}
	return e
}

func (h *helper) send(t target, id string, sig syscall.Signal) bool {
	p, err := os.FindProcess(t.pid) // holds on to the process, not to its number
	if err != nil {
		return false
	}
	defer p.Release()
	return h.still(t, id) != nil && p.Signal(sig) == nil
}

// madeForRun asks systemd whether a unit of the user exists for this run only,
// so that stopping it stops an app and no service. A file in the right place
// does not say so: the user can put one there.
func madeForRun(c *dbus.Conn, unit, file string) (bool, error) {
	silent := fmt.Errorf("systemd did not answer")
	if c == nil {
		return false, silent
	}
	var path dbus.ObjectPath
	if err := busCall(c, systemdName, "/org/freedesktop/systemd1", systemdName+".Manager.GetUnit", unit).Store(&path); err != nil {
		log.Printf("unit %s: %v", unit, err)
		return false, silent
	}
	get := func(prop string, to interface{}) error {
		var v dbus.Variant
		if err := busCall(c, systemdName, path, "org.freedesktop.DBus.Properties.Get", systemdName+".Unit", prop).Store(&v); err != nil {
			return err
		}
		return v.Store(to)
	}
	var transient bool
	var fragment string
	if err := errors.Join(get("Transient", &transient), get("FragmentPath", &fragment)); err != nil {
		log.Printf("unit %s: %v", unit, err)
		return false, silent
	}
	return transient && fragment == file, nil
}

// stopSailfish is called with h.mu held; it releases the lock around slow commands.
func (h *helper) stopSailfish(id string, samples []sample) error {
	p := h.planStop(id, samples)
	n := 0
	for _, t := range p.units {
		e := h.still(t, id)
		if e == nil || e.ev != evUnit || !e.passing {
			continue
		}
		scope, unit, ok := splitUnitID(e.unit)
		if !ok {
			continue
		}
		var err error
		sess, made := h.sess, false
		h.unlocked(func() {
			if made, err = madeForRun(sess, unit, filepath.Join(h.procs.transient, unit)); made {
				err = unitAction(sess, scope, unit, "stop")
			}
		})
		if err != nil {
			return err
		}
		if !made {
			return fmt.Errorf("%s belongs to a service and cannot be stopped", h.procs.ix.meta(id).Name)
		}
		n++
	}
	signal := func(ts []target, sig syscall.Signal) {
		for _, t := range ts {
			if h.send(t, id, sig) {
				n++
			}
		}
	}
	left := p.left[:0]
	for _, t := range p.left {
		if h.still(t, id) != nil { // now, as later the parent cannot tell any more
			left = append(left, t)
		}
	}
	p.left = left
	signal(p.own, syscall.SIGTERM)
	if n == 0 {
		signal(p.left, syscall.SIGTERM) // nothing of the app itself to wait for
	}
	if n == 0 {
		return fmt.Errorf("not running")
	}
	log.Printf("stop %s: %d processes, %d started by it, %d units", id, len(p.own), len(p.left), len(p.units))
	patience := stopPatience
	go func() {
		step := func(ts []target, sig syscall.Signal) {
			h.mu.Lock()
			defer h.mu.Unlock()
			signal(ts, sig)
		}
		if !waitGone(p.own, patience) {
			step(p.own, syscall.SIGKILL)
			waitGone(p.own, patience)
		}
		if waitGone(p.left, 0) {
			return
		}
		for i := range p.left {
			p.left[i].alone = true
		}
		step(p.left, syscall.SIGTERM)
		if !waitGone(p.left, patience) {
			step(p.left, syscall.SIGKILL)
		}
	}()
	return nil
}

// waitGone waits until the processes ended, or the time is up.
func waitGone(ts []target, patience time.Duration) bool {
	for end := time.Now().Add(patience); ; time.Sleep(100 * time.Millisecond) {
		gone := true
		for _, t := range ts {
			b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", t.pid))
			if st, ok := parseStat(b); ok && st.start == t.start && !st.dead {
				gone = false
			}
		}
		if gone || !time.Now().Before(end) {
			return gone
		}
	}
}
