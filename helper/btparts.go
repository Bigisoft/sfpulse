package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/godbus/dbus/v5"
)

// Left and right of earbuds. The phone's Bluetooth service only knows one
// value for a pair. Some earbuds tell left and right on a second, low energy
// side that shows up in a search under the same name. When the user has turned
// it on (off by default), the reader visits that side: search, connect, listen
// for one report, disconnect. It only listens; no command is ever written.
//
//   - When: once after a device connects and then at most once an hour, as a
//     charge lasts for several hours. A reading counts for about as long.
//   - Only in silence: no music, call or recording. Any of them ends a visit
//     at once; that visit is tried again later and is no failure.
//   - Only when the sound connection stands: for a device that plays music
//     its channel is there, for others the services are resolved or it has
//     been connected for a while; at two looks in a row (settled).
//   - Another part of the phone can hold the radio, for example an Android app
//     that waits for a device that is not there. BlueZ then refuses a connect
//     at once, but for short gaps. The connect is tried again and again for a
//     little longer than the longest wait seen (connect). A radio that stays
//     busy is no failure of the device; the next visits come at growing
//     distances.
//   - Which: audio devices, and of those only the ones whose low energy side
//     offers a service in partsKinds. Two devices of the same name: neither.
//   - Three failures in a row end it for a device. So does, at once, the loss
//     of its sound connection during a visit. A device that disconnects within
//     partsGuard after one was perhaps just put away: the first time is a
//     pause for a day, a second one within a week ends it too. Only turning the switch off
//     and on again starts anew. The list and the settings say so (stopped).
//
// All state is in btTracker, under its lock.

const (
	partsTick   = 15 * time.Second
	partsSettle = 20   // seconds a connection is left alone at first
	partsEvery  = 3600 // seconds between visits
	partsRetry  = 600  // seconds after a visit without a result, also across connections
	partsFresh  = partsEvery + 300
	partsPause  = 24 * 3600     // seconds without visits after the first loss
	partsBusy   = 60            // seconds until the next look when there was sound
	partsForget = 7 * 24 * 3600 // seconds after which an earlier loss no longer counts
	partsTidy   = 60            // seconds until the next try to end a link that is left
	partsTries  = 3
	partsLate   = 6  // the same for real failures after a wait for the radio
	partsLong   = 60 // seconds after which a connection without a music channel stands anyway
)

// partsTimes are the limits inside a visit; the tests use shorter ones.
type partsTimes struct {
	// for a busy radio: the wait between tries, how short a refusal is when
	// surely nothing was sent, up to when a try still counts as refused, for
	// how long to try, and for how long something sent can have an effect
	again, instant, atOnce, refused, calm time.Duration

	poll, search, second, connect, services, report, caseReport, settle, guard, guardPoll, cleanup time.Duration
}

var partsLimits = partsTimes{
	poll:       500 * time.Millisecond,
	search:     12 * time.Second,
	second:     3 * time.Second, // goes on this long after a match, for another of that name
	connect:    25 * time.Second,
	services:   12 * time.Second,
	report:     6 * time.Second,
	caseReport: 2 * time.Second,
	settle:     2 * time.Second,
	guard:      2 * time.Minute,
	guardPoll:  5 * time.Second,
	cleanup:    5 * time.Second,
	again:      400 * time.Millisecond,
	instant:    300 * time.Millisecond,
	atOnce:     2 * time.Second,
	refused:    95 * time.Second, // gaps of about a second were seen every 91 seconds
	calm:       25 * time.Second, // a lost connection is noticed after about 20
}

// partsKind is a kind of earbuds that reports by itself once it is listened to.
type partsKind struct {
	service, notify string
	read            func([]byte) (btLevels, bool)
}

// Only what was seen to work on real earbuds.
var partsKinds = []partsKind{
	// Baseus Bowie E3
	{"edfec62e-9910-0bac-5241-d8bda6932a2f", "15005991-b131-3396-014c-664c9867b917", readAAFrame},
}

// readAAFrame reads AA 02 <left> 00 <right> 01 and AA 27 <case> <charging>.
// 0% is what an earbud in the case gives: that side is not known then.
func readAAFrame(b []byte) (btLevels, bool) {
	side := func(v byte) *int {
		if v == 0 {
			return nil
		}
		return pct(int(v))
	}
	switch {
	case len(b) == 6 && b[0] == 0xAA && b[1] == 0x02 && b[3] == 0 && b[5] == 1 && b[2] <= 100 && b[4] <= 100:
		l := btLevels{Left: side(b[2]), Right: side(b[4])}
		return l, l.split()
	case len(b) == 4 && b[0] == 0xAA && b[1] == 0x27 && b[2] <= 100 && b[3] <= 1:
		return btLevels{Case: pct(int(b[2]))}, true
	}
	return btLevels{}, false
}

