package main

import (
	"strings"
	"testing"
)

// An app in an installed unit: "see Services" only where Services can stop it.
// What Services refuses is stopped like any app if it is the app itself.
func TestAppInAnInstalledUnit(t *testing.T) {
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	ix := phoneIndex(t)
	ix.putEntry(t, "harbour-window", "/usr/bin/harbour-window")
	ix.putEntry(t, "harbour-addon", "/usr/bin/harbour-addon")
	ix.putEntry(t, "harbour-unseen", "/usr/bin/harbour-unseen\nNoDisplay=true")
	ix.again()
	tab, proc := fakeTable(t, ix)
	tab.installed = func(string) bool { return true }
	tab.refused = func(unit string) bool { return unit != "harbour-tone.service" && unit != "harbour-addon.service" }
	h := stopHelper(tab)
	in := func(pid, ppid int, cmd, unit string) fp {
		return fp{pid: pid, ppid: ppid, comm: "x", cmd: cmd, unit: "user:" + unit + ".service", uid: fakeUser}
	}
	proc.put(
		in(10, 1, "/usr/bin/harbour-tone", "harbour-tone"),
		in(11, 1, "/usr/bin/harbour-addon", "harbour-addon"),
		in(20, 1, "/usr/bin/harbour-webd", "harbour-web"), // not what the entry starts
		in(30, 1, "/usr/bin/harbour-window", "harbour-window"),
		in(31, 30, "worker", "harbour-window"),
		in(40, 1, "/usr/bin/harbour-unseen", "harbour-unseen"),
	)
	samples := h.procs.scan()
	for id, want := range map[string]string{
		"s:harbour-tone":   "runs as a service, see Services",
		"s:harbour-addon":  "runs as a service, see Services",
		"s:harbour-web":    "cannot be stopped",
		"s:harbour-unseen": "cannot be stopped",
		"s:harbour-window": "",
	} {
		locked, service := h.lock(id)
		if locked != (want != "") || service != strings.Contains(want, "see Services") {
			t.Errorf("%s: locked %v, service %v", id, locked, service)
		}
		if err := h.refusal(id); want != "" && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", id, err)
		}
	}
	p := h.planStop("s:harbour-window", samples)
	if len(p.units) != 0 || len(p.left) != 0 || len(p.own) != 1 || p.own[0].pid != 30 {
		t.Errorf("to stop: %+v", p)
	}
}
