package main

// The drain warning's side towards the rest of the helper (drain.go decides).

// watchDrain takes in one interval on battery. dropped is how many % the
// battery's own level went down in it. Called with the helper lock held.
func (h *helper) watchDrain(now int64, dt, screenSecs, mah float64, dropped int, b batReading, ticks map[string]float64) {
	if b.fullUAh <= 0 {
		return
	}
	m := drainMinute{now: now, dt: dt, screen: screenSecs, call: h.bt.calling(), cpu: map[string]float64{},
		lost: mah / (float64(b.fullUAh) / 1000) * 100, gauge: float64(max(dropped, 0))}
	for id, t := range ticks {
		// what nobody can stop is only worth a word when a restart of
		// Android support helps
		if t > 0 && (id == idAndroidSys || h.stoppable(id)) {
			m.cpu[id] = t / clkTck
		}
	}
	for _, f := range h.drain.minute(m) {
		n := note{icon: "icon-m-battery", open: openPage(idStandby)}
		name := ""
		if f.id != "" {
			name = cleanName(h.procs.ix.meta(f.id).Name)
			n.open = openPage(f.id)
		}
		n.title, n.body = drainText(f, name)
		go h.notes.add(n) // the home screen may take its time
	}
}