var (
	errSound    = errors.New("sound or a call has started")
	errOff      = errors.New("turned off")
	errNotNow   = errors.New("Bluetooth is busy or off")
	errOther    = errors.New("not a device that tells left and right")
	errSameName = errors.New("more than one device of that name")
	errGone     = errors.New("the device has disconnected")
	errBusy     = errors.New("the radio was busy")
	errLate     = errors.New("it failed after a wait for the radio")
	errNotFound = errors.New("its low energy side did not show up")
	errMismatch = errors.New("the levels do not fit the one the phone knows")
)

// ---------- what is kept (btTracker) ----------

// btReads is what is kept of the visits to a device.
type btReads struct {
	Last   int64  `json:"last,omitempty"`   // start of the last visit
	OK     bool   `json:"ok,omitempty"`     // it gave levels
	Fails  int    `json:"fails,omitempty"`  // in a row
	Busy   int    `json:"busy,omitempty"`   // visits in a row that did not get the radio
	Late   int    `json:"late,omitempty"`   // real failures after a wait for the radio, since the last success
	Stop   string `json:"stop,omitempty"`   // why there are no more visits: failed, lost, other
	Lost   int    `json:"lost,omitempty"`   // times it disconnected soon after a visit
	LostAt int64  `json:"lostAt,omitempty"` // the last of them
	Pause  int64  `json:"pause,omitempty"`  // no visits until then
	Kind   bool   `json:"kind,omitempty"`   // it has the service for left and right
}

func (v *btReads) paused(now int64) bool { return now < v.Pause }

// note is what the list says about a device that is no longer visited. A
// speaker or a car, which knows no left and right, has nothing to say; a pair
// of headphones that never answered says that.
func (v *btReads) note(now int64, worn bool) string {
	switch {
	case v == nil:
	case !v.Kind:
		if worn && (v.Stop == "failed" || v.Stop == "other") {
			return "none"
		}
	case v.Stop == "failed" || v.Stop == "lost":
		return "stopped"
	case v.Stop == "" && v.paused(now):
		return "paused"
	}
	return ""
}

// btVisit is kept while the low energy side may be connected.
type btVisit struct {
	Addr string `json:"addr"` // of the earbuds
	Path string `json:"path"` // of the low energy side in BlueZ
}

// partsTarget is a connected device and which of its connections it is.
type partsTarget struct {
	path, addr string
	turn       int
	single     *int
	long       bool // connected for partsLong
}

// present is what counts now: left and right while they are fresh, unless the
// one value has since fallen well below both.
func (t *btTracker) present(d *btDevice) btLevels {
	low, _, ok := d.parts.lowest()
	age := t.now() - d.partsAt
	if !ok || age < 0 || age > partsFresh || d.single.Level != nil && *d.single.Level <= low-10 {
		return d.single
	}
	return d.parts
}

func (t *btTracker) leftRightOn() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.st.LeftRight
}

type leftRightReply struct {
	OK      bool `json:"ok"`
	On      bool `json:"on"`
	Stopped bool `json:"stopped"` // for a device, until the switch is used
}

func (t *btTracker) leftRightReply() leftRightReply {
	t.mu.Lock()
	defer t.mu.Unlock()
	rep := leftRightReply{OK: true, On: t.st.LeftRight}
	for _, r := range t.st.Devices {
		rep.Stopped = rep.Stopped || rep.On && r.Reader.note(t.now(), false) == "stopped"
	}
	return rep
}

// setLeftRight is the user's switch. Turning it on gives every device a new
// chance; turning it off ends a visit and drops what was read.
func (t *btTracker) setLeftRight(on bool) bool {
	t.do(func() {
		if t.st.LeftRight == on {
			return
		}
		t.st.LeftRight = on
		t.dirty = true
		if on {
			for _, r := range t.st.Devices {
				r.Reader = nil
			}
			return
		}
		t.interrupt(errOff)
		for _, d := range t.devs {
			d.parts = btLevels{}
			t.refresh(d)
		}
	})
	return t.leftRightOn()
}

// partsOf returns left, right and case of a connected device for the system's
// Bluetooth page, which knows the address already.
func (t *btTracker) partsOf(addr string) partsReply {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, d := range t.devs {
		if d.connected && strings.EqualFold(d.addr, addr) {
			if l := t.present(d); l.split() {
				return partsReply{OK: true, Left: l.Left, Right: l.Right, Case: l.Case}
			}
		}
	}
	return partsReply{OK: true}
}

type partsReply struct {
	OK    bool `json:"ok"`
	Left  *int `json:"left,omitempty"`
	Right *int `json:"right,omitempty"`
	Case  *int `json:"case,omitempty"`
}

func (t *btTracker) setParts(g partsTarget, l btLevels) {
	t.do(func() {
		if d := t.devs[g.path]; d != nil && d.connected && d.turn == g.turn && t.st.LeftRight {
			d.parts, d.partsAt = l.checked(), t.now()
			t.refresh(d)
		}
	})
}

// expireParts puts the one value back where left and right got too old.
func (t *btTracker) expireParts() {
	t.do(func() {
		for _, d := range t.devs {
			if d.connected && d.levels != t.present(d) {
				t.refresh(d)
			}
		}
	})
}

