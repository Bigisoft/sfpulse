package main

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

// Battery levels of Bluetooth devices: what is known about each device and
// when the user gets a notice. The values come from btwatch.go (BlueZ)
// and, for left and right, from btparts.go; the notices go out through btnotify.go; nothing here talks to a bus.
//
//   - A device that connects gets a passing banner with its level, if a level
//     comes within btWait. A device that was connected before the service
//     started gets none.
//   - A low level gets one kept notice at 20% and one at 10%, each once until
//     the level was above 30% again; that is remembered in btFile, so neither
//     a reconnect nor a restart repeats it. While it is there the notice
//     always shows the present level, and it goes away when the level is no
//     longer low or no longer known.
//   - During a call nothing is shown: a banner is dropped, a low notice waits
//     for the end of the call.
//
// A level only counts while the device is connected and is forgotten when it
// disconnects, so an old value is never taken for the present one. What stays
// in btFile is the last level with the time it was last true, for the list on
// the Battery tab, where it is shown with its age (reply).

const (
	btFile   = stateDir + "/bluetooth.json"
	btWait   = 10 // seconds after connecting in which a level still gets a banner
	btLow    = 20
	btEmpty  = 10
	btRearm  = 30
	btMaxLen = 60             // of a device name, in characters
	btKeep   = 90 * 24 * 3600 // seconds a device that stays away is remembered
	btAway   = 3              // devices that are away in the list, the latest ones
)

// btLevels holds one value for the whole device, or one each for left, right
// and case. nil is "not known".
type btLevels struct {
	Level *int `json:"level,omitempty"`
	Left  *int `json:"left,omitempty"`
	Right *int `json:"right,omitempty"`
	Case  *int `json:"case,omitempty"`
}

func pct(v int) *int { return &v }

// checked drops values that are no percentage.
func (l btLevels) checked() btLevels {
	for _, p := range []**int{&l.Level, &l.Left, &l.Right, &l.Case} {
		if *p != nil && (**p < 0 || **p > 100) {
			*p = nil
		}
	}
	return l
}

func (l btLevels) split() bool { return l.Left != nil || l.Right != nil || l.Case != nil }

// text is "80%" or "left 80%, right 75%, case 40%", "" when nothing is known.
// The parts say more than the one value, so they come first.
func (l btLevels) text() string {
	if !l.split() {
		if l.Level == nil {
			return ""
		}
		return fmt.Sprintf("%d%%", *l.Level)
	}
	var out []string
	add := func(name string, v *int) {
		if v != nil {
			out = append(out, fmt.Sprintf("%s %d%%", name, *v))
		}
	}
	add("left", l.Left)
	add("right", l.Right)
	add("case", l.Case)
	return strings.Join(out, ", ")
}

// lowest is the level that counts for the notices and, when one side is
// lower, its name. The case never counts.
func (l btLevels) lowest() (level int, side string, ok bool) {
	switch {
	case l.Left != nil && l.Right != nil:
		if *l.Left < *l.Right {
			return *l.Left, "left", true
		}
		if *l.Right < *l.Left {
			return *l.Right, "right", true
		}
		return *l.Left, "", true
	case l.Left != nil:
		return *l.Left, "left", true
	case l.Right != nil:
		return *l.Right, "right", true
	case l.Level != nil:
		return *l.Level, "", true
	}
	return 0, "", false
}

// highest is the best level of the device, without the case; -1 for none.
func (l btLevels) highest() int {
	h := -1
	for _, v := range []*int{l.Left, l.Right} {
		if v != nil && *v > h {
			h = *v
		}
	}
	if h < 0 && l.Level != nil {
		h = *l.Level
	}
	return h
}

// btNotifier shows the notices in the user's session. Both calls fail while
// there is no session.
type btNotifier interface {
	// banner shows a passing banner that leaves nothing behind.
	banner(text string) error
	// notice shows or, with an id, changes a kept notice; popup also shows it
	// as a banner.
	notice(id uint32, summary, body string, popup bool) (uint32, error)
	closeNotice(id uint32)
}

