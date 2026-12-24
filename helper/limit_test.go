package main

import (
	"math"
	"testing"
)

// plugged is a reading with a charger connected.
func plugged(status string, pct int, counter int64, limit int) batReading {
	return batReading{status: status, pct: pct, counter: counter, fullUAh: 3760000, online: true, limit: limit, resume: limit - 5}
}

func TestOnCharger(t *testing.T) {
	cases := []struct {
		status string
		online bool
		want   bool
	}{
		{"Discharging", false, false},
		{"Charging", true, true},
		{"Full", true, true},
		{"Not charging", true, true},  // held at the charge limit
		{"Discharging", true, true},   // charger connected, charging paused at the limit
		{"Not charging", false, true}, // as before: anything but Discharging is the charger
	}
	for _, c := range cases {
		if got := onCharger(c.status, c.online); got != c.want {
			t.Errorf("onCharger(%q, %v) = %v, want %v", c.status, c.online, got, c.want)
		}
	}
}

func TestFullChargeWithASystemLimit(t *testing.T) {
	if !fullCharge(50, 80, false, 80) {
		t.Error("charging to an 80 % limit is a full charge")
	}
	if !fullCharge(50, 79, false, 80) {
		t.Error("one point under the limit still counts (the gauge settles there)")
	}
	if fullCharge(50, 70, false, 80) {
		t.Error("70 % with an 80 % limit is a top-up")
	}
	if fullCharge(10, 30, false, 20) {
		t.Error("a limit below 50 % is not trusted as a full charge")
	}
}

func TestAtLimit(t *testing.T) {
	if !atLimit(plugged("Not charging", 90, 0, 90)) {
		t.Error("not charging at 90 % with a 90 % limit is at the limit")
	}
	if !atLimit(plugged("Discharging", 87, 0, 90)) {
		t.Error("drifting down to 87 % while plugged in stays at the limit (resumes at 85)")
	}
	if atLimit(plugged("Charging", 90, 0, 90)) {
		t.Error("still charging is not at the limit")
	}
	if atLimit(plugged("Not charging", 90, 0, 0)) {
		t.Error("no limit configured: not at the limit")
	}
	if atLimit(dis(90, 0)) {
		t.Error("unplugged is never at the limit")
	}
}

func TestPluggedAtTheLimitIsNotOnBattery(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(60, 2200000), 0)
	s := r.st.Cur
	r.chargeStep(2000, plugged("Charging", 50, 1900000, 90), 50)
	if got := r.chargeStep(5000, plugged("Not charging", 90, 3380000, 90), 89); got != nil {
		t.Fatal("a minute held at the limit is counted as battery use")
	}
	if got := r.chargeStep(5060, plugged("Discharging", 89, 3340000, 90), 90); got != nil {
		t.Fatal("a minute plugged in with charging paused is counted as battery use")
	}
	if r.st.Cur != s || !s.Charging {
		t.Fatal("the period must stay on the charger while plugged in")
	}
	r.chargeStep(6000, dis(89, 3340000), 89)
	if r.st.Cur == s {
		t.Fatal("unplugging after reaching the limit is a full charge")
	}
}

func TestLimitBelowNinetyEndsAPeriod(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(60, 2200000), 0)
	s := r.st.Cur
	r.chargeStep(2000, plugged("Charging", 40, 1500000, 80), 40)
	r.chargeStep(5000, plugged("Not charging", 80, 3000000, 80), 80)
	r.chargeStep(6000, dis(80, 3000000), 80)
	if r.st.Cur == s {
		t.Fatal("charged to an 80 % limit: a new period starts")
	}
}

