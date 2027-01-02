package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fp is one process of a made-up /proc.
type fp struct {
	pid, ppid int
	comm      string
	cmd       string // arguments separated by "|"
	area      int    // length of the area the command line was written into (boosters)
	unit      string // as in procEntry
	uid       uint32
	euid      int // when it is another one: a set-user-id program; -1 is root
	android   bool
	kernel    bool
	ticks     uint64
	start     uint64
}

type fakeProc struct {
	t   testing.TB
	dir string
}

const fakeUser = 100000

// Android's ids inside the container are another 300000 higher here than on
// the phone the rest of these tables is from.
const fakeOffset = 800000

func (f fakeProc) put(ps ...fp) {
	f.t.Helper()
	for _, p := range ps {
		cmd := strings.ReplaceAll(p.cmd, "|", "\x00") + "\x00"
		if p.cmd == "" {
			cmd = ""
		}
		if p.area > 0 { // as mapplauncherd does it: cut, or filled up with NUL
			cmd = (cmd + strings.Repeat("\x00", p.area))[:p.area-1] + "\x00"
		}
		flags := 0x400000
		if p.kernel {
			flags |= 0x200000
		}
		stat := fmt.Sprintf("%d (%s) S %d 1 1 0 -1 %d 0 0 0 0 %d 0 0 0 20 0 1 0 %d 1000 10 0 0 0", p.pid, p.comm, p.ppid, flags, p.ticks, p.start)
		group := "/user.slice/user-100000.slice/session-3.scope"
		switch {
		case p.android:
			group = "/system.slice/appsupport@user.service/demo"
		case strings.HasPrefix(p.unit, "user:"):
			group = "/user.slice/user-100000.slice/user@100000.service/" + p.unit[5:]
		case strings.HasPrefix(p.unit, "system:"):
			group = "/system.slice/" + p.unit[7:]
		}
		euid := int(p.uid)
		if p.euid != 0 {
			euid = max(p.euid, 0)
		}
		status := fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\nGid:\t1\t1\t1\t1\n", p.comm, p.uid, euid, euid, euid)
		f.file(p.pid, "stat", stat)
		f.file(p.pid, "cmdline", cmd)
		f.file(p.pid, "cgroup", "3:cpu:/\n1:name=systemd:"+group+"\n")
		f.file(p.pid, "status", status)
		ids := "0 0 4294967295\n"
		if p.android && p.uid >= fakeOffset {
			ids = fmt.Sprintf("0 %d 99999\n100000 100000 1\n", fakeOffset)
		}
		f.file(p.pid, "uid_map", ids)
	}
}

func (f fakeProc) file(pid int, name, text string) {
	dir := filepath.Join(f.dir, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
		f.t.Fatal(err)
	}
}

func (f fakeProc) gone(pid int) { os.RemoveAll(filepath.Join(f.dir, strconv.Itoa(pid))) }

// fakeTable is a process table over a made-up /proc and the index.
func fakeTable(t testing.TB, ix *appIndex) (*procTable, fakeProc) {
	f := fakeProc{t, t.TempDir()}
	tab := newProcTable(ix)
	tab.root, tab.transient, tab.self = f.dir, t.TempDir(), -1
	return tab, f
}

// groups scans and gives the group of each process.
func (t *procTable) groups() map[int]string {
	m := map[int]string{}
	for _, s := range t.scan() {
		m[s.pid] = s.e.group
	}
	return m
}

// phoneEntries are launcher entries as they are on a phone.
var phoneEntries = map[string]string{
	"sfpulse":        "sailfish-qml sfpulse",
	"harbour-tone":   "sailfish-qml harbour-tone", // has a service of the same name
	"harbour-plain":  "sailfish-qml harbour-plain",
	"harbour-web":    "/usr/bin/harbour-web %u", // runs as a unit of its own
	"harbour-lens":   "/usr/bin/invoker --type=silica-media,silica-qt5 -A -- /usr/bin/harbour-lens",
	"harbour-script": "/usr/bin/harbour-script",
	"harbour-py":     "python3 /usr/share/harbour-py/main.py",
	"harbour-a-rather-long-name-for-a-program-of-one": "/usr/bin/harbour-a-rather-long-name-for-a-program-of-one",
	"fingerterm":       "fingerterm",
	"store-client":     "invoker --type=silica-qt5 /usr/bin/store-client show",
	"jolla-settings":   "invoker --single-instance --type=silica-qt5 /usr/bin/jolla-settings",
	"jolla-calculator": "/usr/bin/sailjail -p jolla-calculator.desktop /usr/bin/jolla-calculator",
	"jolla-email":      "/usr/bin/invoker --type=browser,silica-qt5 -A -- /usr/bin/jolla-email",
	"sailfish-browser": "/usr/bin/invoker --type=browser,silica-qt5 -A -- /usr/bin/sailfish-browser %U",
	"voicecall-ui":     "/usr/bin/voicecall-ui",
}