// btRecord is what is kept of a device across disconnects and restarts.
type btRecord struct {
	Warned int `json:"warned,omitempty"` // last notice since the level was above 30%: 20 or 10
	// the same while left and right are shown: when their reading gets too old
	// and the one value is back, that one says nothing about the lower side
	WarnedParts int  `json:"warnedParts,omitempty"`
	Open        bool `json:"open,omitempty"` // the user has not dismissed it
	// the last level, for a paired device, and when it was last known to be true
	Levels *btLevels `json:"levels,omitempty"`
	Seen   int64     `json:"seen,omitempty"`
	Reader *btReads  `json:"reader,omitempty"` // of left and right, see btparts.go
}

type btState struct {
	NoticesOff bool                 `json:"noticesOff"`
	Devices    map[string]*btRecord `json:"devices"` // by address
	LeftRight  bool                 `json:"leftRight,omitempty"`
	Visit      *btVisit             `json:"visit,omitempty"` // under way, or cut off by a crash
}

type btDevice struct {
	addr, name string
	paired     bool
	worn       bool // headphones or a headset
	connected  bool
	since      int64    // when it connected
	waiting    bool     // its connect banner is still due
	turn       int      // counts its connections
	known      bool     // has had a level in this connection
	levels     btLevels // what counts now: parts while they are fresh, else single
	single     btLevels // from BlueZ
	parts      btLevels // from btparts.go
	partsAt    int64
	notice     uint32 // the kept notice now shown
	shown      string // and its text
}

type btTracker struct {
	mu     sync.Mutex
	file   string
	now    func() int64
	out    btNotifier // nil while there is no session
	inCall bool
	call   atomic.Bool // inCall for others: mu can be held while the home screen answers
	st     btState
	dirty  bool
	devs   map[string]*btDevice                    // by object path
	hidden map[string]bool                         // object paths that are only the reader's own link
	halt   atomic.Pointer[context.CancelCauseFunc] // ends the visit under way, nil without one
	turns  int
}

func newBtTracker(file string) *btTracker {
	t := &btTracker{file: file, now: func() int64 { return time.Now().Unix() }, devs: map[string]*btDevice{}, hidden: map[string]bool{}}
	t.load()
	return t
}

// load reads what was kept.
func (t *btTracker) load() {
	if err := readJSONFile(t.file, &t.st); err != nil {
		t.st = btState{}
	}
	if t.st.Devices == nil {
		t.st.Devices = map[string]*btRecord{}
	}
	for a, r := range t.st.Devices {
		if r == nil {
			delete(t.st.Devices, a)
		} else if r.Seen == 0 {
			r.Seen = t.now()
		}
	}
	t.cutOff()
	t.prune()
}

// prune forgets devices that were away for a long time.
func (t *btTracker) prune() {
	here := map[string]bool{}
	for _, d := range t.devs {
		here[d.addr] = here[d.addr] || d.connected
	}
	for a, r := range t.st.Devices {
		if !here[a] && t.now()-r.Seen > btKeep {
			delete(t.st.Devices, a)
			t.dirty = true
		}
	}
}

// cleanName makes a device's own name safe to show: one line, not endless,
// and without "<" it cannot become rich text.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '<' {
			return '\u2039'
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	r := []rune(strings.TrimSpace(s))
	if len(r) > btMaxLen {
		r = append(r[:btMaxLen-1], '\u2026')
	}
	if len(r) == 0 {
		return "Bluetooth device"
	}
	return string(r)
}

// do runs one change under the lock and saves when something kept changed.
func (t *btTracker) do(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f()
	t.save()
}

func (t *btTracker) save() {
	t.prune()
	if !t.dirty {
		return
	}
	for a, r := range t.st.Devices {
		if r.Levels == nil && r.Warned == 0 && r.WarnedParts == 0 && !r.Open && r.Reader == nil {
			delete(t.st.Devices, a)
		}
	}
	if err := writeJSONAtomic(t.file, t.st); err != nil {
		log.Printf("bluetooth: saving: %v", err)
		return
	}
	t.dirty = false
}

func (t *btTracker) record(d *btDevice) *btRecord {
	r := t.st.Devices[d.addr]
	if r == nil {
		r = &btRecord{Seen: t.now()}
		t.st.Devices[d.addr] = r
	}
	return r
}

