package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"time"

	"github.com/godbus/dbus/v5"
)

// Feeds btTracker from the system bus: which devices BlueZ knows, which are
// connected, and the level in their org.bluez.Battery1, whoever provides it
// (BlueZ itself for low energy devices, a battery provider for headsets).
// Only signals are followed; nothing is asked again and no device is spoken
// to. mce tells about calls. Only signals of BlueZ and mce themselves count
// (owners.go).

const (
	bluezName   = "org.bluez"
	bluezDevice = "org.bluez.Device1"
	bluezLevel  = "org.bluez.Battery1"
	mceName     = "com.nokia.mce"
	mceSignal   = "com.nokia.mce.signal"
)

// watchBluetooth never returns; the bus connection is its own, so that a
// slow notice cannot hold up the other signals of the service.
func watchBluetooth(t *btTracker) {
	last := ""
	for {
		err := followBluetooth(t)
		if msg := fmt.Sprint(err); msg != last {
			log.Printf("bluetooth: %s (trying again)", msg)
			last = msg
		}
		time.Sleep(30 * time.Second)
	}
}

func followBluetooth(t *btTracker) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	// in order: "connected" and the level after it must not change places
	c, err := dbus.ConnectSystemBus(dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		return err
	}
	defer c.Close()
	ch := make(chan *dbus.Signal, 32)
	c.Signal(ch)
	o := owners{}
	for _, name := range []string{bluezName, mceName} {
		if err := o.watch(c, name); err != nil {
			return err
		}
	}
	props := "org.freedesktop.DBus.Properties"
	objects := "org.freedesktop.DBus.ObjectManager"
	for _, m := range [][]dbus.MatchOption{
		{dbus.WithMatchSender(bluezName), dbus.WithMatchInterface(objects)},
		{dbus.WithMatchSender(bluezName), dbus.WithMatchInterface(props), dbus.WithMatchArg(0, bluezDevice)},
		{dbus.WithMatchSender(bluezName), dbus.WithMatchInterface(props), dbus.WithMatchArg(0, bluezLevel)},
		{dbus.WithMatchSender(mceName), dbus.WithMatchInterface(mceSignal), dbus.WithMatchMember("sig_call_state_ind")},
	} {
		if err := c.AddMatchSignal(m...); err != nil {
			return err
		}
	}
	// after the matches: what changes from here on arrives as a signal
	from := btSource{
		calling:  func() bool { return btCalling(c) },
		snapshot: func() { btSnapshot(c, t) },
		unpaired: func(dev dbus.ObjectPath) bool { return btUnpaired(c, dev) },
	}
	t.setCall(from.calling())
	from.snapshot()
	for {
		select {
		case <-c.Context().Done():
			t.snapshot(nil, nil) // nothing is known any more
			return fmt.Errorf("the system bus closed the connection")
		case sig := <-ch:
			if sig != nil {
				btSignal(t, o, sig, from)
			}
		}
	}
}

// btSource asks mce and BlueZ themselves.
type btSource struct {
	calling  func() bool
	snapshot func()
	unpaired func(dbus.ObjectPath) bool
}

// btCalling: without an answer no call is assumed.
func btCalling(c *dbus.Conn) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var state, kind string
	if err := c.Object(mceName, "/com/nokia/mce/request").
		CallWithContext(ctx, "com.nokia.mce.request.get_call_state", 0).Store(&state, &kind); err != nil {
		log.Printf("bluetooth: call state: %v (assuming no call)", err)
		return false
	}
	return state != "none"
}

// btSnapshot reads all devices at once; BlueZ not running means none.
func btSnapshot(c *dbus.Conn, t *btTracker) {
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := c.Object(bluezName, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects",
		dbus.FlagNoAutoStart).Store(&objs); err != nil {
		objs = nil
	}
	devs, levels := map[string]btFacts{}, map[string]btLevel{}
	for path, ifaces := range objs {
		if p, ok := ifaces[bluezDevice]; ok {
			devs[string(path)] = deviceFacts(p)
		}
		if l, ok := batteryLevel(ifaces[bluezLevel]); ok {
			levels[string(path)] = l
		}
	}
	t.snapshot(devs, levels)
}