func phoneIndex(t *testing.T) *appIndex {
	ix := testIndex(t, phoneEntries)
	ix.putPackages(t, "com.google.android.gms 10036 0 x\norg.example.chat 10063 0 x\norg.example.watch 10068 0 x\n"+
		"org.example.twin.b 10070 0 x\norg.example.twin.a 10070 0 x\ncom.android.systemui 10002 0 x\n",
		"com.google.android.gms", "org.example.chat", "org.example.watch", "org.example.twin.a", "org.example.twin.b")
	ix.again()
	return ix
}

const (
	booster   = "/usr/libexec/mapplauncherd/booster-"
	jail      = "/usr/bin/firejail|--quiet|--template=OrganizationName:x|--template=ApplicationName:y|--private-bin=z|--|"
	boosterAt = 55 // the length of "booster-silica-qt5 --daemon" with its path
)

// The process table of a phone with the apps of these tests, and whose each
// process is.
func TestIdentityOnAPhone(t *testing.T) {
	const u = fakeUser
	ix := phoneIndex(t)
	tab, proc := fakeTable(t, ix)
	rows := []struct {
		fp
		want string
	}{
		{fp{pid: 2, comm: "kthreadd", kernel: true}, idSystem},
		{fp{pid: 40, ppid: 2, comm: "kworker/0:1-ev", kernel: true}, idSystem},
		{fp{pid: 3572, ppid: 1, comm: "systemd", cmd: "/usr/lib/systemd/systemd|--user", unit: "system:user@100000.service", uid: u}, idSystem},
		{fp{pid: 9572, ppid: 3572, comm: "binder:9572_2", cmd: "/usr/bin/lipstick|-plugin|evdevtouch", unit: "user:lipstick.service", uid: u}, idHome},
		{fp{pid: 9573, ppid: 9572, comm: "xkbcomp", cmd: "xkbcomp|-", unit: "user:lipstick.service", uid: u}, idSystem},
		// boosters: the daemon and what waits in them
		{fp{pid: 3592, ppid: 3572, comm: "booster-generic", cmd: booster + "generic|--systemd", unit: "user:booster-generic.service", uid: u}, idSystem},
		{fp{pid: 4472, ppid: 3592, comm: "booster [generi", cmd: "booster [generic]", area: 53, unit: "user:booster-generic.service", uid: u}, idSystem},
		{fp{pid: 1104, ppid: 3592, comm: "sailfish-qml", cmd: "/usr/bin/sailfish-qml|harbour-plain", unit: "user:booster-generic.service", uid: u}, "s:harbour-plain"},
		{fp{pid: 16860, ppid: 3592, comm: "sailfish-qml", cmd: "/usr/bin/sailfish-qml|sfpulse", unit: "user:booster-generic.service", uid: u}, idSelf},
		{fp{pid: 4430, ppid: 1, comm: "invoker", cmd: "invoker|--type=silica-qt5|/usr/bin/store-client|show", uid: u}, idSystem},
		{fp{pid: 9634, ppid: 1, comm: "booster-silica-", cmd: booster + "silica-qt5|--daemon", uid: u}, idSystem},
		{fp{pid: 3546, ppid: 9634, comm: "Zypp-main", cmd: "/usr/bin/store-client|show", area: boosterAt, uid: u}, "s:store-client"},
		{fp{pid: 36725, ppid: 9634, comm: "jolla-settings", cmd: "/usr/bin/jolla-settings|-prestart", area: boosterAt, uid: u}, "s:jolla-settings"},
		{fp{pid: 3612, ppid: 9634, comm: "connectionagent", cmd: "/usr/bin/connectionagent", area: boosterAt, uid: u}, idSystem},
		// the command line did not fit
		{fp{pid: 3613, ppid: 9634, comm: "harbour-a-rathe", cmd: "/usr/bin/harbour-a-rather-long-name-for-a-program-of-one", area: boosterAt, uid: u}, "s:harbour-a-rather-long-name-for-a-program-of-one"},
		{fp{pid: 3614, ppid: 3592, comm: "harbour-a-rathe", cmd: "/usr/bin/harbour-a-rather-long", uid: u}, idSystem}, // it did fit
		// a sandbox: wrapper, proxy and app are one app
		{fp{pid: 4446, ppid: 1, comm: "firejail", cmd: jail + "/usr/bin/jolla-calculator", uid: u, euid: -1}, "s:jolla-calculator"},
		{fp{pid: 4456, ppid: 4446, comm: "xdg-dbus-proxy", cmd: "/usr/bin/xdg-dbus-proxy|--fd=4|--args=5", uid: u}, "s:jolla-calculator"},
		{fp{pid: 4466, ppid: 4446, comm: "firejail", cmd: jail + "/usr/bin/jolla-calculator", uid: u, euid: -1}, "s:jolla-calculator"},
		{fp{pid: 4535, ppid: 4466, comm: "jolla-calculato", cmd: "/usr/bin/jolla-calculator", uid: u}, "s:jolla-calculator"},
		{fp{pid: 9690, ppid: 1, comm: "firejail", cmd: jail + "/usr/bin/voicecall-ui|-prestart", uid: u, euid: -1}, "s:voicecall-ui"},
		// a sandbox around the booster of one app, which waits
		{fp{pid: 9612, ppid: 1, comm: "firejail", cmd: jail + booster + "browser|--application=sailfish-browser", uid: u, euid: -1}, idSystem},
		{fp{pid: 9664, ppid: 9612, comm: "xdg-dbus-proxy", cmd: "/usr/bin/xdg-dbus-proxy|--fd=4|--args=9", uid: u}, idSystem},
		{fp{pid: 9997, ppid: 9612, comm: "booster-browser", cmd: booster + "browser|--application=sailfish-browser", uid: u}, idSystem},
		{fp{pid: 33723, ppid: 9997, comm: "booster [browse", cmd: "booster [browser]", area: 74, uid: u}, idSystem},
		{fp{pid: 14119, ppid: 9997, comm: "sailfish-browse", cmd: "/usr/bin/sailfish-browser|about:blank", area: 74, uid: u}, "s:sailfish-browser"},
		{fp{pid: 14120, ppid: 14119, comm: "gst-plugin-scan", cmd: "/usr/libexec/gst-plugin-scanner|-l", uid: u}, "s:sailfish-browser"},
		{fp{pid: 9678, ppid: 1, comm: "firejail", cmd: jail + booster + "silica-media|--application=harbour-lens", uid: u, euid: -1}, idSystem},
		{fp{pid: 9993, ppid: 9678, comm: "booster-silica-", cmd: booster + "silica-media|--application=harbour-lens", uid: u}, idSystem},
		{fp{pid: 9995, ppid: 9993, comm: "booster [silica", cmd: "booster [silica-media]", area: 75, uid: u}, idSystem},
		// what came out of an app's own booster is that app, whatever it calls itself
		{fp{pid: 9996, ppid: 9993, comm: "lens", cmd: "lens: viewfinder", area: 75, uid: u}, "s:harbour-lens"},
		// everything in a unit named like an entry
		{fp{pid: 4509, ppid: 3572, comm: "firefox", cmd: "/usr/bin/harbour-web|--class|harbour-web", unit: "user:harbour-web.service", uid: u}, "s:harbour-web"},
		{fp{pid: 4714, ppid: 4509, comm: "Web Content", cmd: "/usr/share/harbour-web/firefox/firefox|-contentproc", unit: "user:harbour-web.service", uid: u}, "s:harbour-web"},
		{fp{pid: 4586, ppid: 3572, comm: "crashhelper", cmd: "/usr/share/harbour-web/firefox/crashhelper|4509", unit: "user:harbour-web.service", uid: u}, "s:harbour-web"},
		{fp{pid: 4087, ppid: 3572, comm: "harbour-tone", cmd: "/usr/bin/harbour-tone", unit: "user:harbour-tone.service", uid: u}, "s:harbour-tone"},
		{fp{pid: 4101, ppid: 4087, comm: "pactl", cmd: "pactl|subscribe", unit: "user:harbour-tone.service", uid: u}, "s:harbour-tone"},
		// scripts
		{fp{pid: 5001, ppid: 3572, comm: "harbour-script", cmd: "/bin/sh|/usr/bin/harbour-script", uid: u}, "s:harbour-script"},
		{fp{pid: 5002, ppid: 5001, comm: "sleep", cmd: "sleep|600", uid: u}, "s:harbour-script"},
		{fp{pid: 5003, ppid: 3572, comm: "python3", cmd: "/usr/bin/python3|-u|/usr/share/harbour-py/main.py", uid: u}, "s:harbour-py"},
		{fp{pid: 5004, ppid: 3572, comm: "python3", cmd: "/usr/bin/python3|-I|/home/user/.local/bin/network-watch", unit: "user:watch.service", uid: u}, idSystem},
		{fp{pid: 5005, ppid: 3572, comm: "python3", cmd: "/usr/bin/python3|/usr/share/another/main.py", uid: u}, idSystem},
		// what runs in the Terminal is the Terminal
		{fp{pid: 6001, ppid: 9572, comm: "fingerterm", cmd: "fingerterm", uid: u}, "s:fingerterm"},
		{fp{pid: 6002, ppid: 6001, comm: "bash", cmd: "/bin/bash", uid: u}, "s:fingerterm"},
		{fp{pid: 6003, ppid: 6002, comm: "vi", cmd: "vi|notes", uid: u}, "s:fingerterm"},
		{fp{pid: 6004, ppid: 6002, comm: "harbour-script", cmd: "/bin/sh|/usr/bin/harbour-script", uid: u}, "s:harbour-script"},
		// Android by the owner of the process
		{fp{pid: 8871, ppid: 1, comm: "init", cmd: "/system/bin/init|second_stage", uid: fakeOffset, android: true}, idAndroidSys},
		{fp{pid: 9245, ppid: 8871, comm: "main", cmd: "zygote64", uid: fakeOffset, android: true}, idAndroidSys},
		{fp{pid: 10776, ppid: 9245, comm: "gle.android.gms", cmd: "com.google.android.gms", uid: fakeOffset + 10036, android: true}, "a:com.google.android.gms"},
		{fp{pid: 9464, ppid: 9245, comm: ".gms.unstable", cmd: "com.google.android.gms.unstable", uid: fakeOffset + 10036, android: true}, "a:com.google.android.gms"},
		{fp{pid: 11149, ppid: 10776, comm: "logcat", cmd: "logcat|-f|/data/x.log", uid: fakeOffset + 10068, android: true}, "a:org.example.watch"},
		{fp{pid: 10322, ppid: 9245, comm: "ndroid.systemui", cmd: "com.android.systemui", uid: fakeOffset + 10002, android: true}, idAndroidSys},
		{fp{pid: 10323, ppid: 9245, comm: "ample.twin.b", cmd: "org.example.twin.b:push", uid: fakeOffset + 10070, android: true}, "a:org.example.twin.b"},
		{fp{pid: 10324, ppid: 9245, comm: "helper", cmd: "helper", uid: fakeOffset + 10070, android: true}, "a:org.example.twin.a"},
		// an isolated process has an owner of its own: its name tells
		{fp{pid: 10325, ppid: 9245, comm: "sandboxed", cmd: "org.example.chat:sandboxed_process0", uid: fakeOffset + 99012, android: true}, "a:org.example.chat"},
		{fp{pid: 10326, ppid: 9245, comm: "other", cmd: "com.android.other:x", uid: fakeOffset + 99013, android: true}, idAndroidSys},
	}
	for _, r := range rows {
		proc.put(r.fp)
	}
	got := tab.groups()
	for i := 0; i < 20; i++ { // the processes come in any order
		tab.cache = map[int]*procEntry{}
		if again := tab.groups(); fmt.Sprint(again) != fmt.Sprint(got) {
			t.Fatal("another scan of the same processes says something else")
		}
	}
	for _, r := range rows {
		if got[r.pid] != r.want {
			t.Errorf("pid %d %q: %s, want %s", r.pid, r.cmd, got[r.pid], r.want)
		}
	}
	for _, pid := range []int{36725, 9690} {
		if !tab.cache[pid].prestart {
			t.Errorf("pid %d: -prestart was not seen", pid)
		}
	}
	// and again without a change
	if again := tab.groups(); fmt.Sprint(again) != fmt.Sprint(got) {
		t.Error("the second scan says something else")
	}
}

