package main

import (
	"log"
	"math"
	"sort"
	"strings"
	"time"
)

// idTail is the part of a group id after its "a:" / "s:" / "sys:" prefix.
func idTail(id string) string {
	if i := strings.IndexByte(id, ':'); i >= 0 {
		return id[i+1:]
	}
	return id
}

const (
	batDir      = "/sys/class/power_supply/battery"
	batteryFile = stateDir + "/battery.json"

	curveStep0   = 300 // seconds between chart points at first
	maxCurve     = 240 // points; past this the step doubles
	defaultBase  = 40  // mA, standby before anything was learned
	defaultScrMa = 150 // mA on top of standby with the screen on
	suspendMa    = 8   // mA assumed while the phone sleeps (no samples then)
	maxSamples   = 240
)

type consumerRec struct {
	Mah float64 `json:"mah"`
	Fg  float64 `json:"fg"`
	Bg  float64 `json:"bg"`
	CPU float64 `json:"cpu"`
	// name and icon at the time, for apps that are gone by now
	Kind string `json:"kind"`
	Name string `json:"name"`
	Icon string `json:"icon"`
}

type session struct {
	Since        int64                   `json:"since"`
	StartPct     int                     `json:"startPct"`
	StartCounter int64                   `json:"startCounter"` // uAh
	Ended        bool                    `json:"ended"`
	EndTime      int64                   `json:"endTime"`
	EndPct       int                     `json:"endPct"`
	EstMah       float64                 `json:"estMah"` // sum of the per-minute estimates
	ScreenOn     float64                 `json:"screenOn"`
	Curve        [][3]float64            `json:"curve"`
	CurveStep    int64                   `json:"curveStep"`
	WinStart     int64                   `json:"winStart"`
	WinScreen    float64                 `json:"winScreen"`
	Cons         map[string]*consumerRec `json:"cons"`

	// A period runs from one full charge to the next (fullCharge). A top-up
	// in between is marked here and in the curve (third value 2).
	Charging       bool    `json:"charging"`
	ChargeStart    int64   `json:"chargeStart"`
	ChargeStartPct int     `json:"chargeStartPct"`
	ChargeFull     bool    `json:"chargeFull"` // the charger said Full during this charge
	ChargeSecs     float64 `json:"chargeSecs"` // time on the charger in earlier top-ups
	GaugeUsed      float64 `json:"gaugeUsed"`  // mAh the gauge counted down before the current stretch
	SegCounter     int64   `json:"segCounter"` // uAh at the start of the current discharge stretch
	LastCounter    int64   `json:"lastCounter"`
}

type batteryState struct {
	Version  int       `json:"version"`
	Cur      *session  `json:"cur"`
	Prev     *session  `json:"prev"`
	OffMa    []float64 `json:"offMa"`    // screen-off minutes: average current
	OnExtra  []float64 `json:"onExtra"`  // screen-on minutes: current above standby
	LastTime int64     `json:"lastTime"` // wall clock of the last sample
	LastPct  int       `json:"lastPct"`
}

// recorder samples the battery once a minute and splits the drain.
type recorder struct {
	st        batteryState
	dirty     bool
	lastSave  time.Time
	prevTicks map[int]cpuMark
	prevMono  time.Time // monotonic time of the last minute sample (does not run in suspend)
	curSum    float64   // current samples (mA, positive = drain) since the last minute sample
	curN      int
	screen    screenTracker
	last      batReading // the last full reading (once a minute)
}

// screenTracker integrates screen-on time from mce's display signals.
type screenTracker struct {
	on      bool
	since   int64   // wall clock of the last change or fold
	onAccum float64 // screen-on seconds since the last fold
}

func (s *screenTracker) set(on bool, now int64) {
	s.fold(now)
	s.on = on
}

func (s *screenTracker) fold(now int64) {
	if s.on && now > s.since {
		s.onAccum += float64(now - s.since)
	}
	s.since = now
}

// take returns the screen-on seconds since the previous take.
func (s *screenTracker) take(now int64) float64 {
	s.fold(now)
	v := s.onAccum
	s.onAccum = 0
	return v
}

func newRecorder() *recorder {
	r := &recorder{}
	if err := readJSONFile(batteryFile, &r.st); err != nil {
		r.st = batteryState{Version: 1}
	}
	for _, s := range []*session{r.st.Cur, r.st.Prev} {
		if s != nil && s.Cons == nil {
			s.Cons = map[string]*consumerRec{}
		}
	}
	return r
}

func (r *recorder) save() {
	if err := writeJSONAtomic(batteryFile, &r.st); err != nil {
		log.Printf("save: %v", err)
		return
	}
	r.dirty = false
	r.lastSave = time.Now()
}

