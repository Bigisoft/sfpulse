package main

// The drain warning's side towards the rest of the helper (drain.go decides).

// watchDrain takes in one interval on battery. dropped is how many % the
// battery's own level went down in it (levelDrop). Called with the helper lock held.
func (h *helper) watchDrain(now int64, dt, screenSecs, mah float64, dropped int, b batReading, ticks map[string]float64) {
	m := drainMinute{now: now, dt: dt, screen: screenSecs, call: h.inCall.Load(), cpu: map[string]float64{},
		gauge: float64(dropped)}
	if b.fullUAh > 0 {
		m.lost = mah / (float64(b.fullUAh) / 1000) * 100
	}
	for id, t := range ticks {
		// what nobody can stop is only worth a word when a restart of
		// Android support helps
		if t > 0 && (id == idAndroidSys || h.stoppable(id)) {
			m.cpu[id] = t / clkTck
		}
	}
	for _, f := range h.drain.minute(m) {
		n := note{icon: "icon-m-battery", patient: true, open: openPage(idStandby)}
		name := ""
		if f.id != "" {
			if name = h.procs.ix.meta(f.id).Name; name == "" {
				name = idTail(f.id)
			}
			name = cleanName(name)
			n.open = openPage(f.id)
		}
		n.title, n.body = drainText(f, name)
		h.found = append(h.found, n)
	}
}

// showFound hands the warnings on, after the note box knows whether the phone
// is in use. The helper lock is held; the home screen may take its time.
func (h *helper) showFound(b batReading) {
	busy := h.bat.screen.on || onCharger(b.status, b.online) || h.inCall.Load()
	found := h.found
	h.found = nil
	go func() {
		h.notes.setBusy(busy)
		for _, n := range found {
			h.notes.add(n)
		}
	}()
}
