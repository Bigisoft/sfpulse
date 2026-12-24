package main

import (
	"testing"
	"time"
)

func TestDayRecordRollsOver(t *testing.T) {
	r := testRecorder()
	day1 := time.Date(2026, 12, 24, 23, 58, 0, 0, time.Local)
	r.dayStep(day1, 60, 60, 1.5, 41, 95, false, map[string]float64{"a:x": 1, "s:y": 0.5})
	r.dayStep(day1.Add(time.Minute), 60, 0, 0.5, 38, 94, false, map[string]float64{"a:x": 0.2})
	if r.st.Today == nil || r.st.Today.Day != "2026-12-24" {
		t.Fatalf("today: %+v", r.st.Today)
	}
	closed := r.dayStep(day1.Add(3*time.Minute), 60, 0, 0.1, 30, 93, true, nil)
	if closed == nil || closed.Day != "2026-12-24" {
		t.Fatal("the first minute of a new day closes the old one")
	}
	if closed.ScreenOn != 60 || closed.UsedMah != 2 || closed.MaxTempC != 41 || closed.HotSecs != 60 || closed.HighSecs != 120 {
		t.Fatalf("closed day: %+v", closed)
	}
	if len(closed.Top) != 2 || closed.Top[0].ID != "a:x" || closed.Top[0].Mah != 1.2 {
		t.Fatalf("top users: %+v", closed.Top)
	}
	if closed.Use != nil {
		t.Fatal("the per-app map is not kept in a closed day")
	}
	if r.st.Today.Day != "2026-12-25" || r.st.Today.ChargeSecs != 60 {
		t.Fatalf("new day: %+v", r.st.Today)
	}
}

func TestChargeRecord(t *testing.T) {
	r := testRecorder()
	b := plugged("Charging", 40, 0, 90)
	b.voltUV, b.currentA, b.tempDC = 4000000, 2000000, 380
	if c := r.chargeTrack(1000, b, true); c != nil {
		t.Fatal("nothing closed at the plug-in")
	}
	b.pct, b.voltUV, b.currentA, b.tempDC = 70, 4200000, 1000000, 410
	r.chargeTrack(2000, b, true)
	c := r.chargeTrack(3000, dis(70, 0), false)
	if c == nil {
		t.Fatal("unplugging closes the charge")
	}
	if c.Start != 1000 || c.End != 3000 || c.FromPct != 40 || c.ToPct != 70 || c.PeakW != 8 || c.PeakTempC != 41 {
		t.Fatalf("charge: %+v", c)
	}
	if r.st.Charge != nil {
		t.Fatal("no open charge after the unplug")
	}
}

func TestHistoryIsBounded(t *testing.T) {
	var h historyStore
	for i := 0; i < maxHistDays+10; i++ {
		h.addDay(dayRec{Day: "d"})
	}
	for i := 0; i < maxHistCharges+10; i++ {
		h.addCharge(chargeRec{Start: int64(i)})
	}
	if len(h.Days) != maxHistDays || len(h.Charges) != maxHistCharges {
		t.Fatalf("kept %d days and %d charges", len(h.Days), len(h.Charges))
	}
	if h.Charges[0].Start != 10 {
		t.Fatal("the oldest entries go first")
	}
}