// dueVisits are the devices whose visit is due, always in the same order.
func (t *btTracker) dueVisits() (due []partsTarget) {
	t.do(func() {
		var paths []string
		for p := range t.devs {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			if d := t.devs[p]; t.st.LeftRight && t.visitDue(d) {
				due = append(due, partsTarget{path: p, addr: d.addr, turn: d.turn, single: d.single.Level, long: t.now()-d.since >= partsLong})
			}
		}
	})
	return due
}

func (t *btTracker) visitDue(d *btDevice) bool {
	now := t.now()
	if d.since > now { // the clock was set back
		d.since = now
	}
	if r := t.st.Devices[d.addr]; r != nil && r.Reader != nil {
		v := r.Reader
		if v.Last > now {
			v.Last = now
			t.dirty = true
		}
		if v.Pause-now > partsPause {
			v.Pause = now + partsPause
			t.dirty = true
		}
	}
	if !d.connected || !d.paired || now-d.since < partsSettle {
		return false
	}
	r := t.st.Devices[d.addr]
	if r == nil || r.Reader == nil {
		return true
	}
	v := r.Reader
	wait := int64(partsRetry)
	if v.OK && v.Last > d.since {
		wait = partsEvery
	}
	for i := 1; i < v.Busy && wait < partsEvery; i++ { // 10, 20, 40, 60 minutes
		wait = min(2*wait, partsEvery)
	}
	return v.Stop == "" && !v.paused(now) && now-v.Last >= wait
}

// startVisit notes the visit before anything is sent, so that a crash cannot
// repeat it over and over, and tells how it can be ended.
func (t *btTracker) startVisit(g partsTarget, halt context.CancelCauseFunc) (ok bool) {
	t.do(func() {
		d := t.devs[g.path]
		if d == nil || !d.connected || d.turn != g.turn || !t.st.LeftRight || t.inCall {
			return
		}
		r := t.record(d)
		if r.Reader == nil {
			r.Reader = &btReads{}
		}
		r.Reader.Last, r.Reader.OK, r.Seen = t.now(), false, t.now()
		t.dirty, ok = true, true
		t.halt.Store(&halt)
	})
	if ok && t.calling() { // it came just now
		t.interrupt(errSound)
	}
	return ok
}

// interrupt ends the visit under way. It never waits, so it needs no lock.
func (t *btTracker) interrupt(why error) {
	if halt := t.halt.Load(); halt != nil {
		(*halt)(why)
	}
}

// endVisit notes how it went. A visit that was ended from here is no failure.
func (t *btTracker) endVisit(g partsTarget, err error) {
	t.do(func() {
		t.halt.Store(nil)
		r := t.st.Devices[g.addr]
		if r == nil || r.Reader == nil { // the pairing was removed or the switch used
			return
		}
		v := r.Reader
		t.dirty = true
		switch {
		case err == nil:
			v.OK, v.Fails, v.Busy, v.Late = true, 0, 0, 0
		case errors.Is(err, errBusy):
			v.Busy++
		case errors.Is(err, errLate): // the radio may have been taken back, but not every time
			v.Busy++
			if v.Late++; v.Late >= partsLate && v.Stop == "" {
				v.Stop = "failed"
			}
		case errors.Is(err, errSound), errors.Is(err, errOff), errors.Is(err, errNotNow), errors.Is(err, errGone):
		case errors.Is(err, errOther):
			v.Stop = "other"
		default:
			v.Busy = 0
			t.failed(v)
		}
	})
}

func (t *btTracker) failed(v *btReads) {
	if v.Fails++; v.Fails >= partsTries && v.Stop == "" {
		v.Stop = "failed"
	}
}

// lostSound ends the visits to a device for good, or for a day when it may
// just have been put away.
func (t *btTracker) lostSound(g partsTarget, away bool) {
	t.do(func() {
		r := t.st.Devices[g.addr]
		if r == nil || r.Reader == nil {
			return
		}
		v := r.Reader
		t.dirty = true
		if t.now()-v.LostAt > partsForget {
			v.Lost = 0
		}
		v.LostAt = t.now()
		if v.Lost++; away && v.Lost < 2 {
			v.Pause = t.now() + partsPause
			log.Printf("bluetooth: left and right: the device disconnected soon after a visit, the next one is tomorrow")
			return
		}
		v.Stop = "lost"
		log.Printf("bluetooth: left and right: the sound connection was lost with a visit, no more visits to this device")
	})
}

func (t *btTracker) isKind(g partsTarget) {
	t.do(func() {
		if r := t.st.Devices[g.addr]; r != nil && r.Reader != nil && !r.Reader.Kind {
			r.Reader.Kind = true
			t.dirty = true
		}
	})
}

// sameConnection tells whether a device has stayed connected all the time.
func (t *btTracker) sameConnection(g partsTarget) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	d := t.devs[g.path]
	return d != nil && d.connected && d.turn == g.turn
}

