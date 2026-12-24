package main

// History: one record per day and one per charge, so a later version can
// show the last weeks. It cannot be filled in afterwards, so it is recorded
// from now on even though the app only shows a short list yet. Kept small:
// at most maxHistDays days and maxHistCharges charges in history.json, a
// few hundred bytes each. The day and the charge in progress live in
// battery.json (batteryState.Today and .Charge).

import (
	"log"
	"math"
	"sort"
	"time"
)

const (
	historyFile    = stateDir + "/history.json"
	maxHistDays    = 400
	maxHistCharges = 400
	hotBatteryC    = 40 // battery temperatures above this age it faster
	highChargePct  = 90 // and so does sitting above this level
)

type dayUse struct {
	ID  string  `json:"id"`
	Mah float64 `json:"mah"`
}

type dayRec struct {
	Day        string             `json:"day"`        // YYYY-MM-DD, local time
	ScreenOn   float64            `json:"screenOn"`   // seconds
	UsedMah    float64            `json:"usedMah"`    // estimate, on battery
	ChargeSecs float64            `json:"chargeSecs"` // time on the charger
	MaxTempC   float64            `json:"maxTempC"`   // battery
	HotSecs    float64            `json:"hotSecs"`    // battery above 40 °C
	HighSecs   float64            `json:"highSecs"`   // level above 90 %
	Top        []dayUse           `json:"top"`        // the five biggest users, set when the day closes
	Use        map[string]float64 `json:"use,omitempty"`
}

type chargeRec struct {
	Start     int64   `json:"start"`
	End       int64   `json:"end"`
	FromPct   int     `json:"fromPct"`
	ToPct     int     `json:"toPct"`
	PeakW     float64 `json:"peakW"`
	PeakTempC float64 `json:"peakTempC"`
	Type      string  `json:"type"` // charger type (usb_type), "" when unknown
}

type historyStore struct {
	Days    []dayRec    `json:"days"`
	Charges []chargeRec `json:"charges"`
}

func (h *historyStore) addDay(d dayRec) {
	h.Days = append(h.Days, d)
	if len(h.Days) > maxHistDays {
		h.Days = append([]dayRec(nil), h.Days[len(h.Days)-maxHistDays:]...)
	}
}

func (h *historyStore) addCharge(c chargeRec) {
	h.Charges = append(h.Charges, c)
	if len(h.Charges) > maxHistCharges {
		h.Charges = append([]chargeRec(nil), h.Charges[len(h.Charges)-maxHistCharges:]...)
	}
}

// close sets the top users and drops the per-app map.
func (d *dayRec) close() {
	d.Top = []dayUse{}
	for id, mah := range d.Use {
		if mah >= 0.05 {
			d.Top = append(d.Top, dayUse{ID: id, Mah: round1(mah)})
		}
	}
	sort.Slice(d.Top, func(i, j int) bool {
		if d.Top[i].Mah != d.Top[j].Mah {
			return d.Top[i].Mah > d.Top[j].Mah
		}
		return d.Top[i].ID < d.Top[j].ID
	})
	if len(d.Top) > 5 {
		d.Top = d.Top[:5]
	}
	d.Use = nil
	d.UsedMah = round1(d.UsedMah)
}

// dayStep adds one interval to today's record. When the day has changed it
// returns the closed record of the day before.
func (r *recorder) dayStep(now time.Time, dt, screenSecs, q, tempC float64, pct int, charging bool, use map[string]float64) *dayRec {
	day := now.Format("2006-01-02")
	var closed *dayRec
	if t := r.st.Today; t != nil && t.Day != day {
		t.close()
		closed = t
		r.st.Today = nil
	}
	t := r.st.Today
	if t == nil {
		t = &dayRec{Day: day}
		r.st.Today = t
	}
	t.ScreenOn += screenSecs
	if charging {
		t.ChargeSecs += dt
	} else {
		t.UsedMah += q
	}
	if tempC > t.MaxTempC {
		t.MaxTempC = tempC
	}
	if tempC > hotBatteryC {
		t.HotSecs += dt
	}
	if pct > highChargePct {
		t.HighSecs += dt
	}
	if len(use) > 0 && t.Use == nil {
		t.Use = map[string]float64{}
	}
	for id, v := range use {
		t.Use[id] += v
	}
	return closed
}

