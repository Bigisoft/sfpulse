package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/godbus/dbus/v5"
)

const (
	trueSender  = ":1.5"
	otherSender = ":1.99"
)

func ownerSignal(sender, name, before, now string) *dbus.Signal {
	return &dbus.Signal{Sender: sender, Path: "/org/freedesktop/DBus", Name: busItself + ".NameOwnerChanged",
		Body: []interface{}{name, before, now}}
}

func TestOwners(t *testing.T) {
	o := owners{"org.a": trueSender, "org.b": ""}
	from := func(sender string) *dbus.Signal { return &dbus.Signal{Sender: sender} }
	if !o.sent(from(trueSender), "org.a") {
		t.Error("the owner is not believed")
	}
	for _, s := range []string{otherSender, "", "org.a", busItself} {
		if o.sent(from(s), "org.a") {
			t.Errorf("%q speaks for org.a", s)
		}
	}
	if o.sent(from(""), "org.b") || o.sent(from(""), "org.c") {
		t.Error("nobody speaks for a name without an owner")
	}
	for _, s := range []string{otherSender, trueSender, ""} {
		if _, _, ok := o.changed(ownerSignal(s, "org.a", trueSender, otherSender)); ok || o["org.a"] != trueSender {
			t.Errorf("%q made up a new owner", s)
		}
	}
	if _, _, ok := o.changed(ownerSignal(busItself, "org.c", "", otherSender)); ok || len(o) != 2 {
		t.Error("a name nobody follows")
	}
	if _, _, ok := o.changed(&dbus.Signal{Sender: busItself, Name: busItself + ".NameOwnerChanged"}); ok {
		t.Error("an empty signal")
	}
	name, now, ok := o.changed(ownerSignal(busItself, "org.a", trueSender, ":1.7"))
	if !ok || name != "org.a" || now != ":1.7" || o.sent(from(trueSender), "org.a") || !o.sent(from(":1.7"), "org.a") {
		t.Error("the new owner is not followed")
	}
	if o.changed(ownerSignal(busItself, "org.a", ":1.7", "")); o.sent(from(":1.7"), "org.a") {
		t.Error("the last owner still speaks")
	}
}

// Each signal comes first from others, which must change nothing, and then
// from its true source.
func TestBtSignalSenders(t *testing.T) {
	b := newBtTest(t)
	o := owners{bluezName: trueSender, mceName: ":1.6"}
	looks, asked, calling := 0, 0, false
	src := btSource{
		calling:  func() bool { asked++; return calling },
		snapshot: func() { looks++ },
		unpaired: func(dbus.ObjectPath) bool { asked++; return true },
	}
	state := func() string {
		connected := b.devs[padPath] != nil && b.devs[padPath].connected
		return fmt.Sprint(toJSON(b.reply()), b.u.keeps(), b.call.Load(), len(b.devs), connected, len(b.st.Devices), looks, asked, o)
	}
	send := func(sender, path, name string, body ...interface{}) {
		t.Helper()
		before := state()
		for _, other := range []string{otherSender, "", busItself, bluezName, mceName, trueSender, ":1.6"} {
			if other != sender {
				btSignal(b.btTracker, o, &dbus.Signal{Sender: other, Path: dbus.ObjectPath(path), Name: name, Body: body}, src)
			}
		}
		if after := state(); after != before {
			t.Errorf("%s from somebody else:\n%s\n%s", name, before, after)
		}
		btSignal(b.btTracker, o, &dbus.Signal{Sender: sender, Path: dbus.ObjectPath(path), Name: name, Body: body}, src)
		if after := state(); after == before {
			t.Errorf("%s from its source changes nothing", name)
		}
	}
	type props = map[string]dbus.Variant
	objects := "org.freedesktop.DBus.ObjectManager."
	changed := "org.freedesktop.DBus.Properties.PropertiesChanged"
	send(trueSender, "/", objects+"InterfacesAdded", dbus.ObjectPath(padPath), map[string]props{bluezDevice: {
		"Address": v(padAddr), "Alias": v("Pad"), "Paired": v(true), "Connected": v(false)}})
	send(trueSender, padPath, changed, bluezDevice, props{"Connected": v(true)}, []string{})
	send(trueSender, "/", objects+"InterfacesAdded", dbus.ObjectPath(padPath), map[string]props{bluezLevel: {"Percentage": v(byte(90))}})
	send(trueSender, padPath, changed, bluezLevel, props{"Percentage": v(byte(10))}, []string{})
	if b.u.keeps() == "" {
		t.Error("no low battery notice")
	}
	send(":1.6", "/com/nokia/mce/signal", mceSignal+".sig_call_state_ind", "ringing", "normal")
	send(":1.6", "/com/nokia/mce/signal", mceSignal+".sig_call_state_ind", "none", "normal")
	send(trueSender, "/", objects+"InterfacesRemoved", dbus.ObjectPath(padPath), []string{bluezLevel})
	send(trueSender, "/", objects+"InterfacesRemoved", dbus.ObjectPath(padPath), []string{bluezDevice})

	// a new BlueZ is read anew, a new mce is asked about calls
	send(busItself, "/", busItself+".NameOwnerChanged", bluezName, trueSender, ":1.7")
	if looks != 1 {
		t.Errorf("%d looks", looks)
	}
	calling = true
	send(busItself, "/", busItself+".NameOwnerChanged", mceName, ":1.6", ":1.8")
	if !b.call.Load() {
		t.Error("the call the new mce knows of is missed")
	}
	send(busItself, "/", busItself+".NameOwnerChanged", mceName, ":1.8", "")
	if b.call.Load() {
		t.Error("a call without mce")
	}
}

