package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

func transientFile(t *testing.T, tab *procTable, unit string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(tab.transient, unit), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

// An entry of the user's that is named like a unit has to start the unit's
// main process, or the unit is not its own.
func TestUnitOfAnOwnEntry(t *testing.T) {
	ix := phoneIndex(t)
	for name, exec := range map[string]string{
		"pulseaudio":  "true",
		"dbus":        "/usr/bin/dbus-daemon",
		"lipstick":    "true",
		"own-app":     "/home/user/own/run",
		"own-other":   "/home/user/own/other",
		"harbour-web": "/home/user/own/web", // a changed copy of the system's
	} {
		ix.putEntry(t, "user/"+name, exec)
	}
	ix.again()
	tab, proc := fakeTable(t, ix)
	const u = fakeUser
	proc.put(userSession...)
	proc.put(
		fp{pid: 102, ppid: 3572, comm: "lipstick", cmd: "/usr/bin/lipstick", unit: "user:lipstick.service", uid: u},
		fp{pid: 103, ppid: 102, comm: "harbour-plain", cmd: "/usr/bin/sailfish-qml|harbour-plain", unit: "user:lipstick.service", uid: u},
		fp{pid: 107, ppid: 102, comm: "other", cmd: "/usr/bin/other", unit: "user:lipstick.service", uid: u},
		fp{pid: 200, ppid: 3572, comm: "run", cmd: "/home/user/own/run|-x", unit: "user:own-app.service", uid: u},
		fp{pid: 201, ppid: 200, comm: "worker", cmd: "worker", unit: "user:own-app.service", uid: u},
		fp{pid: 202, ppid: 201, comm: "harbour-script", cmd: "/bin/sh|/usr/bin/harbour-script", unit: "user:own-app.service", uid: u},
		fp{pid: 210, ppid: 3572, comm: "run", cmd: "/home/user/own/run", unit: "user:own-other.service", uid: u},
		fp{pid: 220, ppid: 3572, comm: "firefox", cmd: "/usr/bin/harbour-web", unit: "user:harbour-web.service", uid: u},
	)
	for _, n := range []string{"pulseaudio", "dbus", "own-app"} {
		transientFile(t, tab, n+".service")
	}
	got := tab.groups()
	for pid, want := range map[int]string{100: idSystem, 101: idSystem, 102: idHome, 103: "s:harbour-plain", 107: idSystem,
		200: "s:own-app", 201: "s:own-app", 202: "s:own-app", 210: "s:own-app", 220: "s:harbour-web"} {
		if got[pid] != want {
			t.Errorf("pid %d: %s, want %s", pid, got[pid], want)
		}
	}
	if tab.cache[200].ev != evUnit || tab.cache[210].ev != evCommand {
		t.Errorf("evidence: %d, %d", tab.cache[200].ev, tab.cache[210].ev)
	}
}

// A file with the name of an installed unit does not make it one that was
// made for this run.
func TestInstalledUnitIsNotPassing(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	tab.installed = func(unit string) bool { return unit == "harbour-tone.service" }
	proc.put(fp{pid: 10, ppid: 1, comm: "harbour-tone", cmd: "/usr/bin/harbour-tone", unit: "user:harbour-tone.service", uid: fakeUser},
		fp{pid: 20, ppid: 1, comm: "firefox", cmd: "/usr/bin/harbour-web", unit: "user:harbour-web.service", uid: fakeUser})
	transientFile(t, tab, "harbour-tone.service")
	transientFile(t, tab, "harbour-web.service")
	tab.scan()
	if tab.cache[10].passing || !tab.cache[20].passing {
		t.Errorf("passing: %v, %v", tab.cache[10].passing, tab.cache[20].passing)
	}
}

// fakeSystemd answers for the user's units. The bus calls it from goroutines
// of its own.
type fakeSystemd struct {
	calls chan string
	mu    sync.Mutex
	props map[string]interface{}
}

func (f *fakeSystemd) says(fragment string, transient bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.props = map[string]interface{}{"FragmentPath": fragment, "Transient": transient}
}

func (f *fakeSystemd) StopUnit(unit, mode string) (dbus.ObjectPath, *dbus.Error) {
	f.calls <- unit + " " + mode
	return "/job/1", nil
}

func (f *fakeSystemd) GetUnit(unit string) (dbus.ObjectPath, *dbus.Error) {
	return "/unit/one", nil
}

func (f *fakeSystemd) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v, ok := f.props[prop]; ok && iface == systemdName+".Unit" {
		return dbus.MakeVariant(v), nil
	}
	return dbus.Variant{}, dbus.MakeFailedError(os.ErrNotExist)
}