type batReading struct {
	status   string
	pct      int
	currentA int64 // uA, negative = discharging
	counter  int64 // uAh
	fullUAh  int64
}

// readBattery reads every value. The fuel gauge is slow on this phone
// (charge_counter blocks for about 1.5 s, capacity about 0.2 s), so this is
// done once a minute, never with the helper lock held.
func readBattery() batReading {
	var b batReading
	b.status = readTrim(batDir + "/status")
	if v, ok := readInt64(batDir + "/capacity"); ok {
		b.pct = int(v)
	}
	b.currentA, _ = readInt64(batDir + "/current_now")
	b.counter, _ = readInt64(batDir + "/charge_counter")
	b.fullUAh, _ = readInt64(batDir + "/charge_full")
	return b
}

// readBatteryQuick reads only the cheap values: status and current.
func readBatteryQuick() (status string, currentA int64) {
	status = readTrim(batDir + "/status")
	currentA, _ = readInt64(batDir + "/current_now")
	return
}

func discharging(status string) bool { return status == "Discharging" }

// sampleCurrent records one current reading (every 15 s while awake).
func (r *recorder) sampleCurrent(status string, currentA int64) {
	if discharging(status) {
		r.curSum += float64(-currentA) / 1000
		r.curN++
	}
}

func (r *recorder) baseMa() float64 {
	if len(r.st.OffMa) < 10 {
		return defaultBase
	}
	return clamp(percentile(r.st.OffMa, 0.2), 3, 200)
}

func (r *recorder) screenMa() float64 {
	if len(r.st.OnExtra) < 10 {
		return defaultScrMa
	}
	return clamp(percentile(r.st.OnExtra, 0.25), 30, 600)
}

func pushRing(s []float64, v float64) []float64 {
	s = append(s, v)
	if len(s) > maxSamples {
		s = s[len(s)-maxSamples:]
	}
	return s
}

func newSession(now int64, b batReading) *session {
	return &session{Since: now, StartPct: b.pct, StartCounter: b.counter, CurveStep: curveStep0,
		WinStart: now, Cons: map[string]*consumerRec{}, SegCounter: b.counter, LastCounter: b.counter,
		Curve: [][3]float64{{0, float64(b.pct), 0}}}
}

// fullCharge is Android's rule for when battery statistics start again:
// unplugged at 90 % or more, charged from below 20 % to 80 % or more, or the
// charger said Full. Anything less is a top-up.
func fullCharge(fromPct, toPct int, sawFull bool) bool {
	return sawFull || toPct >= 90 || (fromPct < 20 && toPct >= 80)
}

// onBattery is the time of the period spent off the charger.
func (s *session) onBattery(now int64) int64 {
	end := now
	if s.Ended {
		end = s.EndTime
	}
	t := float64(end-s.Since) - s.ChargeSecs
	if s.Charging && !s.Ended && now > s.ChargeStart {
		t -= float64(now - s.ChargeStart)
	}
	if t < 0 {
		return 0
	}
	return int64(t)
}

// addGauge adds the gauge drain of the stretch that ends at counter.
func (s *session) addGauge(counter int64) {
	if s.SegCounter > 0 && counter > 0 && s.SegCounter > counter {
		s.GaugeUsed += float64(s.SegCounter-counter) / 1000
	}
	s.SegCounter = 0
}

// addPoint adds a chart point. flag says what the stretch from this point
// on is: 0 on battery, 2 charging; a battery stretch before it that had the
// screen on for long enough becomes 1.
func (s *session) addPoint(now int64, pct int, flag float64) {
	if n := len(s.Curve); n > 0 && s.Curve[n-1][2] != 2 && s.WinScreen > 0.3*float64(now-s.WinStart) {
		s.Curve[n-1][2] = 1
	}
	s.Curve = append(s.Curve, [3]float64{float64(now - s.Since), float64(pct), flag})
	s.WinStart, s.WinScreen = now, 0
	if len(s.Curve) > maxCurve {
		thin := make([][3]float64, 0, len(s.Curve)/2+1)
		for i := 0; i < len(s.Curve); i += 2 {
			p := s.Curve[i]
			if i+1 < len(s.Curve) && s.Curve[i+1][2] > p[2] {
				p[2] = s.Curve[i+1][2] // charging wins over screen on, screen on over off
			}
			thin = append(thin, p)
		}
		if last := s.Curve[len(s.Curve)-1]; thin[len(thin)-1][0] != last[0] {
			thin = append(thin, last)
		}
		s.Curve = thin
		s.CurveStep *= 2
	}
}

