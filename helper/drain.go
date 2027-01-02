package main

import (
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
)

// The drain warning: an app that works unusually much with the screen off,
// or a battery that goes down unusually fast then.
//
// Only minutes with the screen off, on battery and outside a call count. The
// recorder has them anyway, so watching costs nothing extra. They are summed
// up into stretches of drainAppLen (apps) and drainBatLen (battery). What is
// unusual is learned from the highest stretch of each day: what an app, or
// the battery, reached on several of the last days is normal, however quiet
// the rest of the day was, and one bad night is not. Until drainKnown days are
// there a start limit counts that only something really stuck passes.

const (
	drainFile   = stateDir + "/drain.json"
	drainAppLen = 30 * 60
	drainBatLen = 60 * 60
	drainKnown  = 7   // days needed before the learned limits count
	drainDays   = 21  // days remembered
	drainOften  = 0.8 // a value reached on one day in five is normal
	drainForget = 30 * 24 * 3600
	drainFirst  = "2027-01-01" // no day since which apps are told apart is before this

	appStart, appFloor, appStuck = 0.5, 0.2, 0.9  // share of one processor core
	batStart, batFloor, batBad   = 5.0, 3.0, 10.0 // % per hour
	batSleep                     = 3.0            // % the level has to go down more than measured
)

// drainDay is one day of an app or of the battery.
type drainDay struct {
	Day  string  `json:"day"`
	Max  float64 `json:"max"`
	Sum  float64 `json:"sum"`
	Runs int     `json:"runs"`
}

type drainApp struct {
	Days []drainDay `json:"days"`
	Seen int64      `json:"seen"`
}

type drainState struct {
	Off    bool                 `json:"off"` // the switch
	Apps   map[string]*drainApp `json:"apps"`
	Bat    []drainDay           `json:"bat"`    // battery, % per hour
	Warned map[string]string    `json:"warned"` // id ("" is the battery) -> day of the last warning
}

// drainMinute is one interval of the recorder.
type drainMinute struct {
	now      int64
	dt       float64
	screen   float64 // seconds with the screen on
	charging bool
	call     bool
	cpu      map[string]float64 // processor seconds by app, only those a warning makes sense for
	lost     float64            // % of the battery, from the measured current
	gauge    float64            // and as the battery's own level went down
}

// drainSpan sums up minutes until it is long enough.
type drainSpan struct {
	from        int64
	secs        float64
	cpu         map[string]float64
	lost, gauge float64
}

type drainFinding struct {
	id          string  // "" is the battery
	cpu, secs   float64 // processor time in this many seconds
	rate, usual float64 // % per hour; usual 0 when not known yet
	until       int64
}

type drainWatch struct {
	mu       sync.Mutex
	path     string
	st       drainState
	app, bat drainSpan
	since    string // the first day apps were told apart as they are now
	appToday bool   // an app was found in the present battery stretch
}

func newDrainWatch(path string) *drainWatch {
	d := &drainWatch{path: path}
	if err := readJSONFile(path, &d.st); err != nil {
		d.st = drainState{}
	}
	d.since = readTrim(d.sinceFile())
	if d.st.Apps == nil {
		d.st.Apps = map[string]*drainApp{}
	}
	for id, a := range d.st.Apps {
		if a == nil {
			delete(d.st.Apps, id)
		}
	}
	if d.st.Warned == nil {
		d.st.Warned = map[string]string{}
	}
	return d
}

// sinceFile holds the day since. What was learned before is too low for an app
// that had much of its use counted as Sailfish OS. It is a file of its own, so
// that drain.json stays as it was.
func (d *drainWatch) sinceFile() string { return filepath.Join(filepath.Dir(d.path), "drain-since") }

// limit is appLimit, but not below the start limit as long as the days since
// are too few to know better.
func (d *drainWatch) limit(id string, days []drainDay, today string) float64 {
	l := appLimit(id, days, today)
	n := 0
	for _, x := range days {
		if d.since >= drainFirst && x.Day >= d.since && x.Day != today && x.Runs > 0 {
			n++
		}
	}
	if n < drainKnown {
		return math.Max(l, appStart)
	}
	return l
}

func (d *drainWatch) save() {
	if err := writeJSONAtomic(d.path, d.st); err != nil {
		log.Printf("drain: saving: %v", err)
	}
}

func (d *drainWatch) on() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.st.Off
}

func (d *drainWatch) setOn(on bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.st.Off == on {
		d.st.Off = !on
		d.save()
	}
	return !d.st.Off
}

// levelDrop is how many % the battery's own level went down. A level that
// could not be read is 0, which tells nothing.
func levelDrop(last, now int) int {
	if last <= 0 || now <= 0 {
		return 0
	}
	return max(last-now, 0)
}

// add takes a minute in and tells when the stretch is complete. Minutes that
// lie too far apart do not make one stretch.
func (s *drainSpan) add(m drainMinute, length float64) bool {
	if s.secs > 0 && float64(m.now-s.from) > 2*length+m.dt {
		*s = drainSpan{}
	}
	if s.secs == 0 {
		s.from, s.cpu = m.now-int64(m.dt), map[string]float64{}
	}
	s.secs += m.dt
	s.lost += m.lost
	s.gauge += m.gauge
	for id, c := range m.cpu {
		s.cpu[id] += c
	}
	return s.secs >= length
}

