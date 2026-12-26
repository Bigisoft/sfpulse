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
	id    uint32 // the notice now shown
	shown string // and what is in it
	popup bool   // an app came due that no banner has told yet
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
	r.show()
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
	r.show()
}

// refresh brings the notice in line after an app was woken.
func (r *reminder) refresh() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.show()
}

// setScreen starts a session: what an earlier one showed is cleared by then.
func (r *reminder) setScreen(s remindScreen) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.out, r.id, r.shown = s, 0, ""
	r.show()
}

// dropScreen ends a session; a newer one that has taken over stays.
func (r *reminder) dropScreen(s remindScreen) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.out == s {
		r.out, r.id, r.shown = nil, 0, ""
	}
}

// dismissed is told of every notice that was closed.
func (r *reminder) dismissed(id uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id != 0 && id == r.id {
		r.id, r.shown, r.popup = 0, "", false
		r.sleep.remindersDone()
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
	r.id, r.shown = 0, ""
}

// show brings the notice in line with the apps asleep now; r.mu is held.
func (r *reminder) show() {
	if r.out == nil || r.names == nil {
		return
	}
	open := r.sleep.reminders()
	if len(open) == 0 {
		r.withdraw()
		r.popup = false
		return
	}
	n := r.note(open)
	if text := n.title + "\n" + n.body; text != r.shown || r.popup {
		id, err := r.out.keep(remindOwner, r.id, n, r.popup)
		if err != nil {
			return // the session side starts over
		}
		r.id, r.shown, r.popup = id, text, false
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

func (m *sleepMgr) remindersDone() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closeReminders()
	m.saveLocked()
}

func (m *sleepMgr) closeReminders() {
	for _, e := range m.store.Asleep {
		if e.Remind == remindOpen {
			e.Remind = remindDone
		}
	}
}

func (m *sleepMgr) setReminders(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store.RemindOff == !on {
		return
	}
	m.store.RemindOff = !on
	if !on {
		m.closeReminders()
	}
	m.saveLocked()
}
