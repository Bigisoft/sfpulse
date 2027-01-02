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

	dataSettled = 60 // minutes

	idDataRest = "rest" // everything that is no Android app

	linkWifi   = "wifi"
	linkMobile = "mobile"
	linkSkip   = "skip" // inside the phone
	linkGone   = "gone" // ended before anybody explained it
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
	Use map[string]dataUse `json:"use"`           // by group id
	Out int64              `json:"out,omitempty"` // bytes on interfaces that stayed unknown
}

type dataTracker struct {
	dir     string
	last    map[counterKey]int64 // booked so far, of this run's counters
	today   dataDay
	hist    []dataDay
	minutes int // of this day in this run
	dirty   bool
	waiting int64 // bytes on interfaces nobody has explained
	waits   map[counterKey]dataWait
}

// dataWait keeps the screen state of bytes that are not booked yet.
type dataWait struct{ seen, off int64 }

// take marks a counter as booked up to n.
func (t *dataTracker) take(k counterKey, n int64) {
	t.last[k] = n
	delete(t.waits, k)
}

func newDataTracker(dir string) *dataTracker {
	t := &dataTracker{dir: dir, last: map[counterKey]int64{}, waits: map[counterKey]dataWait{}}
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
	if t.today.Day != "" && (len(t.today.Use) > 0 || t.today.Out > 0) {
		t.hist = append(t.hist, t.today)
		t.saveHist()
	}
	t.today, t.minutes = dataDay{Day: day}, 0
	for _, d := range t.hist {
		if d.Day == day {
			t.today = d
		}
	}
	t.hist = withoutDay(t.hist, day)
	t.save()
}

// prune, once a minute, drops the days before the month before. The clock can
// be years off after a start: it waits an hour of a day, and for a day not
// long before this one. Days that have not come yet stay, they are not shown.
func (t *dataTracker) prune() {
	if t.minutes++; t.minutes != dataSettled {
		return
	}
	from, keep, near := monthBefore(t.today.Day), []dataDay{}, false
	for _, d := range t.hist {
		if d.Day >= from {
			keep = append(keep, d)
			near = near || d.Day < t.today.Day
		}
	}
	if near && len(keep) < len(t.hist) {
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
// that time. It returns the bytes booked now by Android app that moved with
// the screen off.
func (t *dataTracker) book(day string, counts map[counterKey]int64, who func(uint32) string, link func(uint32) string, off bool) map[string]int64 {
	if t.today.Day != "" && t.today.Day != day {
		t.settle(counts, who, link)
	}
	t.setDay(day)
	booked := map[string]int64{}
	t.waiting = 0
	for k, n := range counts {
		d := n - t.last[k]
		if d <= 0 {
			continue
		}
		w := t.waits[k]
		if off {
			w.off += n - max(w.seen, t.last[k])
		}
		w.seen = n
		t.waits[k] = w
		id := who(k.uid)
		if id == "" && link(k.ifindex) != linkGone {
			continue
		}
		var u dataUse
		switch link(k.ifindex) {
		case linkWifi:
			u[0] = d
		case linkMobile:
			u[1] = d
		case linkSkip:
			t.take(k, n)
			continue
		case linkGone:
			t.take(k, n)
			t.today.Out += d
			t.dirty = true
			continue
		default:
			t.waiting += d
			continue
		}
		t.take(k, n)
		u[2] = w.off
		if t.today.Use == nil {
			t.today.Use = map[string]dataUse{}
		}
		sum := t.today.Use[id]
		sum.add(u)
		t.today.Use[id] = sum
		t.dirty = true
		if id != idDataRest && w.off > 0 {
			booked[id] += w.off
		}
	}
	return booked
}

type dataApp struct {
	id           string
	today, month dataUse
}

// settle ends the waiting: what nobody has explained by the end of a day or of
// the run is left out of that day.
func (t *dataTracker) settle(counts map[counterKey]int64, who func(uint32) string, link func(uint32) string) {
	for k, n := range counts {
		if d := n - t.last[k]; d > 0 && (link(k.ifindex) == "" || who(k.uid) == "" && link(k.ifindex) != linkSkip) {
			t.take(k, n)
			t.today.Out += d
			t.dirty = true
		}
	}
	t.waiting = 0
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

// parsePackagesList reads Android's list of packages and their user ids, and
// gives the group ids of the apps the user installed, sorted: several packages
// can share one user id.
func parsePackagesList(s string, thirdParty map[string]bool) map[int64][]string {
	out := map[int64][]string{}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || !thirdParty[f[0]] {
			continue
		}
		if uid, err := strconv.ParseInt(f[1], 10, 64); err == nil {
			out[uid] = append(out[uid], "a:"+f[0])
		}
	}
	for _, ids := range out {
		sort.Strings(ids)
	}
	return out
}

type dataWho struct {
	ids  uidMap
	apps map[int64][]string // by the container's user id (appIndex.owners)
	host map[uint32]bool    // the phone's own users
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
	if ids := w.apps[in]; len(ids) > 0 {
		return ids[0]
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

// left is what no app's total holds, of a day and its month: bytes on
// interfaces nobody could explain, such as a tunnel.
func (t *dataTracker) left(day string) (today, month int64) {
	today, month = t.waiting, t.waiting
	for _, d := range append(append([]dataDay(nil), t.hist...), t.today) {
		if len(d.Day) != 10 || len(day) != 10 || d.Day[:7] != day[:7] || d.Day > day {
			continue
		}
		month += d.Out
		if d.Day == day {
			today += d.Out
		}
	}
	return today, month
}

// forget drops what is remembered of counters that were deleted.
func (t *dataTracker) forget(keys []counterKey) {
	for _, k := range keys {
		delete(t.last, k)
		delete(t.waits, k)
	}
}