func TestScreenSignal(t *testing.T) {
	o := owners{mceName: trueSender}
	asked := 0
	ask := func() (string, bool) { asked++; return "off", true }
	display := func(sender string, body ...interface{}) (string, bool) {
		return screenSignal(o, &dbus.Signal{Sender: sender, Path: "/com/nokia/mce/signal",
			Name: mceSignal + ".display_status_ind", Body: body}, ask)
	}
	for _, s := range []string{otherSender, "", busItself, mceName} {
		if st, ok := display(s, "off"); ok {
			t.Errorf("%q switches the screen to %q", s, st)
		}
		if _, ok := screenSignal(o, ownerSignal(s, mceName, trueSender, otherSender), ask); ok && s != busItself {
			t.Errorf("%q names a new mce", s)
		}
		o[mceName] = trueSender
	}
	asked = 0
	for _, want := range []string{"off", "on", "dimmed"} {
		if st, ok := display(trueSender, want); !ok || st != want {
			t.Errorf("%q %v, want %q", st, ok, want)
		}
	}
	if _, ok := display(trueSender); ok {
		t.Error("no state in it")
	}
	if asked != 0 {
		t.Error("asked for nothing")
	}
	if _, ok := screenSignal(o, ownerSignal(busItself, mceName, trueSender, ""), ask); ok || asked != 0 {
		t.Error("without mce the state stays as it was")
	}
	if st, ok := screenSignal(o, ownerSignal(busItself, mceName, "", ":1.7"), ask); !ok || st != "off" || asked != 1 {
		t.Error("the new mce is not asked")
	}
	if _, ok := display(trueSender, "on"); ok {
		t.Error("the old mce still counts")
	}
}

func TestUnitSignal(t *testing.T) {
	const unit = "/org/freedesktop/systemd1/unit/x"
	o := owners{systemdName: trueSender}
	news := func(sender string, path dbus.ObjectPath) bool {
		n, _ := unitSignal(o, &dbus.Signal{Sender: sender, Path: path,
			Name: "org.freedesktop.DBus.Properties.PropertiesChanged"}, unit)
		return n
	}
	for _, s := range []string{otherSender, "", busItself, systemdName} {
		if news(s, unit) {
			t.Errorf("news from %q", s)
		}
	}
	if !news(trueSender, unit) || news(trueSender, unit+"y") {
		t.Error("the unit's own news, and only those")
	}
	if n, r := unitSignal(o, ownerSignal(otherSender, systemdName, trueSender, otherSender), unit); n || r {
		t.Error("a made up systemd")
	}
	if n, r := unitSignal(o, ownerSignal(busItself, systemdName, trueSender, ""), unit); n || r {
		t.Error("nobody to ask")
	}
	if n, r := unitSignal(o, ownerSignal(busItself, systemdName, "", ":1.7"), unit); !n || !r {
		t.Error("the new systemd is not asked")
	}
}

func TestNoticeSignal(t *testing.T) {
	o := owners{notifyName: trueSender}
	closed := func(sender string) (uint32, bool) {
		id, ok, _ := noticeSignal(o, &dbus.Signal{Sender: sender, Path: notifyPath,
			Name: notifyName + ".NotificationClosed", Body: []interface{}{uint32(7), uint32(2)}})
		return id, ok
	}
	for _, s := range []string{otherSender, "", busItself, notifyName} {
		if _, ok := closed(s); ok {
			t.Errorf("%q closes a notice", s)
		}
	}
	if id, ok := closed(trueSender); !ok || id != 7 {
		t.Error("closed by the user")
	}
	if _, _, r := noticeSignal(o, ownerSignal(otherSender, notifyName, trueSender, "")); r {
		t.Error("a made up end of the home screen")
	}
	if _, _, r := noticeSignal(o, ownerSignal(busItself, notifyName, trueSender, ":1.7")); !r {
		t.Error("the new home screen is missed")
	}
}

func TestSubscribed(t *testing.T) {
	if subscribed(nil) != nil || subscribed(dbus.Error{Name: systemdName + ".AlreadySubscribed"}) != nil {
		t.Error("subscribed is subscribed")
	}
	if subscribed(dbus.Error{Name: systemdName + ".Other"}) == nil || subscribed(errors.New("x")) == nil {
		t.Error("a failure is left out")
	}
}
