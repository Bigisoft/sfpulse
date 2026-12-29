package main

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// The reminder for forgotten apps: an app Pulse put to sleep shows no
// notifications, and nobody remembers that after a while. When it has been
// asleep for a day the user is told once, at a moment the phone is in use.
//
// All reminded apps share one notice. It follows what is true: an app that
// wakes leaves it, and with the last one it goes. When the user closes it, its
// apps are not mentioned again until they are put to sleep anew.

const (
	remindAfter = 24 * 3600
	remindOwner = "sfpulse-asleep" // marks the notice, to find it again
	remindNames = 4                // apps named in the notice
)

// what is known of the reminder for a sleeping app (sleepEntry.Remind)
const (
	remindOpen = "open" // due, and not closed by the user
	remindDone = "done"
)

type remindScreen interface {
	// keep shows or, with an id, changes a kept notice; popup also shows it
	// as a banner.
	keep(owner string, id uint32, n note, popup bool) (uint32, error)
	closeNotice(id uint32)
}

type reminder struct {
	mu    sync.Mutex
	sleep *sleepMgr
	out   remindScreen // nil while there is no session
	names map[string]string
	id    uint32   // the notice now shown
	shown string   // what is in it
	pkgs  []string // and which apps it is about
	tried string   // what the last call wanted to show, answered or not
	popup bool     // there is news that no banner has told yet

	failed map[string]string // apps the button did not wake, and why
}

func newReminder(m *sleepMgr) *reminder { return &reminder{sleep: m} }

func (r *reminder) on() bool {
	r.sleep.mu.Lock()
	defer r.sleep.mu.Unlock()
	return !r.sleep.store.RemindOff
}

func (r *reminder) setOn(on bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sleep.setReminders(on)
	r.show(false)
	return on
}

// update runs once a minute. using is whether somebody is looking at the phone.
func (r *reminder) update(now int64, using bool, names map[string]string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.names = names
	if using && r.sleep.remindDue(now) {
		r.popup = true
	}
	r.show(using)
}

// refresh brings the notice in line after an app was woken.
func (r *reminder) refresh() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.show(false)
}

// setScreen starts a session: what an earlier one showed is cleared by then.
// there is what of ours the home screen still had: a call it answered too late
// has come through, and the user has seen the banner.
func (r *reminder) setScreen(s remindScreen, there []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, text := range there {
		if text == r.tried {
			r.popup = false
		}
	}
	r.out = s
	r.forget()
	r.show(false)
}

// dropScreen ends a session; a newer one that has taken over stays. The notice
// can still be on the screen after a failed call, so its number is kept: the
// user may close it.
func (r *reminder) dropScreen(s remindScreen) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.out == s {
		r.out = nil
	}
}

// dismissed is told of every notice that was closed.
func (r *reminder) dismissed(id uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != 0 && id == r.id {
		r.closed()
	}
}

// stop takes the notice away, as nobody keeps it right any more. It comes
// back, without a banner, when the service starts again.
func (r *reminder) stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.withdraw()
	r.out = nil
}

func (r *reminder) withdraw() {
	if r.id != 0 && r.out != nil {
		r.out.closeNotice(r.id)
	}
	r.forget()
}

func (r *reminder) forget() { r.id, r.shown, r.pkgs = 0, "", nil }

// closed: the user closed the notice, so its apps are told.
func (r *reminder) closed() {
	r.sleep.remindersDone(r.pkgs)
	for _, p := range r.pkgs {
		delete(r.failed, p)
	}
	r.forget()
}

// wakeFailed is told when the button of the notice did not wake its app.
func (r *reminder) wakeFailed(pkg, why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed() // by the tap on the button, whose signal may still come
	if !r.sleep.remindAgain(pkg) {
		return
	}
	if r.failed == nil {
		r.failed = map[string]string{}
	}
	r.failed[pkg], r.popup = why, true
	r.show(true)
}

