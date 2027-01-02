package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// The test program plays the processes that get stopped.
func TestMain(m *testing.M) {
	role := os.Getenv("PULSE_TEST_ROLE")
	if role == "" {
		os.Exit(m.Run())
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	if name := os.Getenv("PULSE_TEST_CHILD"); name != "" { // start a child that does not end with us
		c := exec.Command(filepath.Join(filepath.Dir(os.Args[0]), name))
		c.Env = append(os.Environ(), "PULSE_TEST_CHILD=", "PULSE_TEST_ROLE="+os.Getenv("PULSE_TEST_CHILD_ROLE"))
		c.Stdout = os.Stdout
		if err := c.Start(); err != nil {
			fmt.Println("failed", err)
		}
	}
	fmt.Println(filepath.Base(os.Args[0]), os.Getpid())
	for range term {
		fmt.Println(filepath.Base(os.Args[0]), "asked")
		if role != "stubborn" {
			os.Exit(0)
		}
	}
}

func stopHelper(tab *procTable) *helper {
	return &helper{procs: tab, cpu: newCPUTracker(), pss: &pssCache{m: map[int]pssEntry{}}}
}

// asUser makes the test's own processes the user's. As root they get a user of
// their own, so that root's are somebody else's.
func asUser(t *testing.T) *syscall.SysProcAttr {
	was := userUID
	t.Cleanup(func() { userUID = was })
	if os.Getuid() != 0 {
		userUID = uint32(os.Getuid())
		return nil
	}
	userUID = 4242
	return &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 4242, Gid: 4242}}
}

// startApp runs programs of the test under the given names and returns their
// numbers and what they say.
func startApp(t *testing.T, role, app, child, childRole string) (pids map[string]int, said func() []string) {
	t.Helper()
	attr := asUser(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "pulse") // t.TempDir is closed to other users
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	os.Chmod(dir, 0755)
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{app, child} {
		if n != "" {
			if err := os.WriteFile(filepath.Join(dir, n), b, 0755); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command(filepath.Join(dir, app))
	cmd.Dir = "/"
	cmd.Env = append(os.Environ(), "PULSE_TEST_ROLE="+role, "PULSE_TEST_CHILD="+child, "PULSE_TEST_CHILD_ROLE="+childRole)
	cmd.SysProcAttr = attr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 20)
	go func() {
		in := bufio.NewScanner(out)
		for in.Scan() {
			lines <- in.Text()
		}
		cmd.Wait()
		close(lines)
	}()
	pids = map[string]int{}
	n := 1
	if child != "" {
		n = 2
	}
	for len(pids) < n {
		select {
		case l, ok := <-lines:
			var name string
			var pid int
			if _, err := fmt.Sscan(l, &name, &pid); !ok || err != nil {
				t.Fatalf("the program said %q", l)
			}
			pids[name] = pid
			t.Cleanup(func() { syscall.Kill(pid, syscall.SIGKILL) })
		case <-time.After(20 * time.Second):
			t.Fatal("the program did not start")
		}
	}
	return pids, func() []string { // until all of them ended
		var got []string
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					return got
				}
				got = append(got, l)
			case <-time.After(20 * time.Second):
				t.Fatalf("still running; said %q", got)
			}
		}
	}
}

func demoHelper(t *testing.T) *helper {
	h := stopHelper(newProcTable(testIndex(t, map[string]string{"harbour-demo": "harbour-demo", "harbour-other": "harbour-other"})))
	h.procs.ix.checked = time.Now().Add(time.Hour)
	return h
}

func (h *helper) stop(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopApp(id)
}

// settled waits for the last signal's step, which goes on after the process ended.
func (h *helper) settled() {
	h.mu.Lock()
	defer h.mu.Unlock()
}

