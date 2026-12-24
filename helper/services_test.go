package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestReadAddons(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "sfbar"), "sfbar Bigisoft/sfbar Top bar\n")
	writeFile(t, filepath.Join(d, "sfvolume"), "sfvolume Bigisoft/sfvolume sfvolume\n")
	writeFile(t, filepath.Join(d, "bad name"), "x y z\n")
	a := readAddons(d)
	if a["sfbar"] != "Top bar" || a["sfvolume"] != "sfvolume" {
		t.Fatalf("addons: %v", a)
	}
	if _, ok := a["bad name"]; ok {
		t.Fatal("a bad name is taken")
	}
	if a := readAddons(filepath.Join(d, "missing")); !a.has("sftorch") {
		t.Fatal("without the directory the built-in list is used")
	}
}

func TestAddonOf(t *testing.T) {
	a := addonSet{"sfbar": "Top bar", "sfvolume": "sfvolume", "sfpulse": "Pulse"}
	cases := map[string]string{
		"sfbar-guard.service":     "sfbar",
		"sfvolume-bt.service":     "sfvolume",
		"sfpulse.service":         "sfpulse",
		"sfbar-update.service":    "", // the update checks are not add-on services to switch
		"sfbarista.service":       "",
		"bluetooth.service":       "",
	}
	for unit, want := range cases {
		if got, _ := a.of(unit); got != want {
			t.Errorf("of(%q) = %q, want %q", unit, got, want)
		}
	}
}

func TestDiscoverAddonUnits(t *testing.T) {
	root := t.TempDir()
	sys := filepath.Join(root, "system")
	usr := filepath.Join(root, "user")
	writeFile(t, filepath.Join(sys, "sfvolume-bt.service"), "[Unit]\nDescription=Keep Bluetooth headphone volume in step with the phone (sfvolume)\n[Install]\nWantedBy=multi-user.target\n")
	writeFile(t, filepath.Join(sys, "sfbar-guard.service"), "[Unit]\nDescription=Top bar: guard\n")
	writeFile(t, filepath.Join(sys, "multi-user.target.wants", "sfbar-guard.service"), "")
	writeFile(t, filepath.Join(sys, "sftorch.service"), "[Unit]\nDescription=Flashlight (sftorch)\n")
	writeFile(t, filepath.Join(sys, "sfpulse.service"), "[Unit]\nDescription=Pulse\n")
	writeFile(t, filepath.Join(usr, "sfbar-update.service"), "[Unit]\nDescription=x\n")
	writeFile(t, filepath.Join(usr, "sfeq.service"), "[Unit]\nDescription=Equalizer (sfeq)\n")
	a := addonSet{"sfbar": "Top bar", "sfvolume": "sfvolume", "sftorch": "Flashlight", "sfeq": "Equalizer", "sfpulse": "Pulse"}
	units := discoverAddonUnits(a, map[string][]string{"system": {sys}, "user": {usr}}, map[string][]string{"system": {sys}, "user": {usr}})
	got := map[string]bootUnit{}
	for _, u := range units {
		got[u.scope+":"+u.unit] = u
	}
	if len(got) != 4 {
		t.Fatalf("units: %+v", units)
	}
	if u := got["system:sfvolume-bt.service"]; u.name != "Keep Bluetooth headphone volume in step with the phone" || u.group != "addons" || u.fixed {
		t.Errorf("sfvolume-bt: %+v", u)
	}
	if u := got["system:sfbar-guard.service"]; !u.fixed {
		t.Errorf("a unit its package wires in directly cannot be switched: %+v", u)
	}
	if u := got["system:sftorch.service"]; u.name != "Flashlight" {
		t.Errorf("sftorch: %+v", u)
	}
	if _, ok := got["user:sfbar-update.service"]; ok {
		t.Error("update checks are left out")
	}
	if _, ok := got["system:sfpulse.service"]; ok {
		t.Error("Pulse's own helper is left out of Startup")
	}
}