// A waiting booster becomes the app in the same process, and the app may take
// another name later.
func TestBoosterBecomesTheApp(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	proc.put(fp{pid: 90, ppid: 1, comm: "booster-silica-", cmd: booster + "silica-qt5|--daemon", uid: fakeUser})
	p := fp{pid: 50, ppid: 90, comm: "booster [silica", cmd: "booster [silica-qt5]", area: boosterAt, uid: fakeUser, start: 7}
	proc.put(p)
	if g := tab.groups()[50]; g != idSystem {
		t.Fatalf("waiting: %s", g)
	}
	for _, comm := range []string{"store-client", "Zypp-main", "QQmlThread"} {
		p.comm, p.cmd = comm, "/usr/bin/store-client|show"
		proc.put(p)
		if g, e := tab.groups()[50], tab.cache[50]; g != "s:store-client" || e.comm != comm {
			t.Errorf("as %s: %s, known as %q", comm, g, e.comm)
		}
	}
}

func TestLookedAtAgain(t *testing.T) {
	ix := phoneIndex(t)
	tab, proc := fakeTable(t, ix)
	want := func(what string, pid int, group string) {
		t.Helper()
		if g := tab.groups()[pid]; g != group {
			t.Errorf("%s: %s, want %s", what, g, group)
		}
	}
	app := fp{pid: 50, ppid: 1, comm: "fingerterm", cmd: "fingerterm", uid: fakeUser, start: 7}
	tool := fp{pid: 51, ppid: 50, comm: "tool", cmd: "tool", uid: fakeUser, start: 8}
	late := fp{pid: 52, ppid: 1, comm: "harbour-late", cmd: "/usr/bin/harbour-late", uid: fakeUser, start: 9}
	proc.put(app, tool, late)
	want("started by an app", 51, "s:fingerterm")
	tool.ppid = 1
	proc.put(tool)
	want("its parent is gone", 51, idSystem)
	app.start, app.cmd = 20, "fingerprintd" // the number used again under the same name
	proc.put(app)
	want("another process with the number", 50, idSystem)

	want("before its entry is there", 52, idSystem)
	ix.putEntry(t, "harbour-late", "harbour-late")
	ix.checked = ix.checked.Add(-1e12)
	want("after the entry came", 52, "s:harbour-late")

	// a zygote's child without a name yet, and its name shortly after
	child := fp{pid: 60, ppid: 1, comm: "main", cmd: "zygote64", uid: fakeOffset, android: true, start: 30}
	proc.put(child)
	want("no name yet", 60, idAndroidSys)
	child.uid, child.cmd = fakeOffset+99001, "org.example.chat:part"
	proc.put(child)
	want("named", 60, "a:org.example.chat")
	// a program that was just replaced has no command line for a moment
	half := fp{pid: 61, ppid: 1, comm: "voicecall-ui", uid: fakeUser, start: 31}
	proc.put(half)
	want("no command line yet", 61, idSystem)
	half.cmd = "/usr/bin/voicecall-ui"
	proc.put(half)
	want("with its command line", 61, "s:voicecall-ui")
}

