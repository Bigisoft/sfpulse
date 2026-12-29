package main

import (
	"math"
	"os"
	"sort"
	"sync/atomic"
	"time"
)

// The night report's side towards the rest of the helper (night.go does the counting).

// Go reads the time zone once per run. The phone travels, so it is read again
// with each edge.
var zone atomic.Pointer[time.Location]

func refreshZone() {
	b, err := os.ReadFile("/etc/localtime")
	if err != nil {
		return
	}
	if l, err := time.LoadLocationFromTZData("Local", b); err == nil {
		zone.Store(l)
	}
}

func localTime(at int64) time.Time {
	if l := zone.Load(); l != nil {
		return time.Unix(at, 0).In(l)
	}
	return time.Unix(at, 0)
}

func readEdge(at int64) edge {
	refreshZone()
	e := edge{at: at, pct: -1, marks: readSleepMarks()}
	if v, ok := readInt64(batDir + "/capacity"); ok {
		e.pct = int(v)
	}
	status := readTrim(batDir + "/status")
	e.charger = onCharger(status, readChargers(powerSupplyDir).online)
	return e
}

// busiest names the three apps that used the most processor time.
func (h *helper) busiest(cpu map[string]float64) []nightApp {
	out := []nightApp{}
	for id, s := range cpu {
		if s >= busySecs && id != idSelf {
			m := h.procs.ix.meta(id)
			out = append(out, nightApp{ID: id, Name: m.Name, Icon: m.Icon, Kind: m.Kind, Secs: math.Round(s)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Secs != out[j].Secs {
			return out[i].Secs > out[j].Secs
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// screenEdge is called for every change of the screen, outside the helper
// lock: reading takes a moment.
func (h *helper) screenEdge(on bool, at int64) {
	h.mu.Lock()
	skip := h.night.off != on
	h.mu.Unlock()
	if skip { // dimmed and lit again, not a change for us
		return
	}
	e := readEdge(at)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.readData(on) // the screen was off until now when it goes on
	if r := h.night.st.Cur; r != nil && on {
		r.Loads = h.loads(r.Data)
	}
	if !on {
		h.night.screenOff(e)
		return
	}
	d, onBattery := h.night.screenOn(e, h.busiest)
	if s := h.bat.st.Cur; d.ok && onBattery && s != nil && !s.Ended && !s.Charging {
		if s.Woken == nil {
			s.Woken = map[string]int64{}
		}
		for name, c := range d.sources {
			s.Woken[name] += c
		}
	}
}