// restart ends the period where its last charge began and starts a new one.
func (r *recorder) restart(now int64, b batReading, endTime int64, endPct int) {
	if s := r.st.Cur; s != nil {
		s.Ended, s.Charging, s.EndTime, s.EndPct = true, false, endTime, endPct
		if s.EstMah > 0 || len(s.Curve) > 1 {
			r.st.Prev = s
		}
	}
	r.st.Cur = newSession(now, b)
	r.save()
}

// chargeStep follows the charger for one minute sample. It returns the
// period to count this minute in, or nil when the minute is not counted
// (charging, a period just started or a charge just ended).
func (r *recorder) chargeStep(now int64, b batReading, lastPct int) *session {
	s := r.st.Cur
	if s != nil && s.Ended && !s.Charging {
		// a file from before: the period ended at the plug-in
		s.Ended, s.Charging, s.ChargeStart, s.ChargeStartPct = false, true, s.EndTime, s.EndPct
		if s.SegCounter == 0 && s.LastCounter == 0 {
			s.SegCounter, s.LastCounter = s.StartCounter, s.StartCounter
		}
	}
	if !discharging(b.status) {
		if s == nil {
			return nil
		}
		if !s.Charging {
			from := b.pct
			if lastPct > 0 && lastPct < from {
				from = lastPct
			}
			s.Charging, s.ChargeStart, s.ChargeStartPct, s.ChargeFull = true, now, from, false
			s.addGauge(s.LastCounter)
			s.addPoint(now, b.pct, 2)
			r.save()
		} else if now-s.WinStart >= s.CurveStep {
			s.addPoint(now, b.pct, 2)
		}
		if b.status == "Full" {
			s.ChargeFull = true
		}
		return nil
	}
	if s == nil {
		r.st.Cur = newSession(now, b)
		r.save()
		return nil
	}
	if s.Charging {
		if fullCharge(s.ChargeStartPct, b.pct, s.ChargeFull) {
			r.restart(now, b, s.ChargeStart, s.ChargeStartPct)
			return nil
		}
		s.ChargeSecs += float64(now - s.ChargeStart)
		s.Charging = false
		s.SegCounter, s.LastCounter = b.counter, b.counter
		s.addPoint(now, b.pct, 0)
		r.save()
		return nil
	}
	if lastPct > 0 && b.pct > lastPct+1 {
		// charged while the helper did not run
		if fullCharge(lastPct, b.pct, false) {
			r.restart(now, b, now, lastPct)
			return nil
		}
		s.addGauge(s.LastCounter)
		s.SegCounter, s.LastCounter = b.counter, b.counter
		s.addPoint(now, b.pct, 0)
		r.save()
		return nil
	}
	if b.counter > 0 {
		s.LastCounter = b.counter
	}
	return s
}

func (s *session) cons(id string, m appMeta) *consumerRec {
	c := s.Cons[id]
	if c == nil {
		c = &consumerRec{}
		s.Cons[id] = c
	}
	c.Kind, c.Name, c.Icon = m.Kind, m.Name, m.Icon
	return c
}