// btSignal takes in one signal, from whomever it is.
func btSignal(t *btTracker, o owners, sig *dbus.Signal, from btSource) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("bluetooth: %s: panic: %v", sig.Name, r)
		}
	}()
	if name, now, ok := o.changed(sig); ok {
		switch name {
		case bluezName:
			from.snapshot()
		case mceName:
			t.setCall(now != "" && from.calling())
		}
		return
	}
	switch {
	case o.sent(sig, bluezName):
		btObjectSignal(t, sig, from.unpaired)
	case o.sent(sig, mceName) && sig.Name == mceSignal+".sig_call_state_ind":
		var state, kind string
		if dbus.Store(sig.Body, &state, &kind) == nil {
			t.setCall(state != "none")
		}
	}
}

// btUnpaired tells whether a device BlueZ just took away was removed by the
// user. When BlueZ stops or loses its adapter all devices go too, but then
// the adapter is gone with them, or both are back already.
func btUnpaired(c *dbus.Conn, dev dbus.ObjectPath) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	address := func(path dbus.ObjectPath, iface string) error {
		return c.Object(bluezName, path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get",
			dbus.FlagNoAutoStart, iface, "Address").Err
	}
	var refused dbus.Error // an answer, not a time-out
	return errors.As(address(dev, bluezDevice), &refused) &&
		address(dbus.ObjectPath(path.Dir(string(dev))), "org.bluez.Adapter1") == nil
}

// btObjectSignal takes in the signals of BlueZ's objects, once it is known that
// they are from BlueZ; unpaired is asked
// about a device that is gone and of which something is remembered.
func btObjectSignal(t *btTracker, sig *dbus.Signal, unpaired func(dbus.ObjectPath) bool) {
	switch sig.Name {
	case "org.freedesktop.DBus.ObjectManager.InterfacesAdded":
		var path dbus.ObjectPath
		var ifaces map[string]map[string]dbus.Variant
		if dbus.Store(sig.Body, &path, &ifaces) != nil {
			return
		}
		if p, ok := ifaces[bluezDevice]; ok {
			t.device(string(path), deviceFacts(p))
		}
		if l, ok := batteryLevel(ifaces[bluezLevel]); ok {
			t.setLevel(string(path), l)
		}
	case "org.freedesktop.DBus.ObjectManager.InterfacesRemoved":
		var path dbus.ObjectPath
		var ifaces []string
		if dbus.Store(sig.Body, &path, &ifaces) != nil {
			return
		}
		for _, i := range ifaces {
			switch i {
			case bluezDevice:
				t.remove(string(path), t.remembers(string(path)) && unpaired(path))
			case bluezLevel:
				t.setLevel(string(path), btLevel{})
			}
		}
	case "org.freedesktop.DBus.Properties.PropertiesChanged":
		var iface string
		var changed map[string]dbus.Variant
		var gone []string
		if dbus.Store(sig.Body, &iface, &changed, &gone) != nil {
			return
		}
		switch iface {
		case bluezDevice:
			f := deviceFacts(changed)
			if f != (btFacts{}) { // most are signal strength during a search
				t.device(string(sig.Path), f)
			}
		case bluezLevel:
			if l, ok := batteryLevel(changed); ok {
				t.setLevel(string(sig.Path), l)
			}
		}
	}
}

func deviceFacts(p map[string]dbus.Variant) btFacts {
	var f btFacts
	text := func(key string) *string {
		if s, ok := p[key].Value().(string); ok {
			return &s
		}
		return nil
	}
	flag := func(key string) *bool {
		if b, ok := p[key].Value().(bool); ok {
			return &b
		}
		return nil
	}
	f.addr, f.name = text("Address"), text("Alias")
	f.paired, f.connected = flag("Paired"), flag("Connected")
	return f
}

func batteryLevel(p map[string]dbus.Variant) (btLevel, bool) {
	b, ok := p["Percentage"].Value().(byte)
	if !ok {
		return btLevel{}, false
	}
	return btLevel{Level: pct(int(b))}, true
}
