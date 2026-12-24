package main

import (
	"math"
	"testing"
)

func testRecorder() *recorder { return &recorder{st: batteryState{Version: 1}} }

func dis(pct int, counter int64) batReading {
	return batReading{status: "Discharging", pct: pct, counter: counter, fullUAh: 3760000}
}

func chg(status string, pct int, counter int64) batReading {
	return batReading{status: status, pct: pct, counter: counter, fullUAh: 3760000}
}

func TestFullChargeRule(t *testing.T) {
	cases := []struct {
		from, to int
		full     bool
		want     bool
	}{
		{50, 95, false, true}, // charged to 90 % or more
		{50, 90, false, true},
		{50, 89, false, false}, // a top-up
		{15, 80, false, true},  // from below 20 % to 80 % or more
		{25, 85, false, false},
		{60, 70, true, true}, // the charger said Full
	}
	for _, c := range cases {
		if got := fullCharge(c.from, c.to, c.full, 0); got != c.want {
			t.Errorf("fullCharge(%d, %d, %v) = %v, want %v", c.from, c.to, c.full, got, c.want)
		}
	}
}

func TestTopUpKeepsThePeriod(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(60, 3000000), 0)
	s := r.st.Cur
	if s == nil || s.Since != 1000 {
		t.Fatal("the first discharge starts a period")
	}
	if got := r.chargeStep(1060, dis(59, 2960000), 60); got != s {
		t.Fatal("a discharge minute is counted in the period")
	}
	if got := r.chargeStep(2000, chg("Charging", 50, 2600000), 50); got != nil {
		t.Fatal("charging minutes are not counted")
	}
	if !s.Charging || s.ChargeStartPct != 50 {
		t.Fatalf("charging marked from 50 %%: charging %v from %d", s.Charging, s.ChargeStartPct)
	}
	r.chargeStep(2600, dis(70, 3300000), 70)
	if r.st.Cur != s || s.Since != 1000 {
		t.Fatal("a top-up to 70 % keeps the period")
	}
	if r.st.Prev != nil {
		t.Fatal("no previous period after a top-up")
	}
	if s.Charging || s.ChargeSecs != 600 {
		t.Fatalf("charging ended after 600 s, got charging %v, %v s", s.Charging, s.ChargeSecs)
	}
	if s.GaugeUsed != 40 {
		t.Fatalf("the gauge drain before the top-up is kept: %v mAh, want 40 (3000 to 2960)", s.GaugeUsed)
	}
	if got := s.onBattery(3600); got != 3600-1000-600 {
		t.Fatalf("time on battery leaves out the charge: %d", got)
	}
}

func TestFullChargeStartsANewPeriod(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(80, 3000000), 0)
	old := r.st.Cur
	old.EstMah = 120
	r.chargeStep(5000, chg("Charging", 40, 1500000), 40)
	r.chargeStep(9000, dis(95, 3600000), 95)
	if r.st.Cur == old || r.st.Cur.Since != 9000 || r.st.Cur.StartPct != 95 {
		t.Fatal("charging to 95 % starts a new period at the unplug")
	}
	if r.st.Prev != old || !old.Ended || old.EndTime != 5000 || old.EndPct != 40 {
		t.Fatalf("the old period ends where charging began: prev %v ended %v at %d, %d %%",
			r.st.Prev == old, old.Ended, old.EndTime, old.EndPct)
	}
}

func TestLowToEightyStartsANewPeriod(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(30, 1100000), 0)
	old := r.st.Cur
	r.chargeStep(5000, chg("Charging", 15, 560000), 15)
	r.chargeStep(9000, dis(82, 3080000), 82)
	if r.st.Cur == old {
		t.Fatal("from 15 % to 82 % is a full charge")
	}
}

func TestFullStatusStartsANewPeriod(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(70, 2600000), 0)
	old := r.st.Cur
	r.chargeStep(2000, chg("Charging", 60, 2250000), 60)
	r.chargeStep(3000, chg("Full", 88, 3300000), 88)
	r.chargeStep(3100, dis(88, 3300000), 88)
	if r.st.Cur == old {
		t.Fatal("the charger reporting Full is a full charge")
	}
}

func TestChargedWhileTheHelperWasOff(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(50, 1880000), 0)
	s := r.st.Cur
	r.chargeStep(1060, dis(49, 1840000), 50)
	r.chargeStep(4000, dis(60, 2250000), 49)
	if r.st.Cur != s {
		t.Fatal("a jump from 49 % to 60 % is a top-up")
	}
	if s.GaugeUsed != 40 {
		t.Fatalf("the drain up to the last count is kept: %v mAh, want 40", s.GaugeUsed)
	}
	r.chargeStep(8000, dis(93, 3500000), 59)
	if r.st.Cur == s {
		t.Fatal("a jump to 93 % is a full charge")
	}
}

func TestOldEndedPeriodCountsAsCharging(t *testing.T) {
	r := testRecorder()
	r.st.Cur = &session{Since: 100, StartPct: 90, StartCounter: 3400000, Ended: true, EndTime: 500,
		EndPct: 30, CurveStep: curveStep0, WinStart: 100, Cons: map[string]*consumerRec{},
		Curve: [][3]float64{{0, 90, 0}, {400, 30, 0}}}
	old := r.st.Cur
	r.chargeStep(900, dis(40, 1500000), 40)
	if r.st.Cur != old || old.Ended || old.Charging {
		t.Fatal("a period ended by the old rule continues after a top-up to 40 %")
	}
	if old.ChargeSecs != 400 {
		t.Fatalf("the time on the charger is left out: %v s", old.ChargeSecs)
	}
}

func TestChargingIsMarkedInTheCurve(t *testing.T) {
	r := testRecorder()
	r.chargeStep(1000, dis(60, 3000000), 0)
	s := r.st.Cur
	r.chargeStep(2000, chg("Charging", 50, 2600000), 50)
	n := len(s.Curve)
	if s.Curve[n-1][2] != 2 || s.Curve[n-1][0] != 1000 || s.Curve[n-1][1] != 50 {
		t.Fatalf("a point marks where charging began: %v", s.Curve[n-1])
	}
	r.chargeStep(2000+curveStep0, chg("Charging", 60, 3000000), 50)
	if p := s.Curve[len(s.Curve)-1]; p[2] != 2 || p[1] != 60 {
		t.Fatalf("the level keeps being drawn while charging: %v", p)
	}
	r.chargeStep(2600+curveStep0, dis(70, 3300000), 70)
	if p := s.Curve[len(s.Curve)-1]; p[2] != 0 || p[1] != 70 {
		t.Fatalf("a point marks the unplug: %v", p)
	}
}

func TestScaleUsesTheGaugeAcrossTopUps(t *testing.T) {
	r := testRecorder()
	s := &session{SegCounter: 3300000, GaugeUsed: 400, EstMah: 500}
	used, factor := r.scale(s, dis(60, 3100000))
	if math.Abs(used-600) > 1e-9 || math.Abs(factor-1.2) > 1e-9 {
		t.Fatalf("400 mAh before the top-up plus 200 after: used %v, factor %v", used, factor)
	}
	s.Charging = true
	used, _ = r.scale(s, chg("Charging", 70, 3500000))
	if math.Abs(used-400) > 1e-9 {
		t.Fatalf("while charging only the drain before it counts: %v", used)
	}
}