// learn adds a stretch to its day.
func learn(days []drainDay, v float64, day string) []drainDay {
	v = math.Round(v*1000) / 1000
	if n := len(days); n == 0 || days[n-1].Day != day {
		days = append(days, drainDay{Day: day})
		if len(days) > drainDays {
			days = append([]drainDay(nil), days[len(days)-drainDays:]...)
		}
	}
	d := &days[len(days)-1]
	d.Max, d.Sum, d.Runs = math.Max(d.Max, v), d.Sum+v, d.Runs+1
	return days
}

// normal gives what is often reached in a day and what is usual, from the
// days before today. ok is false while there are too few of them.
func normal(days []drainDay, today string) (high, usual float64, ok bool) {
	var tops, means []float64
	for _, d := range days {
		if d.Day != today && d.Runs > 0 {
			tops, means = append(tops, d.Max), append(means, d.Sum/float64(d.Runs))
		}
	}
	return percentile(tops, drainOften), percentile(means, 0.5), len(tops) >= drainKnown
}

// appLimit is the share of a core above which an app is unusually busy. One
// that is stuck in a loop uses a whole core.
func appLimit(id string, days []drainDay, today string) float64 {
	high, _, ok := normal(days, today)
	if !ok {
		return appStart
	}
	floor := appFloor
	if id == idAndroidSys { // it works for all Android apps
		floor = appStart
	}
	return clamp(3*high, floor, math.Max(appStuck, 1.2*high))
}

func batLimit(days []drainDay, today string) (limit, usual float64) {
	high, usual, ok := normal(days, today)
	if !ok {
		return batStart, 0
	}
	return clamp(2*high, batFloor, math.Max(batBad, 1.2*high)), usual
}

// minute takes in one interval and returns what the user should know now.
func (d *drainWatch) minute(m drainMinute) []drainFinding {
	d.mu.Lock()
	defer d.mu.Unlock()
	if m.charging || m.call {
		d.app, d.bat, d.appToday = drainSpan{}, drainSpan{}, false
		return nil
	}
	// a long interval was spent asleep; the screen coming on ended it
	asleep := m.dt >= 600 && m.screen <= m.dt/10
	if m.dt <= 0 || m.screen > 0 && !asleep {
		return nil
	}
	var out []drainFinding
	day := localTime(m.now).Format("2006-01-02")
	// new, or the clock was ahead or not set yet; a clock that is not set now tells nothing
	if day >= drainFirst && (d.since < drainFirst || d.since > day) {
		d.since = day
		if err := os.WriteFile(d.sinceFile(), []byte(day+"\n"), 0600); err != nil {
			log.Printf("drain: saving: %v", err)
		}
	}
	found := func(f drainFinding) {
		if !d.st.Off && d.st.Warned[f.id] != day {
			d.st.Warned[f.id] = day
			out = append(out, f)
		}
	}
	done := false
	if d.app.add(m, drainAppLen) {
		s := d.app
		d.app, done = drainSpan{}, true
		for id, cpu := range s.cpu {
			if cpu <= 0 {
				continue
			}
			a := d.st.Apps[id]
			if a == nil {
				a = &drainApp{}
				d.st.Apps[id] = a
			}
			share, limit := cpu/s.secs, d.limit(id, a.Days, day)
			if share >= limit {
				d.appToday = true
				found(drainFinding{id: id, cpu: cpu, secs: s.secs, until: m.now})
			}
			a.Days, a.Seen = learn(a.Days, share, day), m.now
		}
	}
	if d.bat.add(m, drainBatLen) {
		s, explained := d.bat, d.appToday
		d.bat, d.appToday, done = drainSpan{}, false, true
		// The current is only sampled and not known while the phone sleeps. The
		// battery's own level has to agree, and counts when it fell a lot more.
		if s.gauge >= s.lost+batSleep {
			s.lost = s.gauge
		}
		rate := s.lost / s.secs * 3600
		limit, usual := batLimit(d.st.Bat, day)
		if rate >= limit && s.gauge >= s.lost/2 && !explained {
			found(drainFinding{rate: round1(rate), usual: round1(usual), secs: s.secs, until: m.now})
		}
		d.st.Bat = learn(d.st.Bat, rate, day)
	}
	if done {
		for id, a := range d.st.Apps {
			if m.now-a.Seen > drainForget {
				delete(d.st.Apps, id)
				delete(d.st.Warned, id)
			}
		}
		d.save()
	}
	return out
}

// drainText puts a finding in words. The time is in it because the notice
// may be read hours later.
func drainText(f drainFinding, name string) (title, body string) {
	at := localTime(f.until).Format("15:04")
	if f.id == "" {
		title, body = "The battery drains fast", fmt.Sprintf("About %.1f%% per hour with the screen off, until %s.", f.rate, at)
		if f.usual > 0 {
			title = "The battery drains faster than usual"
			body += fmt.Sprintf(" Usual: %.1f%%.", f.usual)
		}
		return title, body + " Tap to look."
	}
	title = name + " is unusually busy"
	body = fmt.Sprintf("%d min of processor time in %d min with the screen off, until %s. Tap to look.",
		int(f.cpu/60), int(math.Round(f.secs/60)), at)
	if f.id == idAndroidSys {
		body += " Restarting Android support can help."
	}
	return title, body
}