// warned is the last low notice that counts for what is shown now.
func (r *btRecord) warned(parts bool) *int {
	if parts {
		return &r.WarnedParts
	}
	return &r.Warned
}

func (t *btTracker) setOpen(d *btDevice, open bool) {
	if r := t.record(d); r.Open != open {
		r.Open = open
		t.dirty = true
	}
}

// rearm lets a low level give its notices again.
func (t *btTracker) rearm(d *btDevice) {
	if w := t.record(d).warned(d.levels.split()); *w != 0 {
		*w = 0
		t.dirty = true
	}
	t.setOpen(d, false)
}

// setWarned notes a low notice for both kinds of level, so that a change from
// one to the other does not repeat it.
func (t *btTracker) setWarned(d *btDevice, step int) {
	r := t.record(d)
	for _, w := range []*int{&r.Warned, &r.WarnedParts} {
		if *w == 0 || step < *w {
			*w = step
			t.dirty = true
		}
	}
	t.setOpen(d, true)
}

// btFacts is what BlueZ said about a device; nil is "not mentioned".
type btFacts struct {
	addr, name        *string
	paired, connected *bool
	worn              *bool // headphones or a headset
}

// snapshot replaces everything by what BlueZ knows now. Connected devices in
// it were connected before we looked: no banner for them.
func (t *btTracker) snapshot(devs map[string]btFacts, levels map[string]btLevels) {
	t.do(func() {
		for path := range t.devs {
			if _, ok := devs[path]; !ok {
				t.drop(path)
			}
		}
		for path, f := range devs {
			t.apply(path, f, false)
			if d := t.devs[path]; d != nil && d.connected {
				d.single = levels[path].checked()
				t.refresh(d)
			}
		}
	})
}

// device takes in what BlueZ says about a device.
func (t *btTracker) device(path string, f btFacts) {
	t.do(func() { t.apply(path, f, true) })
}

func (t *btTracker) apply(path string, f btFacts, live bool) {
	if t.hidden[path] {
		return
	}
	d := t.devs[path]
	if d == nil {
		if f.addr == nil { // a change of something never announced
			return
		}
		d = &btDevice{addr: *f.addr}
		t.devs[path] = d
	}
	if f.addr != nil && *f.addr != d.addr {
		// pairing told the real address of a device that used a passing one
		if r := t.st.Devices[d.addr]; r != nil {
			t.st.Devices[*f.addr] = r
			delete(t.st.Devices, d.addr)
			t.dirty = true
		}
		d.addr = *f.addr
	}
	if f.name != nil {
		d.name = cleanName(*f.name)
	}
	if f.worn != nil {
		d.worn = *f.worn
	}
	if f.paired != nil {
		d.paired = *f.paired
	}
	if f.connected != nil && *f.connected != d.connected {
		t.lastSeen(d)
		d.connected = *f.connected
		d.levels, d.single, d.parts = btLevels{}, btLevels{}, btLevels{}
		t.turns++
		d.turn, d.known = t.turns, false
		d.waiting = d.connected && live
		d.since = t.now()
		if live || !d.connected {
			t.withdraw(d) // a notice of the time before is over
		}
	}
	t.check(d)
}

// setLevels takes in the present level or levels of a device. Values for a
// device that is not connected are old ones.
func (t *btTracker) setLevels(path string, l btLevels) {
	t.do(func() {
		if d := t.devs[path]; d != nil && d.connected {
			d.single = l.checked()
			t.refresh(d)
		}
	})
}

// refresh works out what counts now and brings the notices in line with it.
func (t *btTracker) refresh(d *btDevice) {
	l := t.present(d)
	if l.text() == "" {
		t.lastSeen(d)
	}
	d.levels = l
	t.check(d)
}

// lastSeen notes that the level of a device was true until now.
func (t *btTracker) lastSeen(d *btDevice) {
	if r := t.st.Devices[d.addr]; r != nil && r.Levels != nil && d.connected && d.levels.text() != "" {
		r.Seen = t.now()
		t.dirty = true
	}
}

