package main

import (
	"context"
	"log"
	"time"

	"github.com/godbus/dbus/v5"
)

// Shows the Bluetooth notices in the user's session. The service already has
// a connection to the session bus for the Pulse app, and the home screen
// takes notifications from it like from any app, so no second program has to
// run as the user.

const (
	notifyName  = "org.freedesktop.Notifications"
	notifyPath  = "/org/freedesktop/Notifications"
	notifyOwner = "sfpulse-bluetooth" // marks our notices, to find them again
	btIcon      = "icon-m-bluetooth"
)

type sessionNotices struct{ c *dbus.Conn }

func (s sessionNotices) call(method string, args ...interface{}) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.c.Object(notifyName, notifyPath).CallWithContext(ctx, notifyName+"."+method, 0, args...)
}

func (s sessionNotices) notify(id uint32, summary, body string, hints map[string]dbus.Variant) (uint32, error) {
	hints["x-nemo-owner"] = dbus.MakeVariant(notifyOwner)
	hints["urgency"] = dbus.MakeVariant(byte(1))
	var got uint32
	err := s.call("Notify", "Pulse", id, btIcon, summary, body, []string{}, hints, int32(-1)).Store(&got)
	return got, err
}

// banner has no summary and body of its own, only a preview, and is
// transient: the events view never lists it.
func (s sessionNotices) banner(text string) error {
	_, err := s.notify(0, "", "", map[string]dbus.Variant{
		"transient":              dbus.MakeVariant(true),
		"x-nemo-preview-summary": dbus.MakeVariant(text),
		"x-nemo-preview-body":    dbus.MakeVariant(""),
	})
	return err
}

func (s sessionNotices) notice(id uint32, summary, body string, popup bool) (uint32, error) {
	hints := map[string]dbus.Variant{}
	if !popup { // empty previews: only the entry in the events view changes
		hints["x-nemo-preview-summary"] = dbus.MakeVariant("")
		hints["x-nemo-preview-body"] = dbus.MakeVariant("")
	}
	return s.notify(id, summary, body, hints)
}

func (s sessionNotices) closeNotice(id uint32) {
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
func (s sessionNotices) clear() error {
	var list []listedNotice
	if err := s.call("GetNotifications", notifyOwner).Store(&list); err != nil {
		return err
	}
	for _, id := range ownNotices(list) {
		s.closeNotice(id)
	}
	return nil
}

func ownNotices(list []listedNotice) []uint32 {
	var ids []uint32
	for _, n := range list {
		if o, _ := n.Hints["x-nemo-owner"].Value().(string); o == notifyOwner {
			ids = append(ids, n.ID)
		}
	}
	return ids
}

// serveNotices gives the tracker a way to the user for as long as this
// session bus connection lives and the home screen runs.
func serveNotices(c *dbus.Conn, t *btTracker) {
	s := sessionNotices{c}
	ch := make(chan *dbus.Signal, 32)
	c.Signal(ch)
	defer c.RemoveSignal(ch)
	for _, m := range [][]dbus.MatchOption{
		{dbus.WithMatchInterface(notifyName), dbus.WithMatchMember("NotificationClosed")},
		{dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, notifyName)},
	} {
		if err := c.AddMatchSignal(m...); err != nil {
			log.Printf("bluetooth: notices: %v", err)
			return
		}
	}
	up := func() {
		if err := s.clear(); err != nil {
			t.setNotifier(nil) // the home screen is not there yet; its name coming up is a signal
			return
		}
		t.setNotifier(s)
	}
	up()
	for {
		select {
		case <-c.Context().Done():
			t.setNotifier(nil)
			return
		case sig := <-ch:
			if sig == nil {
				continue
			}
			switch sig.Name {
			case notifyName + ".NotificationClosed":
				var id, reason uint32
				if dbus.Store(sig.Body, &id, &reason) == nil {
					t.dismissed(id)
				}
			case "org.freedesktop.DBus.NameOwnerChanged":
				var name, before, now string
				if dbus.Store(sig.Body, &name, &before, &now) != nil || name != notifyName {
					continue
				}
				if now == "" {
					t.setNotifier(nil)
				} else {
					up()
				}
			}
		}
	}
}