// minute does the once-a-minute work: battery, screen, CPU per group.
// b is a full battery reading taken just before, outside the lock.
func (h *helper) minute(b batReading) {
	r := h.bat
	r.last = b
	nowT := time.Now()
	now := nowT.Unix()
	samples := h.procs.scan()
	screenSecs := r.screen.take(now)

	// CPU ticks per group since the last minute sample
	groupTicks := map[string]float64{}
	live := map[string]bool{}
	var allTicks float64
	newTicks := make(map[int]cpuMark, len(samples))
	for _, p := range samples {
		newTicks[p.pid] = cpuMark{start: p.e.start, ticks: p.ticks}
		live[p.e.group] = true
		if m, ok := r.prevTicks[p.pid]; ok && m.start == p.e.start && p.ticks >= m.ticks {
			d := float64(p.ticks - m.ticks)
			groupTicks[p.e.group] += d
			allTicks += d
		} else if r.prevTicks != nil && p.e.start > 0 {
			// started since the last sample: count all of its CPU time
			groupTicks[p.e.group] += float64(p.ticks)
			allTicks += float64(p.ticks)
		}
	}
	hadPrev := r.prevTicks != nil && !r.prevMono.IsZero()
	awake := nowT.Sub(r.prevMono).Seconds()
	wallDt := float64(now - r.st.LastTime)
	r.prevTicks = newTicks
	r.prevMono = nowT
	avgMa := 0.0
	if r.curN > 0 {
		avgMa = r.curSum / float64(r.curN)
	} else if discharging(b.status) {
		avgMa = float64(-b.currentA) / 1000
	}
	r.curSum, r.curN = 0, 0
	lastPct := r.st.LastPct
	r.st.LastTime, r.st.LastPct = now, b.pct
	r.dirty = true

	s := r.chargeStep(now, b, lastPct)
	if s == nil {
		return
	}
	if !hadPrev || wallDt <= 0 || wallDt > 3600 {
		return // first minute after start or a long gap: nothing to split
	}
	if awake > wallDt {
		awake = wallDt
	}
	if screenSecs > wallDt {
		screenSecs = wallDt
	}
	suspended := wallDt - awake
	if avgMa < 0 {
		avgMa = 0
	}
	q := (avgMa*awake + suspendMa*suspended) / 3600 // mAh this interval
	offSecs := wallDt - screenSecs

	// learn standby and screen currents from clean minutes
	if screenSecs == 0 && awake > 20 {
		r.st.OffMa = pushRing(r.st.OffMa, (avgMa*awake+suspendMa*suspended)/wallDt)
	} else if screenSecs >= wallDt-1 && wallDt > 20 {
		r.st.OnExtra = pushRing(r.st.OnExtra, math.Max(0, avgMa-r.baseMa()))
	}
	base, scr := r.baseMa(), r.screenMa()
	standbyQ := math.Min(q, base*offSecs/3600)
	screenQ := math.Min(q-standbyQ, (base+scr)*screenSecs/3600)
	rest := q - standbyQ - screenQ

	ix := h.procs.ix
	s.EstMah += q
	s.ScreenOn += screenSecs
	if standbyQ > 0 || offSecs > 0 {
		c := s.cons(idStandby, ix.meta(idStandby))
		c.Mah += standbyQ
		c.Bg += offSecs
	}
	if screenSecs > 0 {
		c := s.cons(idScreen, ix.meta(idScreen))
		c.Mah += screenQ
		c.Fg += screenSecs
	}
	activeTicks := 0.01 * wallDt * clkTck // 1 % of the minute on one core counts as active
	for g := range live {
		t := groupTicks[g]
		if t == 0 && g != idSystem && g != idAndroidSys {
			// running but idle: only background time
			if c, ok := s.Cons[g]; ok {
				c.Bg += wallDt
			}
			continue
		}
		c := s.cons(g, ix.meta(g))
		if allTicks > 0 {
			c.Mah += rest * t / allTicks
		}
		c.CPU += t / clkTck
		if t >= activeTicks && screenSecs > 0 && g != idSystem && g != idAndroidSys {
			c.Fg += screenSecs
			c.Bg += offSecs
		} else {
			c.Bg += wallDt
		}
	}
	if allTicks == 0 && rest > 0 {
		s.cons(idSystem, ix.meta(idSystem)).Mah += rest
	}

	// chart: one point per step, marking whether the screen was on
	s.WinScreen += screenSecs
	if now-s.WinStart >= s.CurveStep {
		s.addPoint(now, b.pct, 0)
	}
	if time.Since(r.lastSave) >= 5*time.Minute {
		r.save()
	}
}

// ---------- replies ----------

type consumerJSON struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	Name      string  `json:"name"`
	Icon      string  `json:"icon"`
	Pct       float64 `json:"pct"`
	Mah       float64 `json:"mah"`
	Fg        int64   `json:"fg"`
	Bg        int64   `json:"bg"`
	CPU       int64   `json:"cpu"`
	Running   bool    `json:"running"`
	Stoppable bool    `json:"stoppable"`
	Asleep    bool    `json:"asleep"` // stopped in Pulse, stays stopped until opened
}

type batteryJSON struct {
	OK          bool           `json:"ok"`
	Charging    bool           `json:"charging"`
	Full        bool           `json:"full"`
	Since       int64          `json:"since"`
	Elapsed     int64          `json:"elapsed"`   // since the period began (the last full charge)
	OnBattery   int64          `json:"onBattery"` // of that, off the charger
	TopUps      bool           `json:"topUps"`    // the period has a charge in it
	StartPct    int            `json:"startPct"`
	Pct         int            `json:"pct"`
	UsedMah     int64          `json:"usedMah"`
	CapacityMah int64          `json:"capacityMah"`
	ScreenOn    int64          `json:"screenOn"`
	CurrentMa   int64          `json:"currentMa"`
	Remaining   int64          `json:"remaining"`
	Curve       [][3]float64   `json:"curve"`
	Consumers   []consumerJSON `json:"consumers"`
}