func TestStopAppThenWhatItLeaves(t *testing.T) {
	pids, said := startApp(t, "wait", "harbour-demo", "demo-tool", "wait")
	h := demoHelper(t)
	if g := h.procs.groups(); g[pids["demo-tool"]] != "s:harbour-demo" {
		t.Fatalf("the child: %s", g[pids["demo-tool"]])
	}
	if err := h.stop("s:harbour-demo"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(said(), ", "); got != "harbour-demo asked, demo-tool asked" {
		t.Errorf("got %q", got)
	}
	h.settled()
}

func TestStopEndsWhatDoesNotListen(t *testing.T) {
	pids, said := startApp(t, "stubborn", "harbour-demo", "demo-tool", "stubborn")
	h := demoHelper(t)
	was := stopPatience
	stopPatience = 500 * time.Millisecond
	defer func() { stopPatience = was }()
	if err := h.stop("s:harbour-demo"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(said(), ", "); got != "harbour-demo asked, demo-tool asked" {
		t.Errorf("got %q", got)
	}
	h.settled()
	for name, pid := range pids {
		if syscall.Kill(pid, 0) == nil && !strings.Contains(readTrim(fmt.Sprintf("/proc/%d/stat", pid)), ") Z ") {
			t.Errorf("%s is still there", name)
		}
	}
}

// Whose a process is gets decided again right before the signal.
func TestStopDecidesAgain(t *testing.T) {
	_, said := startApp(t, "wait", "harbour-demo", "", "")
	h := demoHelper(t)
	samples := h.procs.scan()
	var tg *target
	for _, p := range samples {
		if p.e.group == "s:harbour-demo" {
			tg = &target{pid: p.pid, start: p.e.start, comm: p.e.comm}
		}
	}
	if tg == nil {
		t.Fatal("not found")
	}
	other := *tg
	other.start++
	if h.send(other, "s:harbour-demo", syscall.SIGTERM) {
		t.Error("another process that got the number was signalled")
	}
	if h.send(*tg, "s:harbour-other", syscall.SIGTERM) {
		t.Error("a process of another app was signalled")
	}
	other = *tg
	other.left, other.alone = true, true
	if h.send(other, "s:harbour-demo", syscall.SIGTERM) {
		t.Error("something left behind that is an app itself was signalled")
	}
	userUID++
	if h.send(*tg, "s:harbour-demo", syscall.SIGTERM) {
		t.Error("somebody else's process was signalled")
	}
	userUID--
	if !h.send(*tg, "s:harbour-demo", syscall.SIGTERM) {
		t.Error("the app was not signalled")
	}
	if got := strings.Join(said(), ", "); got != "harbour-demo asked" {
		t.Errorf("got %q", got)
	}
}

func TestStopNotRunning(t *testing.T) {
	asUser(t)
	if err := demoHelper(t).stop("s:harbour-demo"); err == nil || err.Error() != "not running" {
		t.Errorf("got %v", err)
	}
}

// What the lock says, and what stopping takes.
func TestLocksAndTargets(t *testing.T) {
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	tab, proc := fakeTable(t, phoneIndex(t))
	h := stopHelper(tab)
	const u = fakeUser
	proc.put(
		fp{pid: 10, ppid: 1, comm: "harbour-tone", cmd: "/usr/bin/harbour-tone", unit: "user:harbour-tone.service", uid: u},
		fp{pid: 11, ppid: 10, comm: "pactl", cmd: "pactl|subscribe", unit: "user:harbour-tone.service", uid: u},
		fp{pid: 20, ppid: 1, comm: "firefox", cmd: "/usr/bin/harbour-web", unit: "user:harbour-web.service", uid: u},
		fp{pid: 30, ppid: 1, comm: "voicecall-ui", cmd: "/usr/bin/voicecall-ui|-prestart", uid: u},
		fp{pid: 40, ppid: 1, comm: "sailfish-qml", cmd: "/usr/bin/sailfish-qml|sfpulse", uid: u},
		fp{pid: 50, ppid: 1, comm: "firejail", cmd: jail + "/usr/bin/jolla-calculator", uid: u, euid: -1},
		fp{pid: 51, ppid: 50, comm: "xdg-dbus-proxy", cmd: "xdg-dbus-proxy|--fd=4", uid: u},
		fp{pid: 52, ppid: 50, comm: "jolla-calculato", cmd: "/usr/bin/jolla-calculator", uid: u},
		fp{pid: 60, ppid: 1, comm: "fingerterm", cmd: "fingerterm"}, // root's
		fp{pid: 70, ppid: 1, comm: "lipstick", cmd: "/usr/bin/lipstick", uid: u},
	)
	if err := os.WriteFile(filepath.Join(tab.transient, "harbour-web.service"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	check := func(id string, locked, service bool, units, own, left string) {
		t.Helper()
		samples := h.procs.scan()
		if l, s := h.lock(id); l != locked || s != service {
			t.Errorf("%s: locked %v, service %v", id, l, s)
		}
		p := h.planStop(id, samples)
		pids := func(ts []target) string {
			sort.Slice(ts, func(i, j int) bool { return ts[i].pid < ts[j].pid })
			s := ""
			for _, t := range ts {
				s += fmt.Sprint(t.pid, " ")
			}
			return strings.TrimSpace(s)
		}
		if got := pids(p.units); got != units || pids(p.own) != own || pids(p.left) != left {
			t.Errorf("%s: units %q, own %q, left %q", id, got, pids(p.own), pids(p.left))
		}
	}
	check("s:harbour-tone", true, true, "", "", "")
	check("s:harbour-web", false, false, "20", "", "")
	check("s:voicecall-ui", true, false, "", "", "")
	check(idSelf, true, false, "", "40", "")
	check("s:jolla-calculator", false, false, "", "52", "51")
	check("s:fingerterm", true, false, "", "", "")
	check("s:harbour-lens", false, false, "", "", "") // not running
	check(idHome, true, false, "", "", "")
	for _, id := range []string{"s:harbour-tone", "s:voicecall-ui", idSelf, "s:fingerterm", idHome, idSystem} {
		if err := h.stop(id); err == nil {
			t.Errorf("%s was stopped", id)
		}
	}
	// the app's window is open beside its service: only the window can be stopped
	proc.put(fp{pid: 12, ppid: 1, comm: "sailfish-qml", cmd: "/usr/bin/sailfish-qml|harbour-tone", uid: u})
	check("s:harbour-tone", false, false, "", "12", "")
}

// fakeSystemd takes calls for the user's units.
type fakeSystemd struct{ calls chan string }

func (f fakeSystemd) StopUnit(unit, mode string) (dbus.ObjectPath, *dbus.Error) {
	f.calls <- unit + " " + mode
	return "/job/1", nil
}

func TestStopUnitOfAnApp(t *testing.T) {
	join := testBus(t)
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	sd, calls := join(), make(chan string, 5)
	if err := sd.Export(fakeSystemd{calls}, "/org/freedesktop/systemd1", systemdName+".Manager"); err != nil {
		t.Fatal(err)
	}
	if _, err := sd.RequestName(systemdName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	tab, proc := fakeTable(t, phoneIndex(t))
	h := stopHelper(tab)
	h.sess = join()
	proc.put(fp{pid: 20, ppid: 1, comm: "firefox", cmd: "/usr/bin/harbour-web", unit: "user:harbour-web.service", uid: fakeUser},
		fp{pid: 21, ppid: 20, comm: "firefox", cmd: "firefox|-contentproc", unit: "user:harbour-web.service", uid: fakeUser})
	if err := os.WriteFile(filepath.Join(tab.transient, "harbour-web.service"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := h.stop("s:harbour-web"); err != nil {
		t.Fatal(err)
	}
	samples := h.procs.scan()
	os.Remove(filepath.Join(tab.transient, "harbour-web.service")) // it is an installed one now
	h.mu.Lock()
	if err := h.stopSailfish("s:harbour-web", samples); err == nil {
		t.Error("stopped a unit that is not the app's own any more")
	}
	h.mu.Unlock()
	if got := <-calls; got != "harbour-web.service replace" || len(calls) != 0 {
		t.Errorf("systemd was asked for %q and %d more", got, len(calls))
	}
}
