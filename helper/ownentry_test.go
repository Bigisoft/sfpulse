package main

import (
	"os"
	"path/filepath"
	"testing"
)

// userSession is what runs for the user besides the apps.
var userSession = []fp{
	{pid: 3572, ppid: 1, comm: "systemd", cmd: "/usr/lib/systemd/systemd|--user", unit: "system:user@100000.service", uid: fakeUser},
	{pid: 3573, ppid: 3572, comm: "(sd-pam)", cmd: "(sd-pam)", unit: "system:user@100000.service", uid: fakeUser},
	{pid: 100, ppid: 3572, comm: "pulseaudio", cmd: "/usr/bin/pulseaudio|--daemonize=no", unit: "user:pulseaudio.service", uid: fakeUser},
	{pid: 101, ppid: 3572, comm: "dbus-daemon", cmd: "/usr/bin/dbus-daemon|--session", unit: "user:dbus.service", uid: fakeUser},
	{pid: 104, ppid: 3572, comm: "booster-qt5", cmd: booster + "qt5|--systemd", unit: "user:booster-qt5.service", uid: fakeUser},
	{pid: 105, ppid: 104, comm: "voicecall-manag", cmd: "/usr/bin/voicecall-manager", area: 60, unit: "user:booster-qt5.service", uid: fakeUser},
	{pid: 106, ppid: 105, comm: "ngfd", cmd: "ngfd", uid: fakeUser},
}

// What the user's own entries say about the programs of the system does not
// count, however they name them.
func TestOwnEntryNamesASystemProgram(t *testing.T) {
	ix := phoneIndex(t)
	for name, exec := range map[string]string{
		"manager":  "/usr/lib/systemd/systemd",
		"pam":      "(sd-pam)",
		"sound":    "pulseaudio",
		"bus":      "/home/user/dbus-daemon", // only the same name
		"calls":    "voicecall-manager",
		"feedback": "sh -c ngfd",
	} {
		ix.putEntry(t, "user/"+name, exec)
	}
	ix.again()
	tab, proc := fakeTable(t, ix)
	proc.put(userSession...)
	proc.put(fp{pid: 1, comm: "systemd", cmd: "/usr/lib/systemd/systemd|--system"})
	for pid, g := range tab.groups() {
		if pid != 106 && g != idSystem { // nobody can tell where a bare name is from
			t.Errorf("pid %d is %s", pid, g)
		}
	}
}

// The user manager is the system's, also if the system's own entries or its
// cgroup say something else.
func TestUserManagerIsFixed(t *testing.T) {
	ix := phoneIndex(t)
	ix.putEntry(t, "manager", "/usr/lib/systemd/systemd")
	ix.again()
	tab, proc := fakeTable(t, ix)
	proc.put(userSession...)
	proc.file(3572, "cgroup", "1:name=systemd:/user.slice/user-100000.slice/user@100000.service/init.scope\n")
	tab.scan()
	for _, pid := range []int{3572, 3573} {
		if e := tab.cache[pid]; e.ev != evFixed || e.group != idSystem {
			t.Errorf("pid %d: %s by %d", pid, e.group, e.ev)
		}
	}
	if g := tab.cache[100].group; g != idSystem {
		t.Errorf("below it: %s", g)
	}
}

// Entries the user made for programs of their own work as before, and so do
// changed copies of the system's entries.
func TestOwnEntriesThatCount(t *testing.T) {
	ix := phoneIndex(t)
	bin := filepath.Join(filepath.Dir(ix.userDir), "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"my-tool", "my-script"} {
		if err := os.WriteFile(filepath.Join(bin, n), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	ix.programDirs = append(ix.programDirs, bin)
	for name, exec := range map[string]string{
		"tool":             "my-tool --window",
		"script":           bin + "/my-script",
		"py":               "python3 /home/user/main.py",
		"qml":              "invoker --type=silica-qt5 sailfish-qml harbour-own",
		"demo":             "/usr/bin/harbour-own-demo",
		"jolla-calculator": "env X=1 /usr/bin/jolla-calculator", // a copy of the system's
		"top":              "fingerterm -e /usr/bin/top",
	} {
		ix.putEntry(t, "user/"+name, exec)
	}
	ix.again()
	tab, proc := fakeTable(t, ix)
	const u = fakeUser
	rows := map[int]struct{ cmd, want string }{
		10: {"my-tool|--window", "s:tool"},
		11: {bin + "/my-tool", "s:tool"},
		12: {"/bin/sh|" + bin + "/my-script", "s:script"},
		13: {"python3|/home/user/main.py", "s:py"},
		14: {"/usr/bin/sailfish-qml|harbour-own", "s:qml"},
		15: {"/usr/bin/harbour-own-demo", "s:demo"},
		16: {"/usr/bin/jolla-calculator", "s:jolla-calculator"},
		17: {"fingerterm", "s:fingerterm"},
		18: {"/usr/libexec/my-tool", idSystem},
	}
	for pid, r := range rows {
		proc.put(fp{pid: pid, ppid: 1, comm: "x", cmd: r.cmd, uid: u}, fp{pid: pid + 100, ppid: pid, comm: "y", cmd: "y", uid: u})
	}
	got := tab.groups()
	for pid, r := range rows {
		if got[pid] != r.want || got[pid+100] != r.want {
			t.Errorf("%s: %s, started by it %s, want %s", r.cmd, got[pid], got[pid+100], r.want)
		}
	}
}