// scale converts the per-minute estimates to the fuel gauge's own count
// once that has moved enough to be trusted (it steps in 1 % units).
func (r *recorder) scale(s *session, b batReading) (used, factor float64) {
	used, factor = s.EstMah, 1
	if s.Ended {
		return
	}
	gauge := s.GaugeUsed
	if !s.Charging && b.counter > 0 && s.SegCounter > 0 {
		gauge += float64(s.SegCounter-b.counter) / 1000
	}
	if gauge >= 2*float64(b.fullUAh)/1000/100 && s.EstMah > 1 {
		factor = clamp(gauge/s.EstMah, 0.5, 2)
		used = s.EstMah * factor
	}
	return
}

// batteryReply answers Battery(). status, current and pct are read live by
// the caller (outside the lock); the gauge count comes from the last minute.
func (h *helper) batteryReply(status string, currentA int64, pct int) batteryJSON {
	r := h.bat
	b := r.last
	b.status, b.currentA = status, currentA
	if pct > 0 {
		b.pct = pct
	}
	now := time.Now().Unix()
	rep := batteryJSON{OK: true, Pct: b.pct, CapacityMah: b.fullUAh / 1000,
		Charging: b.status == "Charging" || b.status == "Full", Full: b.status == "Full",
		Curve: [][3]float64{}, Consumers: []consumerJSON{}}
	if rep.Charging {
		rep.CurrentMa = b.currentA / 1000
		if rep.CurrentMa < 0 {
			rep.CurrentMa = -rep.CurrentMa
		}
	} else {
		rep.CurrentMa = -b.currentA / 1000
	}
	s := r.st.Cur
	if s == nil {
		return rep
	}
	end := now
	if s.Ended {
		end = s.EndTime
	}
	rep.Since = s.Since
	rep.Elapsed = end - s.Since
	rep.OnBattery = s.onBattery(now)
	rep.TopUps = s.Charging || s.ChargeSecs > 0
	rep.StartPct = s.StartPct
	used, factor := r.scale(s, b)
	rep.UsedMah = int64(math.Round(used))
	screenOn := s.ScreenOn
	if !s.Ended && !s.Charging && r.screen.on {
		screenOn += float64(now - r.screen.since)
	}
	rep.ScreenOn = int64(screenOn)
	if !s.Ended && !s.Charging && rep.OnBattery >= 1800 && used >= 1 && b.counter > 0 {
		avg := used / (float64(rep.OnBattery) / 3600)
		rep.Remaining = int64(float64(b.counter) / 1000 / avg * 3600)
		if rep.Remaining > 14*86400 {
			rep.Remaining = 14 * 86400 // a few quiet minutes say little about the days ahead
		}
	}
	rep.Curve = append(rep.Curve, s.Curve...)
	if !s.Ended {
		scr := 0.0
		if s.Charging {
			scr = 2
		} else if r.screen.on {
			scr = 1
		}
		if n := len(rep.Curve); n > 0 && now-s.Since > int64(rep.Curve[n-1][0]) {
			rep.Curve = append(rep.Curve, [3]float64{float64(now - s.Since), float64(b.pct), scr})
		}
	}
	rep.Consumers = h.consumers(s, factor)
	return rep
}

func (h *helper) consumers(s *session, factor float64) []consumerJSON {
	var total float64
	for _, c := range s.Cons {
		total += c.Mah
	}
	running := h.runningGroups()
	out := []consumerJSON{}
	for id, c := range s.Cons {
		if c.Mah*factor < 0.05 && id != idScreen && id != idStandby {
			continue
		}
		pct := 0.0
		if total > 0 {
			pct = c.Mah / total * 100
		}
		m := h.procs.ix.meta(id)
		if c.Name != "" && m.Name == idTail(id) {
			m.Name, m.Icon = c.Name, c.Icon
		}
		_, run := running[id]
		out = append(out, consumerJSON{ID: id, Kind: m.Kind, Name: m.Name, Icon: m.Icon,
			Pct: round1(pct), Mah: round1(c.Mah * factor), Fg: int64(c.Fg), Bg: int64(c.Bg), CPU: int64(c.CPU),
			Running: run || id == idSystem, Stoppable: run && h.stoppable(id),
			Asleep: strings.HasPrefix(id, "a:") && h.sleep.asleep(id[2:])})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pct != out[j].Pct {
			return out[i].Pct > out[j].Pct
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

// runningGroups lists the groups that have a process right now (from the
// process cache of the last scan, no new scan).
func (h *helper) runningGroups() map[string]bool {
	m := map[string]bool{}
	for _, e := range h.procs.cache {
		m[e.group] = true
	}
	return m
}
