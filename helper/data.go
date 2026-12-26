package main

import (
	"log"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Data per app: books what the kernel counted (bpf.go) by app, day and kind
// of connection. Only totals are kept, never addresses or names of servers.

const (
	dataTodayFile = "data-today.json" // small, written now and then
	dataHistFile  = "data.json"       // the days before, written once a day

	dataSettled = 60 // readings, about an hour of a phone in use

	idDataRest = "rest" // everything that is no Android app

	linkWifi   = "wifi"
	linkMobile = "mobile"
	linkSkip   = "skip" // inside the phone
	// "" is an interface nobody has explained yet: its bytes wait
)

// dataUse is Wi-Fi, mobile, and how much of both was with the screen off.
type dataUse [3]int64

func (u dataUse) total() int64 { return u[0] + u[1] }

func (u *dataUse) add(v dataUse) {
	for i := range u {
		u[i] += v[i]
	}
}

type dataDay struct {
	Day string             `json:"day"`
	Use map[string]dataUse `json:"use"` // by group id
}

type dataTracker struct {
	dir     string
	last    map[counterKey]int64 // booked so far, of this run's counters
	today   dataDay
	hist    []dataDay
	reads   int // of this day in this run
	dirty   bool
	waiting int64 // bytes on interfaces nobody has explained
}

func newDataTracker(dir string) *dataTracker {
	t := &dataTracker{dir: dir, last: map[counterKey]int64{}}
	_ = readJSONFile(filepath.Join(dir, dataTodayFile), &t.today)
	_ = readJSONFile(filepath.Join(dir, dataHistFile), &t.hist)
	t.hist = withoutDay(t.hist, t.today.Day) // a crash while the day was closed
	return t
}

func (t *dataTracker) save() {
	if err := writeJSONAtomic(filepath.Join(t.dir, dataTodayFile), t.today); err != nil {
		log.Printf("data: %v", err)
		return
	}
	t.dirty = false
}

func withoutDay(days []dataDay, day string) []dataDay {
	out := []dataDay{}
	for _, d := range days {
		if d.Day != day {
			out = append(out, d)
		}
	}
	return out
}

func (t *dataTracker) saveHist() {
	if err := writeJSONAtomic(filepath.Join(t.dir, dataHistFile), t.hist); err != nil {
		log.Printf("data: %v", err)
	}
}

// setDay makes day the present one, which may be one from before when the
// clock was wrong.
func (t *dataTracker) setDay(day string) {
	if t.today.Day == day {
		return
	}
	if t.today.Day != "" && len(t.today.Use) > 0 {
		t.hist = append(t.hist, t.today)
		t.saveHist()
	}
	t.today, t.reads = dataDay{Day: day}, 0
	for _, d := range t.hist {
		if d.Day == day {
			t.today = d
		}
	}
	t.hist = withoutDay(t.hist, day)
	t.save()
}

// prune drops the days before the month before, and days that have not come
// yet. Only after a while in a day: right after a start the clock can be
// years off, and everything would be gone.
func (t *dataTracker) prune() {
	if t.reads++; t.reads != dataSettled {
		return
	}
	from, keep := monthBefore(t.today.Day), []dataDay{}
	for _, d := range t.hist {
		if d.Day >= from && d.Day < t.today.Day {
			keep = append(keep, d)
		}
	}
	if len(keep) < len(t.hist) {
		t.hist = keep
		t.saveHist()
	}
}

// monthBefore is the first day of the month before a day ("2026-03-10").
func monthBefore(day string) string {
	if len(day) != 10 {
		return ""
	}
	y, _ := strconv.Atoi(day[:4])
	m, _ := strconv.Atoi(day[5:7])
	if m--; m < 1 {
		y, m = y-1, 12
	}
	return strconv.Itoa(y) + "-" + string([]byte{'0' + byte(m/10), '0' + byte(m%10)}) + "-01"
}

// book adds what was counted since the last call. who names the app of a user
// id and link the kind of an interface; off is whether the screen was off in
// that time. It returns the bytes booked now by Android app.
func (t *dataTracker) book(day string, counts map[counterKey]int64, who func(uint32) string, link func(uint32) string, off bool) map[string]int64 {
	t.setDay(day)
	t.prune()
	booked := map[string]int64{}
	t.waiting = 0
	for k, n := range counts {
		d := n - t.last[k]
		if d <= 0 {
			continue
		}
		id := who(k.uid)
		if id == "" {
			continue
		}
		var u dataUse
		switch link(k.ifindex) {
		case linkWifi:
			u[0] = d
		case linkMobile:
			u[1] = d
		case linkSkip:
			t.last[k] = n
			continue
		default:
			t.waiting += d
			continue
		}
		t.last[k] = n
		if off {
			u[2] = d
		}
		if t.today.Use == nil {
			t.today.Use = map[string]dataUse{}
		}
		sum := t.today.Use[id]
		sum.add(u)
		t.today.Use[id] = sum
		t.dirty = true
		if id != idDataRest {
			booked[id] += d
		}
	}
	return booked
}

type dataApp struct {
	id           string
	today, month dataUse
}

// apps lists the use of a day and its month, biggest first, the rest last.
func (t *dataTracker) apps(day string) []dataApp {
	m := map[string]*dataApp{}
	get := func(id string) *dataApp {
		if m[id] == nil {
			m[id] = &dataApp{id: id}
		}
		return m[id]
	}
	for _, d := range append(append([]dataDay(nil), t.hist...), t.today) {
		if len(d.Day) != 10 || len(day) != 10 || d.Day[:7] != day[:7] || d.Day > day {
			continue
		}
		for id, u := range d.Use {
			a := get(id)
			a.month.add(u)
			if d.Day == day {
				a.today.add(u)
			}
		}
	}
	out := make([]dataApp, 0, len(m))
	for _, a := range m {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.id == idDataRest) != (b.id == idDataRest) {
			return b.id == idDataRest
		}
		if a.month.total() != b.month.total() {
			return a.month.total() > b.month.total()
		}
		return a.id < b.id
	})
	return out
}