// link notes the low energy side before it is connected, and keeps it out of
// the list of devices: it is no device of its own.
func (t *btTracker) link(g partsTarget, side string) {
	t.do(func() {
		if t.st.Visit != nil { // it was found anew
			delete(t.hidden, t.st.Visit.Path)
		}
		t.drop(side)
		t.hidden[side] = true
		t.st.Visit = &btVisit{Addr: g.addr, Path: side}
		t.dirty = true
	})
}

func (t *btTracker) unlinked() {
	t.do(func() {
		if t.st.Visit != nil {
			delete(t.hidden, t.st.Visit.Path)
		}
		t.st.Visit = nil
		t.dirty = true
	})
}

// leftover is the low energy side that may still be connected.
func (t *btTracker) leftover() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.st.Visit == nil {
		return ""
	}
	return t.st.Visit.Path
}

// cutOff counts a visit the service did not survive as a failure.
func (t *btTracker) cutOff() {
	if t.st.Visit == nil {
		return
	}
	t.hidden[t.st.Visit.Path] = true
	if r := t.st.Devices[t.st.Visit.Addr]; r != nil && r.Reader != nil {
		t.failed(r.Reader)
		t.dirty = true
	}
}

// ---------- the visit ----------

type btObjects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// partsLink is one connection to BlueZ, which ends a search and the listening
// when the connection is closed.
type partsLink interface {
	objects(ctx context.Context) (btObjects, error)
	call(ctx context.Context, path, method string, args ...interface{}) error
	// reports delivers the values of a characteristic from now on.
	reports(path string) (<-chan []byte, error)
	close()
}

type partsReader struct {
	t      *btTracker
	limits partsTimes
	open   func() (partsLink, error)
	silent func(context.Context) error // nil only when no sound is played or recorded
	// watch calls stop when sound starts or can no longer be followed; it
	// returns when ctx ends.
	watch func(ctx context.Context, stop func(error))
	awake func() func() // keeps the phone from sleeping until the result is called

	quiet  int    // looks in a row without sound
	seen   int    // the connection (turn) they were at
	unsure int    // the last connection of which the log says that it does not stand
	next   int64  // no look before
	tidyAt int64  // no try before to end a link that is left
	mute   bool   // that the sound state cannot be read has been logged
	looked func() // for the tests: after each look of the guard

	ctx    context.Context
	cancel context.CancelCauseFunc
	busy   sync.Mutex // held during a step
}

func newPartsReader(t *btTracker) *partsReader {
	r := &partsReader{t: t, limits: partsLimits, open: openPartsLink, silent: soundSilent, watch: soundWatch, awake: holdAwake}
	r.ctx, r.cancel = context.WithCancelCause(context.Background())
	return r
}

func (r *partsReader) loop() {
	for sleepFor(r.ctx, partsTick) {
		r.step()
	}
}

// stop ends a visit and waits until its link is gone.
func (r *partsReader) stop() {
	r.cancel(errOff)
	done := make(chan struct{})
	go func() {
		r.busy.Lock()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * r.limits.cleanup):
	}
}

