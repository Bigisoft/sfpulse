package main

// Battery health: what the fuel gauge reports now (health, full charge
// capacity against the design capacity, charge cycles, temperature, voltage)
// plus a small history, one entry per day, so wear can be followed over
// months. The gauge only ever gives today's values.

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"
)

const healthFile = stateDir + "/health.json"

type healthDay struct {
	Day     string `json:"day"` // YYYY-MM-DD
	FullMah int    `json:"fullMah"`
	Cycles  int    `json:"cycles"`
}

type healthStore struct {
	mu   sync.Mutex
	Days []healthDay `json:"days"`
}

type healthNow struct {
	Health      string
	FullMah     int
	DesignMah   int
	Cycles      int
	TempC       float64
	VoltageMv   int
	Technology  string
	CapacityPct float64
}

func readHealthNow() healthNow {
	var n healthNow
	n.Health = readTrim(batDir + "/health")
	n.Technology = readTrim(batDir + "/technology")
	if v, ok := readInt64(batDir + "/charge_full"); ok {
		n.FullMah = int(v / 1000)
	}
	if v, ok := readInt64(batDir + "/charge_full_design"); ok {
		n.DesignMah = int(v / 1000)
	}
	if v, ok := readInt64(batDir + "/cycle_count"); ok {
		n.Cycles = int(v)
	}
	if v, ok := readInt64(batDir + "/temp"); ok {
		n.TempC = float64(v) / 10
	}
	if v, ok := readInt64(batDir + "/voltage_now"); ok {
		n.VoltageMv = int(v / 1000)
	}
	if n.DesignMah > 0 && n.FullMah > 0 {
		n.CapacityPct = round1(float64(n.FullMah) * 100 / float64(n.DesignMah))
	}
	return n
}

func newHealthStore() *healthStore {
	s := &healthStore{}
	if b, err := os.ReadFile(healthFile); err == nil {
		_ = json.Unmarshal(b, s)
	}
	return s
}

// record adds today's entry once per day (a later reading the same day
// replaces it). Kept for 5 years.
func (s *healthStore) record() {
	n := readHealthNow()
	if n.FullMah <= 0 {
		return
	}
	day := time.Now().Format("2006-01-02")
	s.mu.Lock()
	defer s.mu.Unlock()
	e := healthDay{Day: day, FullMah: n.FullMah, Cycles: n.Cycles}
	if k := len(s.Days); k > 0 && s.Days[k-1].Day == day {
		if s.Days[k-1] == e {
			return
		}
		s.Days[k-1] = e
	} else {
		s.Days = append(s.Days, e)
	}
	if len(s.Days) > 5*366 {
		s.Days = s.Days[len(s.Days)-5*366:]
	}
	if err := writeJSONAtomic(healthFile, s); err != nil {
		log.Printf("health: %v", err)
	}
}

func (s *healthStore) loop() {
	for {
		s.record()
		time.Sleep(time.Hour)
	}
}

type healthJSON struct {
	OK          bool        `json:"ok"`
	Health      string      `json:"health"`
	CapacityPct float64     `json:"capacityPct"`
	FullMah     int         `json:"fullMah"`
	DesignMah   int         `json:"designMah"`
	Cycles      int         `json:"cycles"`
	TempC       float64     `json:"tempC"`
	VoltageMv   int         `json:"voltageMv"`
	Technology  string      `json:"technology"`
	Learned     bool        `json:"learned"` // false while the gauge still reports exactly the design capacity
	Changed     bool        `json:"changed"` // the history has a curve to draw (wearChanged)
	Since       string      `json:"since"`   // first day in the history
	History     []healthDay `json:"history"`
}

func (s *healthStore) reply() healthJSON {
	n := readHealthNow()
	s.mu.Lock()
	hist := append([]healthDay{}, s.Days...)
	s.mu.Unlock()
	r := healthJSON{OK: n.FullMah > 0, Health: n.Health, CapacityPct: n.CapacityPct, FullMah: n.FullMah,
		DesignMah: n.DesignMah, Cycles: n.Cycles, TempC: n.TempC, VoltageMv: n.VoltageMv,
		Technology: n.Technology, Learned: n.FullMah != n.DesignMah, History: hist}
	if len(hist) > 0 {
		r.Since = hist[0].Day
	}
	r.Changed = wearChanged(hist, n.DesignMah)
	return r
}

// wearChanged tells whether the saved days make a wear curve worth drawing:
// two days or more, and at least one off the design capacity. While the
// gauge still reports the factory figure every day, the curve would only lie
// on the top line.
func wearChanged(hist []healthDay, designMah int) bool {
	if len(hist) < 2 {
		return false
	}
	for _, d := range hist {
		if d.FullMah > 0 && d.FullMah != designMah {
			return true
		}
	}
	return false
}
