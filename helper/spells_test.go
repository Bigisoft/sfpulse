package main

import (
	"reflect"
	"testing"
)

// Processor time stays with the group it was used in when a process changes
// its group between two minutes, none is lost and none counts twice.
func TestTimeStaysWithItsGroup(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	r := &recorder{}
	daemon := fp{pid: 90, ppid: 1, comm: "booster-silica-", cmd: booster + "silica-qt5|--daemon", uid: fakeUser}
	p := fp{pid: 50, ppid: 90, comm: "booster [silica", cmd: "booster [silica-qt5]", area: boosterAt, uid: fakeUser, start: 7, ticks: 100}
	scan := func() []sample { proc.put(daemon, p); return tab.scan() }
	booked := map[string]float64{}
	minute := func(want map[string]float64) {
		t.Helper()
		got, live, all := r.ticksByGroup(scan())
		sum := 0.0
		for id, n := range got {
			if n == 0 {
				delete(got, id)
			}
			booked[id] += n
			sum += n
		}
		if !reflect.DeepEqual(got, want) || sum != all {
			t.Errorf("minute: %v of %v, want %v", got, all, want)
		}
		if !live[tab.cache[50].group] {
			t.Error("its group is not among the running ones")
		}
	}
	minute(map[string]float64{}) // the first look only takes the counts

	p.ticks = 110
	scan() // Pulse is open and looks in between
	p.comm, p.cmd, p.ticks = "store-client", "/usr/bin/store-client|show", 130
	scan()
	p.ticks = 170
	minute(map[string]float64{idSystem: 10, "s:store-client": 60})
	p.ticks = 175
	minute(map[string]float64{"s:store-client": 5})

	// there and back within a minute
	p.ticks = 180
	scan()
	p.comm, p.cmd, p.ticks = "other", "other", 190
	scan()
	p.comm, p.cmd, p.ticks = "store-client", "/usr/bin/store-client|show", 200
	scan()
	p.ticks = 203
	minute(map[string]float64{"s:store-client": 5 + 13, idSystem: 10})

	// a new process that became an app before the first minute saw it
	p = fp{pid: 50, ppid: 90, comm: "booster [silica", cmd: "booster [silica-qt5]", area: boosterAt, uid: fakeUser, start: 99, ticks: 4}
	scan()
	p.comm, p.cmd, p.ticks = "store-client", "/usr/bin/store-client|show", 24
	minute(map[string]float64{idSystem: 4, "s:store-client": 20})
	if booked["s:store-client"]+booked[idSystem] != 103+24 {
		t.Errorf("booked %v of %d", booked, 103+24)
	}
}
