package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/godbus/dbus/v5"
)

// Shows the notices in the user's session. The service already has
// a connection to the session bus for the Pulse app, and the home screen
// takes notifications from it like from any app, so no second program has to
// run as the user.

const (
	notifyName  = "org.freedesktop.Notifications"
	notifyPath  = "/org/freedesktop/Notifications"
	notifyOwner = "sfpulse-bluetooth" // marks the Bluetooth notices, to find them again
	noteOwner   = "sfpulse-notes"     // and the ones that stay as they are (notes.go)
	noteKeyHint = "x-sfpulse-note"
	btIcon      = "icon-m-bluetooth"
)

const (
	bannerLife  = 15 * time.Second // longer than a banner is on the screen
	noticeRetry = 10 * time.Second // first wait after a failed call, doubled each time
	noticeRest  = 10 * time.Minute // and the longest
)

type sessionNotices struct {
	c      *dbus.Conn
	failed chan struct{} // tells serveNotices that a notice did not get through
}

func newSessionNotices(c *dbus.Conn) *sessionNotices {
	return &sessionNotices{c: c, failed: make(chan struct{}, 1)}
}

func (s *sessionNotices) call(method string, args ...interface{}) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.c.Object(notifyName, notifyPath).CallWithContext(ctx, notifyName+"."+method, 0, args...)
}

func (s *sessionNotices) notify(id uint32, summary, body string, hints map[string]dbus.Variant) (uint32, error) {
	return s.send(notifyOwner, btIcon, id, summary, body, []string{}, hints)
}

func (s *sessionNotices) send(owner, icon string, id uint32, summary, body string, actions []string, hints map[string]dbus.Variant) (uint32, error) {
	hints["x-nemo-owner"] = dbus.MakeVariant(owner)
	hints["urgency"] = dbus.MakeVariant(byte(1))
	var got uint32
	err := s.call("Notify", "Pulse", id, icon, summary, body, actions, hints, int32(-1)).Store(&got)
	if err != nil {
		select {
		case s.failed <- struct{}{}:
		default:
		}
	}
	return got, err
}

// post shows a note. A tap on it, or on one of its buttons, is a D-Bus call
// the home screen makes.
func (s *sessionNotices) post(n note) error {
	actions, hints := n.wire()
	hints[noteKeyHint] = dbus.MakeVariant(n.key)
	_, err := s.send(noteOwner, n.icon, 0, n.title, n.body, actions, hints)
	return err
}

func (s *sessionNotices) listed(key string) (bool, error) {
	var list []listedNotice
	if err := s.call("GetNotifications", noteOwner).Store(&list); err != nil {
		select {
		case s.failed <- struct{}{}:
		default:
		}
		return false, err
	}
	for _, l := range list {
		if k, _ := l.Hints[noteKeyHint].Value().(string); k == key {
			return true, nil
		}
	}
	return false, nil
}

// keep shows or changes the notice of the reminder, which is taken back when
// it is no longer true.
func (s *sessionNotices) keep(owner string, id uint32, n note, popup bool) (uint32, error) {
	actions, hints := n.wire()
	if !popup {
		quiet(hints)
	}
	return s.send(owner, n.icon, id, n.title, n.body, actions, hints)
}

// quiet leaves the previews empty: only the entry in the events view changes.
func quiet(hints map[string]dbus.Variant) {
	hints["x-nemo-preview-summary"] = dbus.MakeVariant("")
	hints["x-nemo-preview-body"] = dbus.MakeVariant("")
}

func (n note) wire() (actions []string, hints map[string]dbus.Variant) {
	actions, hints = []string{}, map[string]dbus.Variant{}
	add := func(name, label, remote string) {
		actions = append(actions, name, label)
		hints["x-nemo-remote-action-"+name] = dbus.MakeVariant(remote)
	}
	if n.open != "" {
		add("default", "", n.open)
	}
	for i, a := range n.actions {
		add(fmt.Sprintf("action%d", i+1), a.label, a.remote)
	}
	return
}

// banner has no summary and body of its own, only a preview, and is
// transient: the events view never lists it. The home screen only forgets a
// banner that was on the screen, so one that came while the phone was locked
// is closed here.
func (s *sessionNotices) banner(text string) error {
	id, err := s.notify(0, "", "", map[string]dbus.Variant{
		"transient":              dbus.MakeVariant(true),
		"x-nemo-preview-summary": dbus.MakeVariant(text),
		"x-nemo-preview-body":    dbus.MakeVariant(""),
	})
	if err == nil {
		time.AfterFunc(bannerLife, func() { _ = s.call("CloseNotification", id).Err })
	}
	return err
}