// ---------- whose user id is it ----------

// uidMap is how the user ids inside the Android container map to the phone's.
type uidMap []struct{ in, out, count int64 }

// parseUidMap reads /proc/PID/uid_map. Single ids are left out: the container
// shares the user's own that way.
func parseUidMap(s string) uidMap {
	var m uidMap
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) != 3 {
			continue
		}
		in, e1 := strconv.ParseInt(f[0], 10, 64)
		out, e2 := strconv.ParseInt(f[1], 10, 64)
		n, e3 := strconv.ParseInt(f[2], 10, 64)
		if e1 != nil || e2 != nil || e3 != nil || n < 2 || in == out {
			continue
		}
		m = append(m, struct{ in, out, count int64 }{in, out, n})
	}
	return m
}

// inside gives the container's number of a user id, -1 for one outside it.
func (m uidMap) inside(uid uint32) int64 {
	for _, r := range m {
		if d := int64(uid) - r.out; d >= 0 && d < r.count {
			return r.in + d
		}
	}
	return -1
}

// parsePackagesList reads Android's list of packages and their user ids. Of
// packages that share one an app the user installed gives the name.
func parsePackagesList(s string, thirdParty map[string]bool) map[int64]string {
	out := map[int64]string{}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || !thirdParty[f[0]] {
			continue
		}
		uid, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		if id := "a:" + f[0]; out[uid] == "" || id < out[uid] {
			out[uid] = id
		}
	}
	return out
}

type dataWho struct {
	ids  uidMap
	apps map[int64]string // by the container's user id
	host map[uint32]bool  // the phone's own users
}

// who names the group of a user id. Android's own services, which also load
// things for apps (downloads, look-ups of names), are the Android system. As
// long as the container's numbers are not known "" is the answer for ids
// nobody on the phone has: their bytes wait.
func (w dataWho) who(uid uint32) string {
	in := w.ids.inside(uid)
	if in < 0 {
		if len(w.ids) == 0 && !w.host[uid] {
			return ""
		}
		return idDataRest
	}
	if id := w.apps[in]; id != "" {
		return id
	}
	return idAndroidSys
}

// since is the first day of the month of a day that has a count.
func (t *dataTracker) since(day string) string {
	first := ""
	for _, d := range append(append([]dataDay(nil), t.hist...), t.today) {
		if len(d.Day) == 10 && len(day) == 10 && d.Day[:7] == day[:7] && len(d.Use) > 0 && (first == "" || d.Day < first) {
			first = d.Day
		}
	}
	return first
}

// parsePasswd lists the user ids of the phone's own users.
func parsePasswd(s string) map[uint32]bool {
	out := map[uint32]bool{65534: true} // what the kernel says for "nobody's"
	for _, l := range strings.Split(s, "\n") {
		if f := strings.Split(l, ":"); len(f) > 3 {
			if uid, err := strconv.ParseUint(f[2], 10, 32); err == nil {
				out[uint32(uid)] = true
			}
		}
	}
	return out
}
