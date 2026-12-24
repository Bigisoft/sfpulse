package main

// The charger: whether one is connected, what kind, and the system charge
// limit. On the Jolla Phone 2026 (verified):
//
//   - /sys/class/power_supply/primary_chg has type USB_DCP (USB_SDP, ...)
//     and online 2 while a wall charger is connected, and usb_type
//     "Unknown SDP [DCP] CDP" with the detected kind in brackets;
//   - the fast-charging chips (mtk-*div-chg, primary_dvchg) report online 1
//     only while they work;
//   - the battery's status is Charging, Full, Not charging or Discharging. With
//     the system charge limit holding the level it is not Charging although
//     the charger is connected;
//   - the limit is mce's configuration /system/osso/dsm/charging/:
//     charging_mode (2: apply the limit, 3: apply it after one full charge),
//     limit_disable (stop level, 90) and limit_enable (charge again below, 85).

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const powerSupplyDir = "/sys/class/power_supply"

type chargerState struct {
	online  bool
	usbType string // SDP, DCP, CDP, PD, PD_PPS, ... "" when unknown
	fast    bool
}

// readChargers looks at every power supply except the battery. A charger is
// connected when a USB, mains or wireless supply is online.
func readChargers(dir string) chargerState {
	var c chargerState
	dirs, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, d := range dirs {
		v, ok := readInt64(filepath.Join(d, "online"))
		if !ok || v <= 0 {
			continue
		}
		name := filepath.Base(d)
		typ := readTrim(filepath.Join(d, "type"))
		if strings.Contains(name, "div-chg") || name == "primary_dvchg" {
			c.fast = true
		}
		if !strings.HasPrefix(typ, "USB") && typ != "Mains" && typ != "Wireless" {
			continue
		}
		if strings.Contains(name, "div-chg") || name == "primary_dvchg" {
			continue // only on while fast charging; the main charger tells the kind
		}
		c.online = true
		if t := parseUsbType(readTrim(filepath.Join(d, "usb_type"))); t != "" && c.usbType == "" {
			c.usbType = t
		} else if c.usbType == "" && strings.HasPrefix(typ, "USB_") {
			c.usbType = strings.TrimPrefix(typ, "USB_")
		}
	}
	if !c.online {
		c.fast = false
	}
	return c
}

// parseUsbType returns the bracketed entry of a usb_type file, "" for Unknown.
func parseUsbType(s string) string {
	for _, f := range strings.Fields(s) {
		if strings.HasPrefix(f, "[") && strings.HasSuffix(f, "]") {
			v := strings.Trim(f, "[]")
			if v == "Unknown" {
				return ""
			}
			return v
		}
	}
	return ""
}

// readChargeLimit asks mce for the system charge limit: the stop level and
// the level where charging starts again, or 0, 0 when the limit is off or
// mce does not answer.
func readChargeLimit(c *dbus.Conn) (limit, resume int) {
	if c == nil {
		return 0, 0
	}
	get := func(key string) (int, bool) {
		var v dbus.Variant
		// a short timeout: this runs in the helper's main loop
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := c.Object("com.nokia.mce", "/com/nokia/mce/request").
			CallWithContext(ctx, "com.nokia.mce.request.get_config", 0, dbus.ObjectPath("/system/osso/dsm/charging/"+key)).Store(&v)
		if err != nil {
			return 0, false
		}
		switch n := v.Value().(type) {
		case int32:
			return int(n), true
		case int64:
			return int(n), true
		}
		return 0, false
	}
	mode, ok := get("charging_mode")
	if !ok || (mode != 2 && mode != 3) {
		return 0, 0
	}
	stop, ok1 := get("limit_disable")
	start, _ := get("limit_enable")
	if !ok1 || stop <= 0 || stop > 100 {
		return 0, 0
	}
	return stop, start
}
