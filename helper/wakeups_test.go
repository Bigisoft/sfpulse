package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWakeKind(t *testing.T) {
	// names seen on a phone, and a few other kernels use
	for name, want := range map[string]string{
		"WLAN interrupt": "Wi-Fi", "WLAN_TxEvent": "Wi-Fi", "WLAN Timer": "Wi-Fi", "wlan0": "Wi-Fi",
		"bt_drv_io": "Bluetooth", "bt_psm": "Bluetooth", "bluetooth_timer": "Bluetooth",
		"ttyCMIPC1": "Mobile network", "ccci_fs": "Mobile network", "ccci_poll": "Mobile network",
		"alarmtimer.0.auto": "Timers", "mt6685-rtc": "Timers", "[timerfd]": "Timers", "dsme_iphb_wakeup": "Timers",
		"1000.i2c:chip@34:auxadc": "Battery and charger", "battery": "Battery and charger",
		"charger suspend wakelock": "Battery and charger", "primary_chg": "Battery and charger",
		"fp_wakelock": "Fingerprint reader", "sailfish-fpd": "Fingerprint reader",
		"pwrkey wakelock": "Buttons and screen", "usb_moded_input": "USB", "accdet_timer_lock": "Headset socket",
		"NETLINK": "", "eventpoll": "", "mce_mux": "", "timesync": "", "button": "", "subtitle": "",
		"android_suspend_service": "", "com.example.chat": "",
	} {
		if got := wakeKind(name); got != want {
			t.Errorf("wakeKind(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestWokenBy(t *testing.T) {
	if r := wokenBy(nil); r == nil || len(r) != 0 {
		t.Fatalf("nothing counted: %v", r)
	}
	// the Wi-Fi counters move together: the busiest speaks for it
	r := wokenBy(map[string]int64{"WLAN interrupt": 60, "WLAN_main_thread": 50, "bt_drv_io": 20, "NETLINK": 5, "eventpoll": 20, "idle": 0})
	want := []wokenRow{{Name: "Wi-Fi", Pct: 60}, {Name: "Bluetooth", Pct: 20}, {Pct: 20, Raw: "eventpoll, NETLINK"}}
	if len(r) != len(want) {
		t.Fatalf("rows: %+v", r)
	}
	for i := range want {
		if r[i] != want[i] {
			t.Errorf("row %d: %+v, want %+v", i, r[i], want[i])
		}
	}
}

func TestReadWakeups(t *testing.T) {
	dir := t.TempDir()
	for d, f := range map[string][2]string{"wakeup1": {"WLAN interrupt\n", "7\n"}, "wakeup2": {"twin", "2"}, "wakeup3": {"twin", "3"},
		"wakeup4": {"quiet", "0"}, "wakeup5": {"broken", "x"}} {
		os.Mkdir(filepath.Join(dir, d), 0700)
		os.WriteFile(filepath.Join(dir, d, "name"), []byte(f[0]), 0600)
		os.WriteFile(filepath.Join(dir, d, "wakeup_count"), []byte(f[1]), 0600)
	}
	m := readWakeups(dir)
	if len(m) != 3 || m["wakeup1"] != (wakeCount{"WLAN interrupt", 7}) || m["wakeup3"] != (wakeCount{"twin", 3}) {
		t.Fatalf("read: %v", m)
	}
	if m := readWakeups(filepath.Join(dir, "none")); m == nil || len(m) != 0 {
		t.Fatalf("missing folder: %v", m)
	}
}

func TestSleepMarksSince(t *testing.T) {
	a := sleepMarks{ok: true, slept: 100, sleeps: 10, blocked: 4, sources: map[string]wakeCount{
		"w1": {"a", 5}, "w2": {"b", 9}, "w3": {"same", 1}, "w4": {"twin", 4500}, "w5": {"twin", 500}, "w6": {"old", 3}}}
	b := sleepMarks{ok: true, slept: 400, sleeps: 15, blocked: 4, sources: map[string]wakeCount{
		"w1": {"a", 8}, "w2": {"b", 2}, "w3": {"same", 1}, "w4": {"twin", 4510}, "w6": {"new", 4}}}
	d := b.since(a)
	if !d.ok || d.slept != 300 || d.sleeps != 5 || d.blocked != 0 {
		t.Fatalf("difference: %+v", d)
	}
	if len(d.sources) != 4 || d.sources["a"] != 3 || d.sources["b"] != 2 || d.sources["new"] != 4 || d.sources["twin"] != 10 {
		t.Fatalf("sources: %v", d.sources)
	}
	if d := a.since(b); d.ok {
		t.Fatal("a reboot in between must not give numbers")
	}
	if d := b.since(sleepMarks{}); d.ok {
		t.Fatal("no first reading must not give numbers")
	}
}

func TestWokenByNamesAFewUnknown(t *testing.T) {
	src := map[string]int64{"src1": 9, "src2": 8, "src3": 7, "src4": 6, "src5": 5}
	if r := wokenBy(src); len(r) != 1 || r[0].Raw != "src1, src2, src3, src4, src5" {
		t.Fatalf("five: %+v", r)
	}
	src["src6"], src["src7"] = 4, 3
	if r := wokenBy(src); len(r) != 1 || r[0].Raw != "src1, src2, src3, src4, src5 and 2 more" {
		t.Fatalf("seven: %+v", r)
	}
}
