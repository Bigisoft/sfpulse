package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestLinkKinds(t *testing.T) {
	dir := t.TempDir()
	add := func(name, index, kind string) {
		os.MkdirAll(filepath.Join(dir, name), 0700)
		os.WriteFile(filepath.Join(dir, name, "ifindex"), []byte(index+"\n"), 0600)
		os.WriteFile(filepath.Join(dir, name, "type"), []byte(kind+"\n"), 0600)
	}
	add("lo", "1", "772")
	add("wifi7", "2", "1")
	os.Mkdir(filepath.Join(dir, "wifi7", "phy80211"), 0700)
	add("cell3", "3", "65534")
	add("tun0", "4", "65534")
	l := newLinkTable(dir)
	for i, want := range map[uint32]string{1: linkSkip, 2: linkWifi, 3: "", 4: "", 9: ""} {
		if got := l.kind(i); got != want {
			t.Errorf("interface %d: %q, want %q", i, got, want)
		}
	}
	l.mobile["cell3"] = true
	if l.kind(3) != linkMobile {
		t.Error("not mobile")
	}
	os.RemoveAll(filepath.Join(dir, "cell3"))
	l.mobile = map[string]bool{}
	if l.kind(3) != linkMobile {
		t.Error("forgotten after the connection ended")
	}
}

func TestMobileInterfaces(t *testing.T) {
	v := dbus.MakeVariant
	eth := func(n string) dbus.Variant { return v(map[string]dbus.Variant{"Interface": v(n)}) }
	services := []dbusObject{
		{Props: map[string]dbus.Variant{"Type": v("wifi"), "Ethernet": eth("wlan0")}},
		{Props: map[string]dbus.Variant{"Type": v("cellular"), "Ethernet": eth("cell1")}},
		{Props: map[string]dbus.Variant{"Type": v("cellular"), "Ethernet": v(map[string]dbus.Variant{})}},
		{Props: map[string]dbus.Variant{}},
	}
	if got := cellularServices(services); !reflect.DeepEqual(got, []string{"cell1"}) {
		t.Errorf("services: %v", got)
	}
	contexts := []dbusObject{
		{Props: map[string]dbus.Variant{"Active": v(true), "Type": v("internet"), "Settings": eth("cell2")}},
		{Props: map[string]dbus.Variant{"Active": v(false), "Type": v("internet"), "Settings": eth("cell3")}},
		{Props: map[string]dbus.Variant{"Active": v(true), "Type": v("ims"), "Settings": eth("cell4")}},
	}
	if got := activeContexts(contexts); !reflect.DeepEqual(got, []string{"cell2"}) {
		t.Errorf("contexts: %v", got)
	}
}
