package main

import (
	"fmt"
	"log"
	"math"
	"sync"
)

// The drain warning: an app that works unusually much with the screen off,
// or a battery that goes down unusually fast then.
//
// Only minutes with the screen off, on battery and outside a call count. The
// recorder has them anyway, so watching costs nothing extra. They are summed
// up into stretches of drainAppLen (apps) and drainBatLen (battery). What is
// unusual is learned: each app's own share of the processor in its earlier
// stretches, and the battery's own rates. Until drainKnown of them are there
// a start limit counts that only something really stuck passes.
//
// Of the stretches over the limit only one a day is learned, and as if it was
// at the limit: one bad night does not become normal, but a change that stays
// does after some days.

const (
	drainFile   = stateDir + "/drain.json"
	drainAppLen = 30 * 60
	drainBatLen = 60 * 60
	drainKnown  = 20 // stretches needed before the learned limits count
	drainRing   = 96 // stretches remembered
	drainForget = 30 * 24 * 3600

	appStart, appFloor, appStuck = 0.5, 0.2, 0.9 // share of one processor core
	batStart, batFloor           = 5.0, 3.0      // % per hour
)

type drainApp struct {
	Normal []float64 `json:"normal"`
	Seen   int64     `json:"seen"`
}

type drainState struct {
	Off    bool                 `json:"off"` // the switch
	Apps   map[string]*drainApp `json:"apps"`
	Rates  []float64            `json:"rates"`  // battery, % per hour
	Warned map[string]string    `json:"warned"` // id ("" is the battery) -> day of the last warning
	Over   map[string]string    `json:"over"`   // the same -> day the last stretch over the limit was learned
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
	appToday bool // an app was found in the present battery stretch
}

func newDrainWatch(path string) *drainWatch {
	d := &drainWatch{path: path}
	if err := readJSONFile(path, &d.st); err != nil {
		d.st = drainState{}
	}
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
	if d.st.Over == nil {
		d.st.Over = map[string]string{}
	}
	return d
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

func (d *drainWatch) learn(ring []float64, v, limit float64, id, day string) []float64 {
	if v >= limit {
		if d.st.Over[id] == day {
			return ring
		}
		d.st.Over[id] = day
	}
	ring = append(ring, math.Round(math.Min(v, limit)*1000)/1000)
	if len(ring) > drainRing {
		ring = append([]float64(nil), ring[len(ring)-drainRing:]...)
	}
	return ring
}

// limit is the share of a core above which an app is unusually busy.
func (a *drainApp) limit() float64 {
	if len(a.Normal) < drainKnown {
		return appStart
	}
	high := percentile(a.Normal, 0.95)
	return clamp(4*high, appFloor, math.Max(appStuck, 1.5*high))
}

func (d *drainWatch) batLimit() (limit, usual float64) {
	if len(d.st.Rates) < drainKnown {
		return batStart, 0
	}
	return math.Max(batFloor, 3*percentile(d.st.Rates, 0.9)), percentile(d.st.Rates, 0.5)
}

// minute takes in one interval and returns what the user should know now.
func (d *drainWatch) minute(m drainMinute) []drainFinding {
	d.mu.Lock()
	defer d.mu.Unlock()
	if m.charging || m.call {
		d.app, d.bat, d.appToday = drainSpan{}, drainSpan{}, false
		return nil
	}
	if m.screen > 0 || m.dt <= 0 {
		return nil
	}
	var out []drainFinding
	day := localTime(m.now).Format("2006-01-02")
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
			share, limit := cpu/s.secs, a.limit()
			if share >= limit {
				d.appToday = true
				found(drainFinding{id: id, cpu: cpu, secs: s.secs, until: m.now})
			}
			a.Normal, a.Seen = d.learn(a.Normal, share, limit, id, day), m.now
		}
	}
	if d.bat.add(m, drainBatLen) {
		s, explained := d.bat, d.appToday
		d.bat, d.appToday, done = drainSpan{}, false, true
		rate := s.lost / s.secs * 3600
		limit, usual := d.batLimit()
		// the current is only sampled; the battery's own level has to agree
		if rate >= limit && s.gauge >= s.lost/2 && !explained {
			found(drainFinding{rate: round1(rate), usual: round1(usual), secs: s.secs, until: m.now})
		}
		d.st.Rates = d.learn(d.st.Rates, rate, limit, "", day)
	}
	if done {
		for id, a := range d.st.Apps {
			if m.now-a.Seen > drainForget {
				delete(d.st.Apps, id)
				delete(d.st.Warned, id)
				delete(d.st.Over, id)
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
