package main

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
)

// What an app started and left behind counts for the app up to then, and a
// number that is used again brings nothing along from the process before.
func TestTimeOfOrphansAndReusedNumbers(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	r := &recorder{}
	minute := func(what string, want map[string]float64, wantAll float64) {
		t.Helper()
		got, _, all := r.ticksByGroup(tab.scan())
		for id, n := range got {
			if n == 0 {
				delete(got, id)
			}
		}
		if !reflect.DeepEqual(got, want) || all != wantAll {
			t.Errorf("%s: %v of %v, want %v of %v", what, got, all, want, wantAll)
		}
	}
	proc.put(fp{pid: 50, ppid: 1, comm: "fingerterm", cmd: "fingerterm", uid: fakeUser, start: 7, ticks: 100})
	c := fp{pid: 51, ppid: 50, comm: "tool", cmd: "tool", uid: fakeUser, start: 8, ticks: 1000}
	proc.put(c)
	minute("first", map[string]float64{}, 0)
	c.ticks = 1100
	proc.put(c)
	tab.scan()
	proc.gone(50)
	c.ppid, c.ticks = 1, 1150
	proc.put(c)
	tab.scan()
	c.ticks = 1200
	proc.put(c)
	minute("orphaned", map[string]float64{"s:fingerterm": 100, idSystem: 100}, 200)

	c.comm, c.cmd, c.ticks = "vi", "vi", 1300
	proc.put(c)
	tab.scan()
	proc.put(fp{pid: 51, ppid: 1, comm: "fingerterm", cmd: "fingerterm", uid: fakeUser, start: 99, ticks: 30})
	minute("used again", map[string]float64{"s:fingerterm": 30}, 30)
}

// Stopping the Terminal stops what was started in it, but no app that was
// started there, nothing of root's and nothing from another login.
func TestStopOfTheTerminal(t *testing.T) {
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	tab, proc := fakeTable(t, phoneIndex(t))
	h := stopHelper(tab)
	const u = fakeUser
	proc.put(userSession...)
	proc.put(
		fp{pid: 6000, ppid: 3572, comm: "booster-silica-", cmd: booster + "silica-qt5|--daemon", uid: u},
		fp{pid: 6001, ppid: 6000, comm: "fingerterm", cmd: "/usr/bin/fingerterm", area: boosterAt, uid: u},
		fp{pid: 6002, ppid: 6001, comm: "bash", cmd: "-bash", uid: u},
		fp{pid: 6003, ppid: 6002, comm: "nohup", cmd: "nohup|rsync|-a|/home|/backup", uid: u},
		fp{pid: 6004, ppid: 6002, comm: "harbour-script", cmd: "/bin/sh|/usr/bin/harbour-script", uid: u},
		fp{pid: 6005, ppid: 6002, comm: "python3", cmd: "python3|/home/user/harbour-script", uid: u}, // another script
		fp{pid: 6006, ppid: 6002, comm: "devel-su", cmd: "devel-su|pkcon|install|x", uid: u, euid: -1},
		fp{pid: 6007, ppid: 6006, comm: "pkcon", cmd: "pkcon|install|x"},
		fp{pid: 7000, ppid: 1, comm: "sshd-session", cmd: "sshd-session: user@notty", uid: u},
		fp{pid: 7001, ppid: 7000, comm: "bash", cmd: "bash|-c|rm x", uid: u},
	)
	p := h.planStop("s:fingerterm", h.procs.scan())
	pids := func(ts []target) []int {
		var out []int
		for _, t := range ts {
			out = append(out, t.pid)
		}
		sort.Ints(out)
		return out
	}
	if got := fmt.Sprint(pids(p.units), pids(p.own), pids(p.left)); got != "[] [6001] [6002 6003 6005]" {
		t.Errorf("to stop: %s", got)
	}
}

// The kernel's workers keep what is known about them under every new name.
func TestKernelThreadsAreNotLookedAtAgain(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	p := fp{pid: 40, ppid: 2, comm: "kworker/0:1", kernel: true}
	proc.put(p)
	tab.scan()
	tab.scan()
	e := tab.cache[40]
	p.comm = "kworker/0:1-events"
	proc.put(p)
	tab.scan()
	if tab.cache[40] != e {
		t.Error("looked at again")
	}
}