// recordDay is dayStep with a battery reading; a closed day goes to the
// history file.
func (r *recorder) recordDay(now time.Time, dt, screenSecs, q float64, b batReading, charging bool, use map[string]float64) {
	if closed := r.dayStep(now, dt, screenSecs, q, float64(b.tempDC)/10, b.pct, charging, use); closed != nil {
		r.history().addDay(*closed)
		r.saveHistory()
	}
}

// chargeTrack follows a charge; it returns the finished record at the unplug.
func (r *recorder) chargeTrack(now int64, b batReading, charging bool) *chargeRec {
	c := r.st.Charge
	if !charging {
		if c == nil {
			return nil
		}
		r.st.Charge = nil
		c.End = now
		if c.End-c.Start < 60 && c.ToPct <= c.FromPct {
			return nil // a blip, not a charge
		}
		return c
	}
	if c == nil {
		c = &chargeRec{Start: now, FromPct: b.pct, ToPct: b.pct}
		r.st.Charge = c
	}
	if b.pct > c.ToPct {
		c.ToPct = b.pct
	}
	if b.currentA > 0 && b.voltUV > 0 {
		w := math.Round(float64(b.voltUV)/1e6*float64(b.currentA)/1e6*10) / 10
		if w > c.PeakW {
			c.PeakW = w
		}
	}
	if t := float64(b.tempDC) / 10; t > c.PeakTempC {
		c.PeakTempC = t
	}
	if b.usbType != "" {
		c.Type = b.usbType
	}
	return nil
}

func (r *recorder) history() *historyStore {
	if r.hist == nil {
		r.hist = &historyStore{}
		if err := readJSONFile(historyFile, r.hist); err != nil {
			r.hist = &historyStore{}
		}
	}
	return r.hist
}

func (r *recorder) saveHistory() {
	if err := writeJSONAtomic(historyFile, r.history()); err != nil {
		log.Printf("history: %v", err)
	}
}

// ---------- reply ----------

type dayUseJSON struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	Mah  float64 `json:"mah"`
}

type dayJSON struct {
	Day        string       `json:"day"`
	ScreenOn   int64        `json:"screenOn"`
	UsedMah    int64        `json:"usedMah"`
	ChargeSecs int64        `json:"chargeSecs"`
	MaxTempC   float64      `json:"maxTempC"`
	HotSecs    int64        `json:"hotSecs"`
	HighSecs   int64        `json:"highSecs"`
	Top        []dayUseJSON `json:"top"`
}

type historyJSON struct {
	OK      bool        `json:"ok"`
	Days    []dayJSON   `json:"days"`    // newest first, today included
	Charges []chargeRec `json:"charges"` // newest first
}

func (h *helper) historyReply() historyJSON {
	r := h.bat
	hist := r.history()
	rep := historyJSON{OK: true, Days: []dayJSON{}, Charges: []chargeRec{}}
	conv := func(d dayRec) dayJSON {
		j := dayJSON{Day: d.Day, ScreenOn: int64(d.ScreenOn), UsedMah: int64(math.Round(d.UsedMah)),
			ChargeSecs: int64(d.ChargeSecs), MaxTempC: round1(d.MaxTempC), HotSecs: int64(d.HotSecs),
			HighSecs: int64(d.HighSecs), Top: []dayUseJSON{}}
		for _, u := range d.Top {
			j.Top = append(j.Top, dayUseJSON{ID: u.ID, Name: h.procs.ix.meta(u.ID).Name, Mah: u.Mah})
		}
		return j
	}
	if t := r.st.Today; t != nil {
		c := *t
		c.Use = map[string]float64{}
		for k, v := range t.Use {
			c.Use[k] = v
		}
		c.close()
		rep.Days = append(rep.Days, conv(c))
	}
	for i := len(hist.Days) - 1; i >= 0 && len(rep.Days) < 60; i-- {
		rep.Days = append(rep.Days, conv(hist.Days[i]))
	}
	for i := len(hist.Charges) - 1; i >= 0 && len(rep.Charges) < 60; i-- {
		rep.Charges = append(rep.Charges, hist.Charges[i])
	}
	return rep
}