// show brings the notice in line with the apps asleep now; r.mu is held. News
// gets its banner when somebody is using the phone.
func (r *reminder) show(using bool) {
	if r.out == nil || r.names == nil {
		return
	}
	for again := true; again; {
		again = false
		open := r.sleep.reminders()
		if len(open) == 0 {
			r.withdraw()
			r.popup, r.failed = false, nil
			return
		}
		n := r.note(open)
		text, popup := n.title+"\n"+n.body, r.popup && using
		if text == r.shown && !popup {
			return
		}
		r.tried = text
		id, err := r.out.keep(remindOwner, r.id, n, popup)
		if err != nil {
			return // the session side starts over
		}
		if r.id != 0 && id != r.id {
			// the notice we meant to change was closed just now
			r.out.closeNotice(id)
			r.closed()
			again = true
			continue
		}
		r.id, r.shown, r.pkgs = id, text, nil
		for _, e := range open {
			r.pkgs = append(r.pkgs, e.Pkg)
		}
		if popup {
			r.popup = false
		}
	}
}

func (r *reminder) note(open []sleepInfo) note {
	n := note{icon: "icon-m-android", open: openPage("sleeping")}
	names := make([]string, len(open))
	for i, e := range open {
		if names[i] = r.names[e.Pkg]; names[i] == "" {
			names[i] = e.Pkg
		}
	}
	if len(open) > 1 {
		n.title = fmt.Sprintf("%d apps are asleep and show no notifications", len(open))
		n.body = someNames(names) + ". Tap to see them."
		return n
	}
	n.title = names[0] + " is asleep and shows no notifications"
	n.body = "It stays like this until you open or wake it."
	if t, err := time.Parse(time.RFC3339, open[0].Since); err == nil {
		n.body = "Since " + localTime(t.Unix()).Format("2 Jan, 15:04") + ", until you open or wake it."
	}
	if why := r.failed[open[0].Pkg]; why != "" {
		n.title, n.body = names[0]+" is still asleep", why+". Tap to see your sleeping apps."
	}
	n.actions = []noteAction{{"Wake it", remoteAction(svcName, svcPath, "WakeReminded", "a:"+open[0].Pkg)}}
	return n
}

func someNames(names []string) string {
	if len(names) <= remindNames {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:remindNames], ", "), len(names)-remindNames)
}

// ---------- what is kept with the sleeping apps ----------

// remindDue marks the apps that have been asleep for a day and tells whether
// there are new ones. An app Android keeps starting is not really asleep.
func (m *sleepMgr) remindDue(now int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store.RemindOff {
		return false
	}
	found := false
	for _, e := range m.store.Asleep {
		t, err := time.Parse(time.RFC3339, e.Since)
		if err == nil && e.Remind == "" && !e.GaveUp && now-t.Unix() >= remindAfter {
			e.Remind, found = remindOpen, true
		}
	}
	if found {
		m.saveLocked()
	}
	return found
}

// reminders lists the apps the notice is about, sorted.
func (m *sleepMgr) reminders() []sleepInfo {
	var out []sleepInfo
	for _, e := range m.list() {
		if e.Remind == remindOpen && !e.GaveUp {
			out = append(out, e)
		}
	}
	return out
}

func (m *sleepMgr) remindersDone(pkgs []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range pkgs {
		if e := m.store.Asleep[p]; e != nil && e.Remind == remindOpen {
			e.Remind = remindDone
		}
	}
	m.saveLocked()
}

// remindAgain opens the reminder of an app once more, if it is still asleep.
func (m *sleepMgr) remindAgain(pkg string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.store.Asleep[pkg]
	if e == nil || e.GaveUp {
		return false
	}
	e.Remind = remindOpen
	m.saveLocked()
	return true
}

func (m *sleepMgr) setReminders(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store.RemindOff == !on {
		return
	}
	m.store.RemindOff = !on
	if !on {
		for _, e := range m.store.Asleep {
			if e.Remind == remindOpen {
				e.Remind = remindDone
			}
		}
	}
	m.saveLocked()
}