// remember keeps the present level of a device the user has paired.
func (t *btTracker) remember(d *btDevice) {
	if !d.connected || !d.paired || d.levels.text() == "" {
		return
	}
	r := t.record(d)
	if !d.known {
		// more than when it was last here: it was charged, so a side may warn
		// again. The one value alone cannot tell that later on.
		d.known = true
		if r.WarnedParts != 0 && r.Levels != nil && d.levels.highest() > r.Levels.highest()+10 {
			r.WarnedParts = 0
			t.dirty = true
		}
	}
	if r.Levels == nil || r.Levels.text() != d.levels.text() {
		l := d.levels
		r.Levels, r.Seen = &l, t.now()
		t.dirty = true
	}
}

// remove takes out a device BlueZ no longer has. With forget nothing is kept
// of it either: the user has removed the pairing.
func (t *btTracker) remove(path string, forget bool) {
	t.do(func() {
		d := t.devs[path]
		t.drop(path)
		delete(t.hidden, path)
		if d != nil && forget && t.st.Devices[d.addr] != nil {
			delete(t.st.Devices, d.addr)
			t.dirty = true
		}
	})
}

// remembers tells whether anything is kept of a device.
func (t *btTracker) remembers(path string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	d := t.devs[path]
	return d != nil && t.st.Devices[d.addr] != nil
}

type btRow struct {
	Name      string `json:"name"`
	Text      string `json:"text"` // "80%" or "left 80%, right 75%, case 40%"
	Connected bool   `json:"connected"`
	Low       int    `json:"low"`  // the lowest of an earbud or the device, -1 when not known
	Left      int    `json:"left"` // each -1 when not known
	Right     int    `json:"right"`
	Box       int    `json:"box"`  // the case
	Note      string `json:"note"` // left and right are no longer read: "paused", "stopped", "none"
	Ago       int64  `json:"ago"`  // seconds since the level was last true, 0 while connected
}

func newBtRow(name string, l btLevels) btRow {
	or := func(v *int) int {
		if v == nil {
			return -1
		}
		return *v
	}
	row := btRow{Name: name, Text: l.text(), Low: -1, Left: or(l.Left), Right: or(l.Right), Box: or(l.Case)}
	if low, _, ok := l.lowest(); ok {
		row.Low = low
	}
	return row
}

type btReply struct {
	OK      bool    `json:"ok"`
	Devices []btRow `json:"devices"`
}

// reply lists the connected devices with a level and the paired ones that are
// away with their last level. The addresses stay here. A connected device
// without a level is left out: its last one would look like the present one.
func (t *btTracker) reply() btReply {
	t.mu.Lock()
	defer t.mu.Unlock()
	var here, away []btRow
	for _, d := range t.devs {
		if d.connected {
			if text := d.levels.text(); text != "" {
				row := newBtRow(d.name, d.levels)
				row.Connected = true
				if r := t.st.Devices[d.addr]; r != nil && t.st.LeftRight {
					row.Note = r.Reader.note(t.now(), d.worn)
				}
				here = append(here, row)
			}
			continue
		}
		r := t.st.Devices[d.addr]
		if !d.paired || r == nil || r.Levels == nil {
			continue
		}
		ago := t.now() - r.Seen
		if ago > btKeep {
			continue
		}
		if ago < 0 { // the clock was changed
			ago = 0
		}
		row := newBtRow(d.name, *r.Levels)
		row.Ago = ago
		away = append(away, row)
	}
	sort.Slice(here, func(i, j int) bool { return here[i].Name < here[j].Name })
	sort.Slice(away, func(i, j int) bool {
		if away[i].Ago != away[j].Ago {
			return away[i].Ago < away[j].Ago
		}
		return away[i].Name < away[j].Name
	})
	if len(away) > btAway {
		away = away[:btAway]
	}
	return btReply{OK: true, Devices: append(append([]btRow{}, here...), away...)}
}

func (t *btTracker) drop(path string) {
	if d := t.devs[path]; d != nil {
		t.lastSeen(d)
		t.withdraw(d)
		delete(t.devs, path)
	}
}

func (t *btTracker) setCall(on bool) {
	t.call.Store(on)
	if on {
		t.interrupt(errSound) // must not wait for the home screen either
	}
	t.do(func() {
		t.inCall = on
		t.checkAll()
	})
}

// calling tells whether a phone call is going on. It never waits.
func (t *btTracker) calling() bool { return t.call.Load() }