// The container's numbers are read from the phone, also when they change.
func TestContainerStartsAgainWithOtherNumbers(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	proc.put(fp{pid: 70, ppid: 1, comm: "x", cmd: "odd name", uid: fakeOffset + 10063, android: true})
	if g := tab.groups()[70]; g != "a:org.example.chat" {
		t.Fatalf("before: %s", g)
	}
	proc.gone(70)
	p := fp{pid: 71, ppid: 1, comm: "x", cmd: "odd name", uid: 300000 + 10063, android: true}
	proc.put(p)
	proc.file(71, "uid_map", "0 300000 99999\n")
	tab.scan()
	if g := tab.groups()[71]; g != "a:org.example.chat" {
		t.Errorf("after: %s", g)
	}
	proc.gone(71)
	tab.scan()
	if len(tab.ids) == 0 {
		t.Error("the numbers are forgotten as soon as Android is gone: its last bytes would have no owner")
	}
}

// A scan reads one file per process as long as nothing changes, although
// the kernel's workers change their names all the time.
func TestScanReads(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	n := 0
	put := func(round int) {
		n = 0
		for i := 0; i < 40; i++ {
			proc.put(fp{pid: 100 + i, ppid: 2, comm: fmt.Sprintf("kworker/%d:1-%d", i, round), kernel: true},
				fp{pid: 200 + i, ppid: 1, comm: "daemon", cmd: "/usr/bin/daemon", uid: fakeUser},
				fp{pid: 300 + i, ppid: 200 + i, comm: "child", cmd: "child", uid: fakeUser},
				fp{pid: 400 + i, ppid: 1, comm: "app", cmd: "org.example.chat", uid: fakeOffset + 10063, android: true},
				fp{pid: 500 + i, ppid: 1, comm: "usap64", cmd: "usap64", uid: fakeOffset, android: true})
			n += 5
		}
	}
	for round := 0; round < 8; round++ {
		put(round)
		tab.reads = 0
		tab.scan()
		if round >= 4 && tab.reads != n {
			t.Errorf("scan %d read %d files for %d processes", round, tab.reads, n)
		}
	}
}

// BenchmarkScan is a scan without changes on the machine it runs on.
func BenchmarkScan(b *testing.B) {
	tab := newProcTable(&appIndex{})
	n := len(tab.scan())
	for i := 0; i < 4; i++ {
		tab.scan()
	}
	tab.reads = 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tab.scan()
	}
	b.ReportMetric(float64(tab.reads)/float64(b.N)/float64(n), "reads/process")
}
