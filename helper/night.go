package main

import (
	"log"
	"math"
	"sort"
	"time"
)

// The night report: what the longest rest around the small hours cost and
// what kept the phone awake.
//
// A rest is a stretch with the screen off. Looking at the phone for a moment
// does not end it: up to nightGlance, or nightBreak when that begins before
// nightTo in the morning. A rest is a night when it has nightMin of screen-off
// time and at least nightCore of it lies between midnight and nightTo.
//
// Everything is measured at the two edges, when the screen goes off and when
// it goes on, so the report never wakes the phone itself. The processor time
// of the apps comes from the recorder's minute, which runs anyway.

const (
	nightFile   = stateDir + "/nights.json"
	nightGlance = 2 * 60
	nightBreak  = 30 * 60
	nightTo     = 6 // o'clock
	nightMin    = 3 * 3600
	nightCore   = 3600
	maxNights   = 60
	nightBars   = 14 // shown, and used for what is usual
	usualFrom   = 3  // nights needed to say what is usual
	busySecs    = 30 // processor time that makes an app worth naming
)

type nightApp struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Icon string  `json:"icon"`
	Kind string  `json:"kind"`
	Secs float64 `json:"secs"`
}

type nightRec struct {
	Start    int64              `json:"start"`
	End      int64              `json:"end"`
	StartPct int                `json:"startPct"`
	EndPct   int                `json:"endPct"`
	Charged  bool               `json:"charged"` // was on the charger, so the loss says nothing
	OffSecs  float64            `json:"offSecs"` // screen off
	Counted  float64            `json:"counted"` // the part of it the kernel's counters are known for
	Slept    float64            `json:"slept"`   // asleep during that part
	Woken    int64              `json:"woken"`   // times
	Blocked  int64              `json:"blocked"` // times sleep did not come about
	Sources  map[string]int64   `json:"sources"` // by the kernel's names (wakeups.go)
	Android  bool               `json:"android"` // Android support was running
	Busy     []nightApp         `json:"busy"`    // set when the night is over
	CPU      map[string]float64 `json:"cpu,omitempty"`
}

type nightStore struct {
	Cur    *nightRec  `json:"cur"` // the rest going on
	Nights []nightRec `json:"nights"`
}

// nightTracker is used under the helper lock.
type nightTracker struct {
	path string
	st   nightStore
	off  bool // the screen is off
	// the last edge to "off" of this run; not kept, as the counters of
	// another run of the service cannot be compared
	offAt int64
	mark  sleepMarks
}

// edge is what is read when the screen goes off or on.
type edge struct {
	at      int64
	pct     int
	charger bool
	marks   sleepMarks
}

func newNightTracker(path string) *nightTracker {
	n := &nightTracker{path: path}
	if err := readJSONFile(path, &n.st); err != nil {
		n.st = nightStore{}
	}
	return n
}

func (n *nightTracker) save() {
	if err := writeJSONAtomic(n.path, &n.st); err != nil {
		log.Printf("nights: %v", err)
	}
}

// coreSecs is how much of a stretch lies between midnight and nightTo, local time.
func coreSecs(from, to int64) int64 {
	var sum int64
	t := time.Unix(from, 0)
	for d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()); d.Unix() < to; d = d.AddDate(0, 0, 1) {
		a, b := d.Unix(), time.Date(d.Year(), d.Month(), d.Day(), nightTo, 0, 0, 0, d.Location()).Unix()
		if a < from {
			a = from
		}
		if b > to {
			b = to
		}
		if b > a {
			sum += b - a
		}
	}
	return sum
}

func (r *nightRec) isNight() bool {
	return r != nil && r.OffSecs >= nightMin && coreSecs(r.Start, r.End) >= nightCore
}

// over tells whether a rest that was interrupted at r.End has ended by now.
func (r *nightRec) over(now int64) bool {
	limit := int64(nightGlance)
	if time.Unix(r.End, 0).Hour() < nightTo {
		limit = nightBreak
	}
	return now-r.End > limit || now < r.End
}

// finish closes the rest going on; a night is kept.
func (n *nightTracker) finish() {
	r := n.st.Cur
	if r == nil {
		return
	}
	n.st.Cur = nil
	if !r.isNight() {
		return
	}
	r.CPU = nil
	n.st.Nights = append(n.st.Nights, *r)
	if len(n.st.Nights) > maxNights {
		n.st.Nights = append([]nightRec(nil), n.st.Nights[len(n.st.Nights)-maxNights:]...)
	}
	n.save()
}

// screenOff begins a rest or goes on with one that was interrupted shortly.
func (n *nightTracker) screenOff(e edge) {
	if n.off {
		return
	}
	n.off, n.offAt, n.mark = true, e.at, e.marks
	if r := n.st.Cur; r != nil {
		if !r.over(e.at) {
			r.Charged = r.Charged || e.charger
			return
		}
		n.finish()
	}
	n.st.Cur = &nightRec{Start: e.at, End: e.at, StartPct: e.pct, EndPct: e.pct, Charged: e.charger,
		Sources: map[string]int64{}, CPU: map[string]float64{}}
}

