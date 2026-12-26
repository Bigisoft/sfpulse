package main

import (
	"context"
	"log"
	"path"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Test builds before this one connected to a second, low energy side of a
// device for a moment and noted it in btFile meanwhile. When such a build was
// killed just then, the link may still be there: it is ended once. This file is
// only for the update from those builds and never goes into a release.

type oldObjects = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

type oldBlue interface {
	objects() (oldObjects, error)
	call(path dbus.ObjectPath, method string, args ...interface{}) error
}

// oldLink is the noted side, "" when there is none. It has to be read before
// the tracker, which drops it from the file.
func oldLink(file string) string {
	var st struct {
		Visit *struct {
			Path string `json:"path"`
		} `json:"visit"`
	}
	if readJSONFile(file, &st) != nil || st.Visit == nil ||
		!strings.HasPrefix(st.Visit.Path, "/org/bluez/") || !strings.HasPrefix(path.Base(st.Visit.Path), "dev_") {
		return ""
	}
	return st.Visit.Path
}

// endOldLink tells whether nothing is left to do. A side the user has paired
// meanwhile is their own. The adapter may have another number now.
func endOldLink(b oldBlue, side string) bool {
	objs, err := b.objects()
	if err != nil {
		return false
	}
	on := false
	for p, ifaces := range objs {
		if a, ok := ifaces["org.bluez.Adapter1"]; ok {
			powered, _ := a["Powered"].Value().(bool)
			on = on || powered
		}
		d, ok := ifaces[bluezDevice]
		if !ok || path.Base(string(p)) != path.Base(side) {
			continue
		}
		if paired, _ := d["Paired"].Value().(bool); paired {
			return true
		}
		_ = b.call(p, bluezDevice+".Disconnect")
		return b.call(dbus.ObjectPath(path.Dir(string(p))), "org.bluez.Adapter1.RemoveDevice", p) == nil
	}
	return on // while Bluetooth is off BlueZ keeps it out of sight
}

type oldBus struct{ c *dbus.Conn }

func (b oldBus) call(p dbus.ObjectPath, method string, args ...interface{}) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return b.c.Object(bluezName, p).CallWithContext(ctx, method, dbus.FlagNoAutoStart, args...).Err
}

func (b oldBus) objects() (objs oldObjects, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = b.c.Object(bluezName, "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects",
		dbus.FlagNoAutoStart).Store(&objs)
	return objs, err
}

func endOldLinkLoop(side string) {
	for i := 0; i < 60; i++ {
		if c, err := dbus.ConnectSystemBus(); err == nil {
			done := endOldLink(oldBus{c}, side)
			c.Close()
			if done {
				log.Printf("bluetooth: a link of the version before is gone")
				return
			}
		}
		time.Sleep(time.Minute)
	}
}