// systemdBus gives a bus with that systemd on it.
func systemdBus(t *testing.T) (*fakeSystemd, *dbus.Conn) {
	t.Helper()
	join := testBus(t)
	sd, f := join(), &fakeSystemd{calls: make(chan string, 5)}
	for path, iface := range map[dbus.ObjectPath]string{"/org/freedesktop/systemd1": systemdName + ".Manager",
		"/unit/one": "org.freedesktop.DBus.Properties"} {
		if err := sd.Export(f, path, iface); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sd.RequestName(systemdName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return f, join()
}

// A unit is stopped only if systemd itself says that it was made for this run.
func TestStopUnitOfAnApp(t *testing.T) {
	sd, conn := systemdBus(t)
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	tab, proc := fakeTable(t, phoneIndex(t))
	h := stopHelper(tab)
	h.sess = conn
	proc.put(fp{pid: 20, ppid: 1, comm: "firefox", cmd: "/usr/bin/harbour-web", unit: "user:harbour-web.service", uid: fakeUser},
		fp{pid: 21, ppid: 20, comm: "firefox", cmd: "firefox|-contentproc", unit: "user:harbour-web.service", uid: fakeUser})
	transientFile(t, tab, "harbour-web.service")
	own := filepath.Join(tab.transient, "harbour-web.service")
	for _, c := range []struct {
		fragment  string
		transient bool
	}{
		{"/usr/lib/systemd/user/harbour-web.service", false},
		{"/usr/lib/systemd/user/harbour-web.service", true},
		{own, false},
		{filepath.Join(tab.transient, "other.service"), true},
		{"", true},
	} {
		sd.says(c.fragment, c.transient)
		if err := h.stop("s:harbour-web"); err == nil || !strings.Contains(err.Error(), "cannot be stopped") {
			t.Errorf("%v: %v", c, err)
		}
	}
	if len(sd.calls) != 0 {
		t.Fatalf("systemd was asked to stop: %s", <-sd.calls)
	}
	sd.says(own, true)
	if err := h.stop("s:harbour-web"); err != nil {
		t.Fatal(err)
	}
	samples := h.procs.scan()
	os.Remove(own) // it is an installed one now
	h.mu.Lock()
	if err := h.stopSailfish("s:harbour-web", samples); err == nil {
		t.Error("stopped a unit that is not the app's own any more")
	}
	h.mu.Unlock()
	if got := <-sd.calls; got != "harbour-web.service replace" || len(sd.calls) != 0 {
		t.Errorf("systemd was asked for %q and %d more", got, len(sd.calls))
	}
}

// Without an answer from systemd nothing is stopped.
func TestStopUnitWithoutSystemd(t *testing.T) {
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	tab, proc := fakeTable(t, phoneIndex(t))
	h := stopHelper(tab)
	proc.put(fp{pid: 20, ppid: 1, comm: "firefox", cmd: "/usr/bin/harbour-web", unit: "user:harbour-web.service", uid: fakeUser})
	transientFile(t, tab, "harbour-web.service")
	if err := h.stop("s:harbour-web"); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("got %v", err)
	}
}

// The user names an entry like a unit of the session and puts a file where
// systemd keeps the units of one run: systemd is not even asked.
func TestStopSparesUnitsOfTheSession(t *testing.T) {
	sd, conn := systemdBus(t)
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	ix := phoneIndex(t)
	ix.putEntry(t, "user/pulseaudio", "true")
	ix.putEntry(t, "user/dbus", "/usr/bin/dbus-daemon")
	ix.again()
	tab, proc := fakeTable(t, ix)
	h := stopHelper(tab)
	h.sess = conn
	proc.put(userSession...)
	for _, n := range []string{"pulseaudio", "dbus"} {
		transientFile(t, tab, n+".service")
		sd.says(filepath.Join(tab.transient, n+".service"), true)
		if err := h.stop("s:" + n); err == nil || err.Error() != "not running" {
			t.Errorf("%s: %v", n, err)
		}
	}
	if len(sd.calls) != 0 {
		t.Errorf("systemd was asked to stop %s", <-sd.calls)
	}
}