func TestSplitDrainBooksLongGapsToStandby(t *testing.T) {
	// two hours, 60 s awake at 100 mA, the rest asleep at the assumed 8 mA
	sp := splitDrain(100, 60, 7140, 0, 7200, 40, 150, true)
	wantQ := (100*60 + suspendMa*7140) / 3600.0
	if math.Abs(sp.q-wantQ) > 1e-9 {
		t.Fatalf("q = %v, want %v", sp.q, wantQ)
	}
	if sp.rest != 0 || math.Abs(sp.standby-wantQ) > 1e-9 {
		t.Fatalf("a long gap goes to Standby: standby %v rest %v", sp.standby, sp.rest)
	}
	if math.Abs(sp.offQ-wantQ) > 1e-9 || sp.onQ != 0 {
		t.Fatalf("screen-off drain: on %v off %v", sp.onQ, sp.offQ)
	}
	// a normal minute still leaves a rest for the apps
	sp = splitDrain(300, 60, 0, 60, 60, 40, 150, false)
	if sp.rest <= 0 {
		t.Fatalf("a busy screen-on minute leaves something for the apps: %+v", sp)
	}
	if math.Abs(sp.onQ-sp.q) > 1e-9 {
		t.Fatalf("a screen-on minute is all screen-on drain: %+v", sp)
	}
}

func TestDrainRates(t *testing.T) {
	s := &session{OnMah: 376, OnSecs: 7200, OffMah: 37.6, OffTime: 36000}
	on, off := s.rates(1, 3760)
	if math.Abs(on-5) > 1e-9 || math.Abs(off-0.1) > 1e-9 {
		t.Fatalf("5 %%/h with the screen on and 0.1 %%/h off, got %v and %v", on, off)
	}
	s = &session{OnMah: 10, OnSecs: 60}
	if on, _ := s.rates(1, 3760); on != 0 {
		t.Fatal("a minute of screen-on says nothing yet")
	}
}

func TestRecentRate(t *testing.T) {
	r := testRecorder()
	for i := int64(0); i < 30; i++ {
		r.pushRecent(1000+60*i, 2, 60) // 2 mAh a minute = 120 mA
	}
	if ma := r.recentMa(); math.Abs(ma-120) > 1e-9 {
		t.Fatalf("recent rate %v, want 120 mA", ma)
	}
	r.pushRecent(1000+60*90, 1, 60)
	if len(r.recent) != 1 {
		t.Fatalf("minutes older than an hour are dropped, %d left", len(r.recent))
	}
	if ma := r.recentMa(); ma != 0 {
		t.Fatal("one minute is too little to tell")
	}
}

func TestFailDelta(t *testing.T) {
	if d := failDelta(-1, 100); d != 0 {
		t.Error("no baseline yet")
	}
	if d := failDelta(100, 104); d != 4 {
		t.Errorf("4 blocked sleeps, got %d", d)
	}
	if d := failDelta(100, 3); d != 0 {
		t.Error("a counter reset (reboot) adds nothing")
	}
}

func TestSleptShare(t *testing.T) {
	s := &session{Slept: 1800, OffTime: 3600}
	if p := s.sleptPct(); math.Abs(p-50) > 1e-9 {
		t.Fatalf("slept half of the screen-off time: %v", p)
	}
	if p := (&session{Slept: 10, OffTime: 60}).sleptPct(); p != 0 {
		t.Fatal("too little screen-off time to tell")
	}
}

func TestScaleOfAnEndedPeriodUsesTheGauge(t *testing.T) {
	r := testRecorder()
	s := &session{Ended: true, GaugeUsed: 1800, EstMah: 1500}
	used, factor := r.scale(s, dis(50, 0))
	if math.Abs(used-1800) > 1e-9 || math.Abs(factor-1.2) > 1e-9 {
		t.Fatalf("the saved gauge drain scales the previous period: %v, %v", used, factor)
	}
	s = &session{Ended: true, EstMah: 1500}
	if used, factor := r.scale(s, dis(50, 0)); used != 1500 || factor != 1 {
		t.Fatal("an old period without gauge data keeps its estimate")
	}
}

func TestUsbType(t *testing.T) {
	cases := map[string]string{
		"Unknown SDP [DCP] CDP":         "DCP",
		"[Unknown] SDP DCP CDP PD":      "",
		"Unknown SDP DCP CDP [PD_PPS]":  "PD_PPS",
		"":                              "",
	}
	for in, want := range cases {
		if got := parseUsbType(in); got != want {
			t.Errorf("parseUsbType(%q) = %q, want %q", in, got, want)
		}
	}
}