// screenOn adds the stretch since the screen went off. It returns what the
// kernel counted in it (ok only when known) and whether all of it was off
// the charger as far as the edges tell.
func (n *nightTracker) screenOn(e edge, busy func(map[string]float64) []nightApp) (d sleepMarks, onBattery bool) {
	if !n.off {
		return
	}
	n.off = false
	r := n.st.Cur
	if r == nil || e.at < n.offAt { // the clock was set back
		n.st.Cur = nil
		return
	}
	secs := float64(e.at - n.offAt)
	r.End = e.at
	r.OffSecs += secs
	r.Charged = r.Charged || e.charger || e.pct > r.EndPct && r.EndPct > 0
	r.EndPct = e.pct
	if d = e.marks.since(n.mark); d.ok {
		d.slept = math.Min(d.slept, secs)
		r.Counted += secs
		r.Slept += d.slept
		r.Woken += d.sleeps
		r.Blocked += d.blocked
		for name, c := range d.sources {
			r.Sources[name] += c
		}
	}
	r.Busy = busy(r.CPU)
	if r.isNight() {
		n.save() // a restart of the service must not lose it
	}
	return d, !r.Charged
}

// minute takes in the recorder's minute: processor seconds per app, unless
// the screen was on in it.
func (n *nightTracker) minute(now int64, screenSecs float64, charger, android bool, cpu map[string]float64) {
	r := n.st.Cur
	if r == nil {
		return
	}
	if !n.off {
		if r.over(now) {
			n.finish()
		}
		return
	}
	r.Charged = r.Charged || charger
	r.Android = r.Android || android
	if screenSecs > 0 {
		return
	}
	if r.CPU == nil {
		r.CPU = map[string]float64{}
	}
	for id, s := range cpu {
		if s > 0 {
			r.CPU[id] += s
		}
	}
}

// ---------- reply ----------

type nightJSON struct {
	Start    int64      `json:"start"`
	End      int64      `json:"end"`
	Charged  bool       `json:"charged"`
	Lost     int        `json:"lost"`     // % of the battery
	Rate     float64    `json:"rate"`     // % per hour
	SleptPct float64    `json:"sleptPct"` // -1 when not known
	Woken    int64      `json:"woken"`
	Blocked  int64      `json:"blocked"`
	Android  bool       `json:"android"`
	WokenBy  []wokenRow `json:"wokenBy"`
	Busy     []nightApp `json:"busy"`
}

type nightReply struct {
	OK     bool        `json:"ok"`
	Last   *nightJSON  `json:"last"`   // null without a night that ended lately
	Usual  float64     `json:"usual"`  // % per hour in the nights before it, -1 when not known yet
	Nights []nightJSON `json:"nights"` // the latest ones, newest first, without the lists
}

func (r nightRec) rate() float64 {
	hours := float64(r.End-r.Start) / 3600
	if r.Charged || hours <= 0 {
		return 0
	}
	return math.Max(0, float64(r.StartPct-r.EndPct)) / hours
}

func (r nightRec) reply() nightJSON {
	j := nightJSON{Start: r.Start, End: r.End, Charged: r.Charged, SleptPct: -1, Woken: r.Woken, Blocked: r.Blocked,
		Android: r.Android, WokenBy: wokenBy(r.Sources), Busy: r.Busy}
	if !r.Charged && r.StartPct > r.EndPct {
		j.Lost = r.StartPct - r.EndPct
		j.Rate = round1(r.rate())
	}
	if r.Counted >= 600 {
		j.SleptPct = round1(math.Min(100, r.Slept/r.Counted*100))
	}
	if j.Busy == nil {
		j.Busy = []nightApp{}
	}
	return j
}

func (n *nightTracker) reply(now int64) nightReply {
	all := append([]nightRec(nil), n.st.Nights...)
	if !n.off && n.st.Cur.isNight() {
		all = append(all, *n.st.Cur) // the phone was just picked up
	}
	rep := nightReply{OK: true, Usual: -1, Nights: []nightJSON{}}
	var rates []float64
	for i := len(all) - 1; i >= 0 && len(rep.Nights) < nightBars; i-- {
		j := all[i].reply()
		if len(rep.Nights) == 0 && now-all[i].End < 24*3600 {
			last := j
			rep.Last = &last
		} else if !all[i].Charged {
			rates = append(rates, all[i].rate())
		}
		j.WokenBy, j.Busy = nil, nil
		rep.Nights = append(rep.Nights, j)
	}
	if len(rates) >= usualFrom {
		sort.Float64s(rates)
		rep.Usual = round1((rates[(len(rates)-1)/2] + rates[len(rates)/2]) / 2)
	}
	return rep
}