func (s *sessionNotices) notice(id uint32, summary, body string, popup bool) (uint32, error) {
	hints := map[string]dbus.Variant{}
	if !popup {
		quiet(hints)
	}
	return s.notify(id, summary, body, hints)
}

func (s *sessionNotices) closeNotice(id uint32) {
	if err := s.call("CloseNotification", id).Err; err != nil {
		log.Printf("bluetooth: closing a notice: %v", err)
	}
}

// listedNotice is one entry of the home screen's GetNotifications.
type listedNotice struct {
	App     string
	ID      uint32
	Icon    string
	Summary string
	Body    string
	Actions []string
	Hints   map[string]dbus.Variant
	Timeout int32
}

// clear takes away what an earlier run left behind, after a crash for example.
// It returns what the reminder had there.
func (s *sessionNotices) clear() (reminders []string, err error) {
	for _, owner := range []string{notifyOwner, remindOwner} {
		var list []listedNotice
		if err := s.call("GetNotifications", owner).Store(&list); err != nil {
			return nil, err
		}
		if owner == remindOwner {
			for _, n := range list {
				reminders = append(reminders, n.Summary+"\n"+n.Body)
			}
		}
		for _, id := range ownNotices(list, owner) {
			s.closeNotice(id)
		}
	}
	return reminders, nil
}

func ownNotices(list []listedNotice, owner string) []uint32 {
	var ids []uint32
	for _, n := range list {
		if o, _ := n.Hints["x-nemo-owner"].Value().(string); o == owner {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

// serveNotices gives the tracker, the notes and the reminder a way to the user for as long as this
// session bus connection lives and the home screen runs. When a call fails,
// also by a home screen too busy to answer, nobody knows what the user sees:
// then our notices are cleared and shown anew a little later.
func serveNotices(c *dbus.Conn, t *btTracker, notes *noteBox, remind *reminder) {
	s := newSessionNotices(c)
	drop := func() {
		t.dropNotifier(s)
		notes.dropPoster(s)
		remind.dropScreen(s)
	}
	defer drop()
	defer func() {
		if r := recover(); r != nil {
			log.Printf("bluetooth: notices: panic: %v", r)
		}
	}()
	ch := make(chan *dbus.Signal, 32)
	c.Signal(ch)
	defer c.RemoveSignal(ch)
	o := owners{}
	err := o.watch(c, notifyName)
	if err == nil {
		err = c.AddMatchSignal(dbus.WithMatchSender(notifyName), dbus.WithMatchInterface(notifyName),
			dbus.WithMatchMember("NotificationClosed"))
	}
	if err != nil {
		log.Printf("bluetooth: notices: %v (joining the session bus again)", err)
		c.Close()
		return
	}
	wait := noticeRetry
	var failedAt time.Time
	var retry <-chan time.Time // set only after a failure
	settle := func() {         // a failure of the same outage counts once
		select {
		case <-s.failed:
		default:
		}
	}
	again := func() {
		drop()
		settle()
		if time.Since(failedAt) > 2*noticeRest { // it has worked in between
			wait = noticeRetry
		}
		failedAt = time.Now()
		retry = time.After(wait)
		if wait *= 2; wait > noticeRest {
			wait = noticeRest
		}
	}
	up := func() {
		retry = nil
		drop() // nothing may be shown between clearing and starting anew
		var there bool
		if err := c.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, notifyName).Store(&there); err != nil || !there {
			return // its name coming up is a signal
		}
		left, err := s.clear()
		if err != nil {
			log.Printf("bluetooth: the home screen does not answer: %v (trying again)", err)
			again()
			return
		}
		settle()
		t.setNotifier(s)
		notes.setPoster(s)
		remind.setScreen(s, left)
	}
	up()
	for {
		select {
		case <-c.Context().Done():
			return
		case <-s.failed:
			again()
		case <-retry:
			up()
		case sig := <-ch:
			if sig == nil {
				continue
			}
			id, closed, restarted := noticeSignal(o, sig)
			if closed {
				t.dismissed(id)
				remind.dismissed(id)
			}
			if restarted {
				wait = noticeRetry
				up()
			}
		}
	}
}

// noticeSignal reads a signal of the home screen itself (owners.go): a notice
// that is closed, or that another home screen, or none, is there now.
func noticeSignal(o owners, sig *dbus.Signal) (id uint32, closed, restarted bool) {
	if _, _, ok := o.changed(sig); ok {
		return 0, false, true
	}
	var reason uint32
	if !o.sent(sig, notifyName) || sig.Name != notifyName+".NotificationClosed" ||
		dbus.Store(sig.Body, &id, &reason) != nil {
		return 0, false, false
	}
	return id, true, false
}