func sleepFor(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (r *partsReader) step() {
	r.busy.Lock()
	defer r.busy.Unlock()
	defer func() {
		if p := recover(); p != nil {
			log.Printf("bluetooth: left and right: panic: %v", p)
		}
	}()
	if r.ctx.Err() != nil {
		return
	}
	if side := r.t.leftover(); side != "" {
		r.t.expireParts()
		now := r.t.now()
		if now < r.tidyAt && r.tidyAt-now <= partsTidy {
			return
		}
		if !r.tidyAgain(side) {
			r.tidyAt = now + partsTidy
			return // no new visit before the last one is over
		}
	}
	r.t.expireParts()
	due := r.t.dueVisits()
	if len(due) == 0 {
		r.quiet = 0
		return
	}
	now := r.t.now()
	if now < r.next && r.next-now <= partsBusy {
		return
	}
	err := errSound
	if !r.t.calling() {
		err = r.silent(r.ctx)
	}
	if unknown := err != nil && !errors.Is(err, errSound); unknown != r.mute && r.ctx.Err() == nil {
		if r.mute = unknown; unknown {
			log.Printf("bluetooth: left and right: no visits, the sound state cannot be read: %v", err)
		}
	}
	if err != nil {
		r.quiet, r.next = 0, now+partsBusy
		return
	}
	g, ok := r.settled(due)
	if !ok {
		r.quiet, r.next = 0, now+partsBusy
		return
	}
	if g.turn != r.seen {
		r.quiet, r.seen = 0, g.turn
	}
	if r.quiet++; r.quiet < 2 { // not in the gap between two songs
		return
	}
	r.quiet = 0
	r.visit(g)
}

// settled picks the first of the devices whose sound connection stands, when
// nobody searches. A visit must not get into the way while a connection is
// still being set up, and a device that never has all of it, such as a car
// connected for calls only, must not keep the others waiting.
func (r *partsReader) settled(due []partsTarget) (partsTarget, bool) {
	l, err := r.open()
	if err != nil {
		return partsTarget{}, false
	}
	defer l.close()
	objs, err := l.objects(r.ctx)
	if err != nil {
		return partsTarget{}, false
	}
	newest := r.unsure
	for _, g := range due {
		if stands(objs, g) {
			return g, radioFree(objs, g.path)
		}
		newest = max(newest, g.turn)
	}
	if newest > r.unsure {
		r.unsure = newest
		log.Printf("bluetooth: left and right: waiting, the sound connection does not stand yet")
	}
	return partsTarget{}, false
}

func radioFree(objs btObjects, dev string) bool {
	a := objs[dbus.ObjectPath(path.Dir(dev))]["org.bluez.Adapter1"]
	return isTrue(a, "Powered") && !isTrue(a, "Discovering")
}

// stands tells whether the sound connection is complete. For a device that
// plays music its channel is the proof. ServicesResolved is none that can be
// waited for: BlueZ sets it when it has asked for the services in this
// connection, which it need not do for a known device that connects by itself.
func stands(objs btObjects, g partsTarget) bool {
	d := objs[dbus.ObjectPath(g.path)][bluezDevice]
	if !isTrue(d, "Connected") {
		return false
	}
	if hasUUID(d, musicUUID) {
		return soundChannels(objs, g.path) > 0
	}
	return isTrue(d, "ServicesResolved") || g.long
}

func (r *partsReader) visit(g partsTarget) {
	ctx, halt := context.WithCancelCause(r.ctx)
	defer halt(nil)
	if !r.t.startVisit(g, halt) {
		return
	}
	sleep := sync.OnceFunc(r.awake())
	defer sleep()
	var watching sync.WaitGroup
	watching.Add(1)
	go func() {
		defer watching.Done()
		defer func() {
			if p := recover(); p != nil {
				halt(errSound)
			}
		}()
		r.watch(ctx, halt)
	}()
	defer watching.Wait()
	defer halt(nil)

	l, err := r.open()
	if err != nil {
		r.t.endVisit(g, errNotNow)
		return
	}
	defer l.close()
	before, sent := 0, false
	levels, err := r.read(ctx, l, g, &before, &sent)
	if why := context.Cause(ctx); why != nil && err != nil {
		var s stepError
		errors.As(err, &s)
		err = inStep(s.step, why)
	}
	if err != nil {
		log.Printf("bluetooth: left and right: %s", plainError(err))
	}
	stayed := r.t.sameConnection(g)
	if err == nil {
		r.t.setParts(g, levels)
	}
	r.t.endVisit(g, err)
	halt(nil)
	sleep()
	if sent {
		r.guard(l, g, before, stayed)
	}
}

// read is the visit itself. before gets the number of sound channels the
// device had, sent is set while something of the visit can still disturb it.
func (r *partsReader) read(ctx context.Context, l partsLink, g partsTarget, before *int, sent *bool) (btLevels, error) {
	none := btLevels{}
	objs, err := l.objects(ctx)
	if err != nil {
		return none, errNotNow
	}
	adapter := path.Dir(g.path)
	if !radioFree(objs, g.path) || !stands(objs, g) {
		return none, errNotNow
	}
	if d := objs[dbus.ObjectPath(g.path)][bluezDevice]; !isAudio(d) {
		uuids, _ := d["UUIDs"].Value().([]string)
		icon, _ := d["Icon"].Value().(string)
		if !isTrue(d, "ServicesResolved") && (len(uuids) == 0 || strings.HasPrefix(icon, "audio-")) {
			// the list may not be complete
			return none, errNotNow
		}
		return none, errOther
	}
	*before = soundChannels(objs, g.path)
	*sent = true
	side, err := r.search(ctx, l, objs, adapter, g)
	if err != nil {
		return none, inStep("search", err)
	}
	if err := ctx.Err(); err != nil {
		return none, inStep("search", err)
	}
	if !r.t.sameConnection(g) {
		return none, inStep("search", errGone)
	}
	r.t.link(g, side)
	defer func() {
		if r.tidy(l, side) {
			r.t.unlinked()
		}
	}()
	side, err = r.connect(ctx, l, objs, adapter, side, g, sent)
	if err != nil {
		return none, inStep("connect", err)
	}
	kind, char, err := r.service(ctx, l, side)
	if err != nil {
		return none, inStep("services", err)
	}
	r.t.isKind(g)
	got, err := r.listen(ctx, l, char, kind)
	if err != nil {
		return none, inStep("report", err)
	}
	if !plausible(got, g.single) {
		return none, inStep("report", errMismatch)
	}
	return got, nil
}

// listen has the low energy side report and takes the first valid report.
func (r *partsReader) listen(ctx context.Context, l partsLink, char string, kind partsKind) (btLevels, error) {
	reports, err := l.reports(char)
	if err != nil {
		return btLevels{}, err
	}
	c, cancel := context.WithTimeout(ctx, r.limits.report)
	defer cancel()
	if err := l.call(c, char, "org.bluez.GattCharacteristic1.StartNotify"); err != nil {
		return btLevels{}, err
	}
	return collect(ctx, reports, kind.read, r.limits)
}

// connect connects the low energy side. A refusal at once means that the
// radio is busy: then it goes on trying. It returns the side, which may have
// been found anew: BlueZ keeps one with a fixed address from the first try
// on, but forgets one with a passing address after half a minute.
func (r *partsReader) connect(ctx context.Context, l partsLink, known btObjects, adapter, side string, g partsTarget, sent *bool) (string, error) {
	start, tries, later, slowest := time.Now(), 0, 0, time.Duration(0)
	last := start // when something can last have reached the device
	took := func() string {
		return fmt.Sprintf("%d tries in %d s, slowest refusal %d ms, %d refused later than at once", tries, int(time.Since(start).Seconds()), slowest.Milliseconds(), later)
	}
	for {
		*sent = true
		at := time.Now()
		c, cancel := context.WithTimeout(ctx, r.limits.connect)
		err := l.call(c, side, bluezDevice+".Connect")
		cancel()
		spent := time.Since(at)
		if tries++; err == nil {
			if tries > 1 {
				log.Printf("bluetooth: left and right: connected after %s", took())
			}
			return side, nil
		}
		var e dbus.Error
		answered := errors.As(err, &e)
		if !notSent(e) {
			later++
			if !answered || spent > r.limits.instant {
				last = time.Now()
			}
		}
		// when nothing has reached the device for a while, what happens to it
		// from now on is not our doing
		*sent = time.Since(last) <= r.limits.calm
		if ctx.Err() != nil {
			return side, ctx.Err()
		}
		if spent >= r.limits.atOnce && !notSent(e) { // a real try that failed
			if tries > 1 {
				log.Printf("bluetooth: left and right: failed after %s", took())
				return side, errLate
			}
			return side, err
		}
		slowest = max(slowest, spent)
		if !r.t.sameConnection(g) {
			return side, errGone
		}
		if time.Since(start) >= r.limits.refused {
			log.Printf("bluetooth: left and right: refused, %s", took())
			return side, errBusy
		}
		switch e.Name {
		case "org.bluez.Error.Failed", "org.bluez.Error.InProgress": // refused
		case "org.bluez.Error.NotReady":
			return side, errNotNow
		default:
			objs, lookErr := l.objects(ctx)
			if lookErr != nil {
				return side, errNotNow
			}
			if _, there := objs[dbus.ObjectPath(side)]; there {
				return side, err
			}
			*sent = true
			found, err := r.search(ctx, l, known, adapter, g)
			if errors.Is(err, errNotFound) {
				return side, errBusy // it was there before
			}
			if err != nil {
				return side, err
			}
			side, last = found, time.Now()
			r.t.link(g, side)
			continue
		}
		if !sleepFor(ctx, r.limits.again) {
			return side, ctx.Err()
		}
	}
}

// notSent: BlueZ could not even start to connect. It has one other text for all
// that fails later, be it the radio or the device.
func notSent(e dbus.Error) bool {
	return e.Name == "org.bluez.Error.Failed" && len(e.Body) > 0 && e.Body[0] == "Input/output error"
}

// search looks for the low energy side of a device for a short time.
func (r *partsReader) search(ctx context.Context, l partsLink, known btObjects, adapter string, g partsTarget) (string, error) {
	defer func() { // also when starting it seemed to fail
		c, cancel := context.WithTimeout(context.Background(), r.limits.cleanup)
		defer cancel()
		_ = l.call(c, adapter, "org.bluez.Adapter1.StopDiscovery")
	}()
	filter := map[string]dbus.Variant{"Transport": dbus.MakeVariant("le"), "DuplicateData": dbus.MakeVariant(false)}
	if err := l.call(ctx, adapter, "org.bluez.Adapter1.SetDiscoveryFilter", filter); err != nil {
		return "", errNotNow
	}
	if err := l.call(ctx, adapter, "org.bluez.Adapter1.StartDiscovery"); err != nil {
		return "", errNotNow
	}
	end := time.Now().Add(r.limits.search)
	side := ""
	for time.Now().Before(end) {
		if !sleepFor(ctx, r.limits.poll) {
			return "", ctx.Err()
		}
		if !r.t.sameConnection(g) {
			return "", errGone
		}
		objs, err := l.objects(ctx)
		if err != nil {
			return "", err
		}
		found, err := otherSide(objs, known, g.path)
		if err != nil {
			return "", err
		}
		if found != "" && side == "" {
			if e := time.Now().Add(r.limits.second); e.Before(end) {
				end = e
			}
		}
		side = found
	}
	if side == "" {
		return "", errNotFound
	}
	return side, nil
}

// otherSide finds the one object that was seen in this search and has the name
// of the device. Anything else of that name makes it unsure.
func otherSide(objs, known btObjects, dev string) (string, error) {
	name := nameOf(objs[dbus.ObjectPath(dev)][bluezDevice])
	if name == "" {
		return "", errNotFound
	}
	side := ""
	for p, ifaces := range objs {
		d, ok := ifaces[bluezDevice]
		if !ok || string(p) == dev || !sameName(nameOf(d), name) {
			continue
		}
		if isTrue(d, "Paired") || isTrue(d, "Connected") {
			return "", errSameName
		}
		_, heard := d["RSSI"]
		if _, old := known[p]; old && !heard || path.Dir(string(p)) != path.Dir(dev) {
			continue
		}
		if side != "" {
			return "", errSameName
		}
		side = string(p)
	}
	return side, nil
}

// nameOf is the device's own name in small letters and digits; the user may
// have given it another one on the phone (Alias).
func nameOf(d map[string]dbus.Variant) string {
	s, _ := d["Name"].Value().(string)
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// sameName also takes a name that lacks the maker in front.
func sameName(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return a == b && a != "" || len(a) >= 6 && strings.HasSuffix(b, a)
}

func isTrue(p map[string]dbus.Variant, key string) bool {
	b, _ := p[key].Value().(bool)
	return b
}

const musicUUID = "0000110b-0000-1000-8000-00805f9b34fb" // A2DP sink

// isAudio: plays music or is a headset or hands-free device.
func isAudio(d map[string]dbus.Variant) bool {
	return hasUUID(d, musicUUID) || hasUUID(d, "00001108-0000-1000-8000-00805f9b34fb") ||
		hasUUID(d, "0000111e-0000-1000-8000-00805f9b34fb")
}

func hasUUID(d map[string]dbus.Variant, want string) bool {
	uuids, _ := d["UUIDs"].Value().([]string)
	for _, u := range uuids {
		if strings.EqualFold(u, want) {
			return true
		}
	}
	return false
}

func soundChannels(objs btObjects, dev string) int {
	n := 0
	for p, ifaces := range objs {
		if _, ok := ifaces["org.bluez.MediaTransport1"]; ok && strings.HasPrefix(string(p), dev+"/") {
			n++
		}
	}
	return n
}

// service waits until the services are known and picks the one to listen to.
func (r *partsReader) service(ctx context.Context, l partsLink, side string) (partsKind, string, error) {
	for end := time.Now().Add(r.limits.services); time.Now().Before(end); {
		objs, err := l.objects(ctx)
		if err != nil {
			return partsKind{}, "", err
		}
		if isTrue(objs[dbus.ObjectPath(side)][bluezDevice], "ServicesResolved") {
			if k, char, ok := findKind(objs, side); ok {
				return k, char, nil
			}
			return partsKind{}, "", errOther
		}
		if !sleepFor(ctx, r.limits.poll) {
			return partsKind{}, "", ctx.Err()
		}
	}
	return partsKind{}, "", errors.New("its services did not get known")
}

func findKind(objs btObjects, side string) (partsKind, string, bool) {
	for p, ifaces := range objs {
		c, ok := ifaces["org.bluez.GattCharacteristic1"]
		if !ok || !strings.HasPrefix(string(p), side+"/") {
			continue
		}
		service, _ := objs[dbus.ObjectPath(path.Dir(string(p)))]["org.bluez.GattService1"]["UUID"].Value().(string)
		char, _ := c["UUID"].Value().(string)
		flags, _ := c["Flags"].Value().([]string)
		for _, k := range partsKinds {
			if !strings.EqualFold(service, k.service) || !strings.EqualFold(char, k.notify) {
				continue
			}
			for _, f := range flags {
				if f == "notify" {
					return k, string(p), true
				}
			}
		}
	}
	return partsKind{}, "", false
}

// collect waits for a valid report of left and right, and a little longer for
// one of the case.
func collect(ctx context.Context, reports <-chan []byte, read func([]byte) (btLevels, bool), lim partsTimes) (btLevels, error) {
	var got btLevels
	sides := false
	limit := time.After(lim.report)
	for {
		select {
		case <-ctx.Done():
			return btLevels{}, ctx.Err()
		case <-limit:
			if !sides {
				return btLevels{}, errors.New("it did not report left and right")
			}
			return got, nil
		case b := <-reports:
			l, ok := read(b)
			if !ok {
				continue
			}
			if l.Case != nil {
				got.Case = l.Case
			} else {
				got.Left, got.Right = l.Left, l.Right
				if !sides {
					limit = time.After(lim.caseReport)
				}
				sides = true
			}
			if sides && got.Case != nil {
				return got, nil
			}
		}
	}
}

// plausible guards against someone else's earbuds of the same name: the one
// value the phone has must be near one of the sides or between them.
func plausible(l btLevels, single *int) bool {
	low, _, ok := l.lowest()
	if !ok || single == nil {
		return ok
	}
	return *single >= low-20 && *single <= l.highest()+20
}

// stepError says in which step of a visit something went wrong.
type stepError struct {
	step string
	err  error
}

func (e stepError) Error() string { return e.step + ": " + plainError(e.err) }
func (e stepError) Unwrap() error { return e.err }

func inStep(step string, err error) error {
	if step == "" {
		return err
	}
	return stepError{step, err}
}

// plainError is an error for the log; the text of one from the bus could name
// a device.
func plainError(err error) string {
	var s stepError
	if errors.As(err, &s) {
		return s.Error()
	}
	var e dbus.Error
	if errors.As(err, &e) {
		return e.Name
	}
	return err.Error()
}

// leftSide finds the low energy side again, also when its adapter has got
// another number. It is only known to be gone when a working adapter does not
// have it: while Bluetooth is off or starting BlueZ keeps it out of sight or
// refuses to remove it.
func leftSide(objs btObjects, side string) (now string, gone, off bool) {
	off = true
	for p, ifaces := range objs {
		if a, ok := ifaces["org.bluez.Adapter1"]; ok && isTrue(a, "Powered") {
			off = false
		}
		if d, ok := ifaces[bluezDevice]; ok && path.Base(string(p)) == path.Base(side) {
			if isTrue(d, "Paired") {
				return "", true, false // the user's own now
			}
			now = string(p)
		}
	}
	if now != "" {
		return now, false, !isTrue(objs[dbus.ObjectPath(path.Dir(now))]["org.bluez.Adapter1"], "Powered")
	}
	return "", !off, off
}

// tidy disconnects the low energy side and has BlueZ forget it, also after
// the visit was ended. It tells whether that is done. A device the user has
// paired is left alone.
func (r *partsReader) tidy(l partsLink, side string) bool {
	within := func(f func(ctx context.Context)) {
		ctx, cancel := context.WithTimeout(context.Background(), r.limits.cleanup)
		defer cancel()
		f(ctx)
	}
	var gone, off bool
	look := func(ctx context.Context) (string, bool) {
		objs, err := l.objects(ctx)
		if err != nil {
			return "", false
		}
		var now string
		now, gone, off = leftSide(objs, side)
		return now, true
	}
	at, known := "", false
	within(func(ctx context.Context) { at, known = look(ctx) })
	if !known {
		at = side // no answer: the link must end all the same
	}
	if at == "" || off {
		return gone
	}
	within(func(ctx context.Context) { _ = l.call(ctx, at, bluezDevice+".Disconnect") })
	within(func(ctx context.Context) {
		if at, known = look(ctx); known && at != "" && !off {
			_ = l.call(ctx, path.Dir(at), "org.bluez.Adapter1.RemoveDevice", dbus.ObjectPath(at))
			look(ctx)
		}
	})
	return gone
}

// tidyAgain does it for a visit that was cut off or could not be ended.
func (r *partsReader) tidyAgain(side string) bool {
	l, err := r.open()
	if err != nil {
		return false
	}
	defer l.close()
	if !r.tidy(l, side) {
		return false
	}
	r.t.unlinked()
	return true
}

// guard watches the sound connection for a while after a visit, through which
// the device has stayed connected or not.
func (r *partsReader) guard(l partsLink, g partsTarget, before int, stayed bool) {
	connected := true
	look := func(wait time.Duration) (lost, end bool) {
		if !sleepFor(r.ctx, wait) {
			return false, true
		}
		ctx, cancel := context.WithTimeout(r.ctx, r.limits.cleanup)
		defer cancel()
		objs, err := l.objects(ctx)
		if err != nil || !isTrue(objs[dbus.ObjectPath(path.Dir(g.path))]["org.bluez.Adapter1"], "Powered") {
			return false, true // Bluetooth was turned off
		}
		connected = isTrue(objs[dbus.ObjectPath(g.path)][bluezDevice], "Connected") && r.t.sameConnection(g)
		return !connected || before > 0 && !r.t.calling() && soundChannels(objs, g.path) == 0, false
	}
	// timers stand still while the phone sleeps, the clock does not
	from, limit := r.t.now(), int64(r.limits.guard/time.Second)
	inTime := func() bool {
		if !stayed { // lost in the visit itself: that stays true
			return true
		}
		past := r.t.now() - from
		return past >= 0 && past <= limit
	}
	wait := r.limits.settle
	for end := time.Now().Add(r.limits.guard); time.Now().Before(end); wait = r.limits.guardPoll {
		if side := r.t.leftover(); side != "" && r.tidy(l, side) {
			r.t.unlinked()
		}
		lost, over := look(wait)
		if lost && inTime() { // once more: Bluetooth may just be turning off
			again := r.limits.settle
			if connected { // only the sound is gone: the rest may follow when put away
				again *= 4
			}
			lost, over = look(again)
		}
		if over || !inTime() {
			return
		}
		if lost {
			r.t.lostSound(g, stayed && !connected)
			return
		}
		if r.looked != nil {
			r.looked()
		}
	}
}