// setNotifier is called when the user's session comes (n) and goes (nil).
// The session side has cleared the notices of an earlier run by then.
func (t *btTracker) setNotifier(n btNotifier) {
	t.do(func() {
		t.out = n
		for _, d := range t.devs {
			d.notice, d.shown = 0, ""
		}
		t.checkAll()
	})
}

// dropNotifier is setNotifier(nil) for the session side that is ending; a
// newer one that has taken over stays.
func (t *btTracker) dropNotifier(n btNotifier) {
	t.do(func() {
		if t.out != n {
			return
		}
		t.out = nil
		for _, d := range t.devs {
			d.notice, d.shown = 0, ""
		}
	})
}

// dismissed is told of every notice that was closed by the user.
func (t *btTracker) dismissed(id uint32) {
	t.do(func() {
		for _, d := range t.devs {
			if id != 0 && d.notice == id {
				d.notice, d.shown = 0, ""
				t.setOpen(d, false)
			}
		}
	})
}

// stop takes the notices away, as nobody keeps them right any more. They come
// back, without a banner, if the service starts again.
func (t *btTracker) stop() {
	t.do(func() {
		for _, d := range t.devs {
			t.lastSeen(d)
			if d.notice != 0 && t.out != nil {
				t.out.closeNotice(d.notice)
			}
			d.notice, d.shown = 0, ""
		}
		t.out = nil
	})
}

func (t *btTracker) noticesOn() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.st.NoticesOff
}

func (t *btTracker) setNotices(on bool) bool {
	t.do(func() {
		if t.st.NoticesOff == on {
			t.st.NoticesOff = !on
			t.dirty = true
		}
		if !on {
			for _, d := range t.devs {
				t.withdraw(d)
				d.waiting = false
			}
		}
		t.checkAll()
	})
	return t.noticesOn()
}

func (t *btTracker) withdraw(d *btDevice) {
	if d.notice != 0 && t.out != nil {
		t.out.closeNotice(d.notice)
	}
	d.notice, d.shown = 0, ""
	if t.st.Devices[d.addr] != nil {
		t.setOpen(d, false)
	}
}

func (t *btTracker) checkAll() {
	for _, d := range t.devs {
		t.check(d)
	}
}

// check brings the notices of one device in line with what is known now.
func (t *btTracker) check(d *btDevice) {
	t.remember(d)
	low, side, known := d.levels.lowest()
	if !d.connected || !known {
		// not withdrawn for a device the snapshot has not given a level yet:
		// its record says whether the notice is to come back
		if d.notice != 0 {
			t.withdraw(d)
		}
		return
	}
	if low > btRearm {
		t.rearm(d)
	}
	if !d.paired {
		return
	}
	bannered := false
	if d.waiting {
		d.waiting = false
		waited := t.now() - d.since
		if waited >= 0 && waited <= btWait && t.out != nil && !t.inCall && !t.st.NoticesOff {
			if err := t.out.banner(d.name + " connected - " + d.levels.text()); err != nil {
				log.Printf("bluetooth: banner: %v", err)
			} else {
				bannered = true
			}
		}
	}
	if low > btLow {
		t.withdraw(d)
		return
	}
	if t.out == nil || t.st.NoticesOff {
		return
	}
	step, body := btLow, ""
	if low <= btEmpty {
		step, body = btEmpty, "Charge it soon."
	}
	name := d.name
	if side != "" {
		name += ", " + side
	}
	summary := fmt.Sprintf("%s: %d%% battery left", name, low)
	r := t.record(d)
	warned := *r.warned(d.levels.split())
	due := warned == 0 || step < warned
	switch {
	case due && !t.inCall:
		// the connect banner has just said the level: then without a second one
		t.show(d, summary, body, !bannered, step)
	case d.notice != 0 && d.shown != summary+body, d.notice == 0 && r.Open && !due:
		t.show(d, summary, body, false, warned)
	}
}

func (t *btTracker) show(d *btDevice, summary, body string, popup bool, warned int) {
	id, err := t.out.notice(d.notice, summary, body, popup)
	if err != nil {
		log.Printf("bluetooth: notice: %v", err)
		return
	}
	d.notice, d.shown = id, summary+body
	t.setWarned(d, warned)
}
