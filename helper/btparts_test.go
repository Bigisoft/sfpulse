package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	budsAdapter = "/org/bluez/hci0"
	sidePath    = "/org/bluez/hci0/dev_side"
	sideChar    = sidePath + "/service0001/char0002"
	sinkUUID    = "0000110b-0000-1000-8000-00805f9b34fb"
)

// fakeBlue is BlueZ with one pair of earbuds and its low energy side.
type fakeBlue struct {
	mu      sync.Mutex
	objs    btObjects
	found   btObjects // appear in a search
	calls   []string
	on      map[string]func() error // what else a call does
	reports chan []byte
	opened  int
	closed  int
	refuse  int // so many connects are refused at once, as by a busy radio
	deaf    int // so many questions get no answer
}

func (f *fakeBlue) set(p, iface, key string, x interface{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objs[dbus.ObjectPath(p)][iface][key] = v(x)
}

func device(name string, more ...string) map[string]map[string]dbus.Variant {
	d := map[string]dbus.Variant{"Name": v(name)}
	for _, k := range more {
		if k == "RSSI" {
			d[k] = v(int16(-50))
		} else {
			d[k] = v(true)
		}
	}
	return map[string]map[string]dbus.Variant{bluezDevice: d}
}

func newFakeBlue() *fakeBlue {
	buds := device("Baseus Some Buds", "Connected", "Paired", "ServicesResolved")
	buds[bluezDevice]["UUIDs"] = v([]string{sinkUUID})
	return &fakeBlue{
		objs: btObjects{
			budsAdapter:      {"org.bluez.Adapter1": {"Powered": v(true), "Discovering": v(false)}},
			padPath:          buds,
			padPath + "/fd0": {"org.bluez.MediaTransport1": {}},
		},
		found:   btObjects{sidePath: device("Some Buds", "RSSI")},
		on:      map[string]func() error{},
		reports: make(chan []byte, 8),
	}
}

func (f *fakeBlue) objects(ctx context.Context) (btObjects, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deaf > 0 {
		f.deaf--
		return nil, errors.New("no answer")
	}
	out := btObjects{}
	for p, ifaces := range f.objs {
		out[p] = map[string]map[string]dbus.Variant{}
		for i, props := range ifaces {
			out[p][i] = map[string]dbus.Variant{}
			for k, x := range props {
				out[p][i][k] = x
			}
		}
	}
	return out, ctx.Err()
}

func (f *fakeBlue) call(ctx context.Context, p, method string, args ...interface{}) error {
	name := path.Base(p) + " " + method[strings.LastIndex(method, ".")+1:]
	f.mu.Lock()
	f.calls = append(f.calls, name)
	extra := f.on[name]
	switch name {
	case "hci0 StartDiscovery":
		for p, d := range f.found {
			f.objs[p] = d
		}
	case "dev_other Connect":
		f.mu.Unlock()
		if extra != nil {
			_ = extra()
		}
		return dbus.Error{Name: "org.bluez.Error.Failed"}
	case "dev_side Connect":
		if _, ok := f.objs[sidePath]; !ok {
			f.mu.Unlock()
			return dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}
		}
		if f.refuse > 0 {
			f.refuse--
			f.mu.Unlock()
			if extra != nil {
				if err := extra(); err != nil {
					return err
				}
			}
			return dbus.Error{Name: "org.bluez.Error.Failed"}
		}
		d := f.objs[sidePath][bluezDevice]
		d["Connected"], d["ServicesResolved"] = v(true), v(true)
		f.objs[sidePath+"/service0001"] = map[string]map[string]dbus.Variant{
			"org.bluez.GattService1": {"UUID": v(partsKinds[0].service)}}
		f.objs[sideChar] = map[string]map[string]dbus.Variant{
			"org.bluez.GattCharacteristic1": {"UUID": v(partsKinds[0].notify), "Flags": v([]string{"notify"})}}
	case "dev_side Disconnect":
		if d := f.objs[sidePath]; d != nil {
			d[bluezDevice]["Connected"] = v(false)
		}
	case "hci0 RemoveDevice", "hci1 RemoveDevice":
		gone := string(args[0].(dbus.ObjectPath))
		for p := range f.objs {
			if string(p) == gone || strings.HasPrefix(string(p), gone+"/") {
				delete(f.objs, p)
			}
		}
	}
	f.mu.Unlock()
	if extra != nil {
		return extra()
	}
	return ctx.Err()
}

func (f *fakeBlue) reportsOf() <-chan []byte { return f.reports }
func (f *fakeBlue) called() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := strings.Join(f.calls, ", ")
	f.calls = nil
	return s
}

type fakeLink struct{ *fakeBlue }

func (l fakeLink) reports(string) (<-chan []byte, error) { return l.reportsOf(), nil }
func (l fakeLink) close()                                { l.closed++ }

type partsTest struct {
	*btTest
	f      *fakeBlue
	r      *partsReader
	sound  error
	during func(stop func(error)) // what the sound watch sees
}

const wholeVisit = "hci0 SetDiscoveryFilter, hci0 StartDiscovery, hci0 StopDiscovery, dev_side Connect, " +
	"char0002 StartNotify, dev_side Disconnect, hci0 RemoveDevice"

func newPartsTest(t *testing.T) *partsTest {
	p := &partsTest{btTest: newBtTest(t), f: newFakeBlue()}
	p.f.on["char0002 StartNotify"] = func() error {
		p.f.reports <- []byte{0xAA, 0x31, 1}
		p.f.reports <- []byte{0xAA, 2, 90, 0, 100, 1}
		return nil
	}
	p.reader()
	p.setLeftRight(true)
	p.connect()
	p.level(100)
	p.u.shown()
	return p
}

func (p *partsTest) reader() {
	ms := time.Millisecond
	p.r = newPartsReader(p.btTracker)
	p.r.limits = partsTimes{poll: ms, search: 40 * ms, second: 10 * ms, connect: 200 * ms, services: 40 * ms,
		report: 40 * ms, caseReport: 10 * ms, settle: ms, guard: 20 * ms, guardPoll: ms, cleanup: 200 * ms,
		again: ms, instant: 30 * ms, atOnce: 60 * ms, refused: 60 * ms, calm: 10 * ms}
	p.r.open = func() (partsLink, error) { p.f.opened++; return fakeLink{p.f}, nil }
	p.r.silent = func(context.Context) error { return p.sound }
	p.r.awake = func() func() { return func() {} }
	p.r.watch = func(ctx context.Context, stop func(error)) {
		if p.during != nil {
			p.during(stop)
		}
		<-ctx.Done()
	}
}

// pass lets time go by and looks as often as a visit needs to start.
func (p *partsTest) pass(seconds int64) string {
	p.Helper()
	p.clock += seconds
	for i := 0; i < 2; i++ {
		p.r.step()
	}
	if p.f.opened != p.f.closed {
		p.Errorf("a connection to BlueZ was left open")
	}
	return p.f.called()
}

func (p *partsTest) wantCalls(what, got, want string) {
	p.Helper()
	if got != want {
		p.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func (p *partsTest) reads() btReads {
	p.Helper()
	if r := p.st.Devices[padAddr]; r != nil && r.Reader != nil {
		return *r.Reader
	}
	return btReads{}
}

func (p *partsTest) wantClean() {
	p.Helper()
	p.f.mu.Lock()
	defer p.f.mu.Unlock()
	for o := range p.f.objs {
		if strings.HasPrefix(string(o), sidePath) {
			p.Errorf("left behind in BlueZ: %s", o)
		}
	}
	if p.leftover() != "" || len(p.hidden) != 0 {
		p.Errorf("still noted as connected: %q %v", p.leftover(), p.hidden)
	}
}

func TestPartsFrames(t *testing.T) {
	for in, want := range map[string]string{
		"\xaa\x02\x5a\x00\x64\x01": "left 90%, right 100%",
		"\xaa\x02\x00\x00\x64\x01": "right 100%", // left is in the case
		"\xaa\x02\x00\x00\x00\x01": "",
		"\xaa\x02\x65\x00\x64\x01": "",
		"\xaa\x02\x5a\x01\x64\x01": "",
		"\xaa\x02\x5a\x00\x64\x00": "",
		"\xaa\x02\x5a\x00\x64":     "",
		"\xba\x02\x5a\x00\x64\x01": "",
		"\xaa\x27\x28\x00":         "case 40%",
		"\xaa\x27\x28\x02":         "",
		"":                         "",
	} {
		l, ok := readAAFrame([]byte(in))
		if l.text() != want || ok != (want != "") {
			t.Errorf("% x: %q %v, want %q", in, l.text(), ok, want)
		}
	}
}

func TestPartsVisit(t *testing.T) {
	p := newPartsTest(t)
	p.wantCalls("a fresh connection is left alone", p.pass(10), "")
	p.wantCalls("a visit, listening only", p.pass(20), wholeVisit)
	p.wantClean()
	p.wantList("left and right in place of the one value", "Pad left 90%, right 100%")
	if got, want := p.partsOf(strings.ToLower(padAddr)), (partsReply{OK: true, Left: pct(90), Right: pct(100)}); !reflect.DeepEqual(got, want) {
		t.Errorf("for the Bluetooth page: %+v", got)
	}
	p.wantCalls("not again within the hour", p.pass(3000), "")
	p.wantCalls("again after it", p.pass(700), wholeVisit)
	p.disconnect()
	p.connect()
	if got := p.partsOf(padAddr); !reflect.DeepEqual(got, partsReply{OK: true}) {
		t.Errorf("kept across connections: %+v", got)
	}
	p.wantCalls("not right after a reconnect", p.pass(60), "")
	p.wantCalls("but a while after", p.pass(600), wholeVisit)
}

func TestPartsOffByDefault(t *testing.T) {
	p := newPartsTest(t)
	p.restart(filepath.Join(t.TempDir(), "b.json"), nil, nil)
	p.reader()
	p.connect()
	p.wantCalls("nothing is done unasked", p.pass(100), "")
	if p.leftRightOn() || p.f.opened != 0 {
		t.Error("on by itself")
	}
}

func TestPartsSwitchOffDropsThem(t *testing.T) {
	p := newPartsTest(t)
	p.pass(30)
	p.setLeftRight(false)
	p.wantList("the one value is back", "Pad 100%")
	p.wantCalls("no visits", p.pass(9000), "")
}

func TestPartsGetOld(t *testing.T) {
	p := newPartsTest(t)
	p.pass(30)
	p.sound = errSound
	p.level(90)
	p.pass(3000)
	p.wantList("still fresh", "Pad left 90%, right 100%")
	p.pass(1000)
	p.wantList("too old", "Pad 90%")
}

func TestPartsGiveWayToALowerValue(t *testing.T) {
	p := newPartsTest(t)
	p.pass(30)
	p.level(70)
	p.wantList("the one value has fallen below both", "Pad 70%")
}

func TestPartsOnlyInSilence(t *testing.T) {
	p := newPartsTest(t)
	p.sound = errSound
	p.wantCalls("music", p.pass(30), "")
	p.sound = nil
	p.wantCalls("looks again only after a minute", p.pass(15), "")
	p.r.step()
	p.setCall(true)
	p.wantCalls("a call", p.pass(100), "")
	p.setCall(false)
	p.clock += 100
	p.r.step()
	p.wantCalls("one silent moment is not enough", p.f.called(), "")
	p.r.step()
	p.wantCalls("silence", p.f.called(), wholeVisit)
}

func TestPartsStopWhenSoundStarts(t *testing.T) {
	ends := map[string]func(p *partsTest, stop func(error)){
		"music": func(p *partsTest, stop func(error)) { stop(errSound) },
		"call":  func(p *partsTest, stop func(error)) { p.setCall(true) },
		"off":   func(p *partsTest, stop func(error)) { p.setLeftRight(false) },
	}
	for name, end := range ends {
		for _, at := range []string{"hci0 StartDiscovery", "dev_side Connect", "char0002 StartNotify"} {
			t.Run(name+" at "+at, func(t *testing.T) {
				p := newPartsTest(t)
				var stop func(error)
				got := make(chan struct{})
				p.during = func(s func(error)) { stop = s; close(got) }
				p.f.on[at] = func() error { <-got; end(p, stop); return context.Canceled }
				calls := p.pass(30)
				if !strings.Contains(calls, "StopDiscovery") {
					t.Errorf("the search goes on: %s", calls)
				}
				if strings.Contains(calls, "Connect") && !strings.Contains(calls, "Disconnect, hci0 RemoveDevice") {
					t.Errorf("not disconnected: %s", calls)
				}
				if at == "hci0 StartDiscovery" { // BlueZ drops what a search found by itself
					p.f.objs = btObjects{}
				}
				p.wantClean()
				if r := p.reads(); r.Fails != 0 || r.Stop != "" {
					t.Errorf("counted as a failure: %+v", r)
				}
				p.wantList("no levels from it", "Pad 100%")
			})
		}
	}
}

func TestPartsGiveUpAfterFailures(t *testing.T) {
	p := newPartsTest(t)
	p.f.found = nil
	for i := 0; i < partsTries; i++ {
		p.wantCalls("a try", p.pass(700), "hci0 SetDiscoveryFilter, hci0 StartDiscovery, hci0 StopDiscovery")
	}
	p.wantCalls("given up", p.pass(9000), "")
	p.disconnect()
	p.connect()
	p.wantCalls("also when it connects again", p.pass(9000), "")
	p.setLeftRight(false)
	p.setLeftRight(true)
	if p.pass(100) == "" {
		t.Error("the switch gives a new chance")
	}
}

func TestPartsSuccessForgetsFailures(t *testing.T) {
	p := newPartsTest(t)
	p.f.found = nil
	p.pass(700)
	p.pass(700)
	p.f.found = btObjects{sidePath: device("Some Buds", "RSSI")}
	p.pass(700)
	if r := p.reads(); r.Fails != 0 || !r.OK {
		t.Errorf("%+v", r)
	}
}

func TestPartsConnectFails(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["dev_side Connect"] = func() error { return errors.New("refused") }
	p.pass(30)
	p.wantClean()
	if r := p.reads(); r.Fails != 1 {
		t.Errorf("%+v", r)
	}
}

func TestPartsNoValidReport(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["char0002 StartNotify"] = func() error { p.f.reports <- []byte{0xAA, 2, 200, 0, 100, 1}; return nil }
	p.pass(30)
	p.wantClean()
	p.wantList("nothing is guessed", "Pad 100%")
	if r := p.reads(); r.Fails != 1 {
		t.Errorf("%+v", r)
	}
}

func TestPartsLevelsOfSomeoneElse(t *testing.T) {
	p := newPartsTest(t)
	p.level(30)
	p.pass(30)
	p.wantList("they do not fit", "Pad 30%")
}

func TestPartsOtherDevicesAreAskedOnce(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["dev_side Connect"] = func() error {
		p.f.set(sidePath+"/service0001", "org.bluez.GattService1", "UUID", "0000180f-0000-1000-8000-00805f9b34fb")
		return nil
	}
	p.pass(30)
	p.wantClean()
	p.wantCalls("another service", p.pass(9000), "")

	p = newPartsTest(t)
	p.f.set(padPath, bluezDevice, "UUIDs", []string{"00001124-0000-1000-8000-00805f9b34fb"})
	p.wantCalls("a keyboard: not even a search", p.pass(30), "")
	if p.reads().Stop != "other" {
		t.Errorf("%+v", p.reads())
	}
}

func TestPartsSameName(t *testing.T) {
	two := func(objs btObjects, name string, more ...string) {
		objs["/org/bluez/hci0/dev_two"] = device(name, more...)
	}
	for what, prepare := range map[string]func(f *fakeBlue){
		"two found":      func(f *fakeBlue) { two(f.found, "Baseus Some Buds", "RSSI") },
		"another paired": func(f *fakeBlue) { two(f.objs, "Baseus Some Buds", "Paired") },
	} {
		p := newPartsTest(t)
		prepare(p.f)
		if calls := p.pass(30); strings.Contains(calls, "Connect") {
			t.Errorf("%s: %s", what, calls)
		}
	}
	p := newPartsTest(t)
	two(p.f.found, "Other Buds", "RSSI")
	two(p.f.objs, "Baseus Some Buds") // left from an earlier search, not there now
	delete(p.f.found, "/org/bluez/hci0/dev_two")
	p.wantCalls("others do not matter", p.pass(30), wholeVisit)
}

func TestPartsNotWhileBluetoothIsBusy(t *testing.T) {
	p := newPartsTest(t)
	p.f.set(budsAdapter, "org.bluez.Adapter1", "Discovering", true)
	p.wantCalls("the user is searching", p.pass(30), "")
	if r := p.reads(); r.Fails != 0 {
		t.Errorf("%+v", r)
	}
}

func TestPartsLostInAVisitEndsItForGood(t *testing.T) {
	gone := func(p *partsTest) { p.disconnect(); p.f.set(padPath, bluezDevice, "Connected", false) }
	for what, at := range map[string]string{"search": "hci0 StartDiscovery", "visit": "char0002 StartNotify"} {
		p := newPartsTest(t)
		p.f.on[at] = func() error { gone(p); return nil }
		p.pass(30)
		if p.reads().Stop != "lost" {
			t.Errorf("%s: %+v", what, p.reads())
		}
	}
	// still connected but without its sound channel: not put away
	p := newPartsTest(t)
	p.f.on["hci0 RemoveDevice"] = func() error {
		p.f.mu.Lock()
		delete(p.f.objs, padPath+"/fd0")
		p.f.mu.Unlock()
		return nil
	}
	p.pass(30)
	if p.reads().Stop != "lost" {
		t.Errorf("sound channel: %+v", p.reads())
	}
	p.wantCalls("no more visits", p.pass(90000), "")
}

// putAway has the earbuds disconnect soon after a visit, and connects them again.
func (p *partsTest) putAway() {
	once := sync.OnceFunc(func() { p.f.set(padPath, bluezDevice, "Connected", false); p.disconnect() })
	p.r.looked = once
	p.pass(700)
	p.r.looked = nil
	p.f.set(padPath, bluezDevice, "Connected", true)
	p.connect()
	p.level(100)
}

func TestPartsPutAwayAfterAVisit(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.guard = 100 * time.Millisecond
	p.putAway()
	if r := p.reads(); r.Stop != "" || r.Lost != 1 {
		t.Fatalf("the first time is a pause: %+v", r)
	}
	p.wantCalls("not on that day", p.pass(80000), "")
	p.wantList("and it says so", "Pad 100% paused")
	if p.leftRightReply().Stopped {
		t.Error("a pause is no stop")
	}
	p.restart(p.file, map[string]btFacts{padPath: facts(true)}, map[string]btLevels{padPath: {Level: pct(100)}})
	p.reader()
	p.r.limits.guard = 100 * time.Millisecond
	p.wantCalls("also after a restart", p.pass(100), "")
	p.clock += 7000
	p.putAway()
	if p.reads().Stop != "lost" {
		t.Fatalf("the second time ends it: %+v", p.reads())
	}
	p.wantCalls("for good", p.pass(200000), "")
	p.wantList("and it says so", "Pad 100% stopped")
	if !p.leftRightReply().Stopped {
		t.Error("the settings do not know")
	}
	p.setLeftRight(false)
	p.wantList("switched off: nothing to say", "Pad 100%")
	p.setLeftRight(true)
	if p.leftRightReply().Stopped || p.pass(100) == "" {
		t.Error("the switch gives a new chance")
	}
}

func TestPartsPauseWithTheClockSetBack(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.guard = 100 * time.Millisecond
	p.putAway()
	p.clock -= 10 * 86400
	p.pass(100)
	if p.pass(90000) == "" {
		t.Errorf("paused for more than a day: %+v, clock %d, quiet %d", p.reads(), p.clock, p.r.quiet)
	}
}

func TestPartsOtherDevicesSayNothing(t *testing.T) {
	p := newPartsTest(t)
	p.f.set(padPath, bluezDevice, "UUIDs", []string{"00001124-0000-1000-8000-00805f9b34fb"})
	p.pass(30)
	p.wantList("a keyboard", "Pad 100%")
	if p.leftRightReply().Stopped {
		t.Error("nothing was stopped")
	}
}

func TestPartsAfterACrash(t *testing.T) {
	p := newPartsTest(t)
	g := partsTarget{path: padPath, addr: padAddr, turn: p.devs[padPath].turn}
	p.startVisit(g, func(error) {})
	p.link(g, sidePath)
	p.f.objs[sidePath] = device("Some Buds", "Connected")
	p.restart(p.file, map[string]btFacts{padPath: facts(true), sidePath: facts(true)}, nil)
	p.reader()
	if len(p.devs) != 1 {
		t.Error("the low energy side is no device of its own")
	}
	p.wantCalls("the old link is ended, no new visit", p.pass(30), "dev_side Disconnect, hci0 RemoveDevice")
	p.wantClean()
	if r := p.reads(); r.Fails != 1 {
		t.Errorf("a crash counts as a failure: %+v", r)
	}
}

func TestPartsNeverRemovesAPairedDevice(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["char0002 StartNotify"] = func() error { p.f.set(sidePath, bluezDevice, "Paired", true); return nil }
	if calls := p.pass(30); strings.Contains(calls, "RemoveDevice") {
		t.Error(calls)
	}
}

func TestPartsLowNotices(t *testing.T) {
	p := newPartsTest(t)
	report := func(left, right byte) {
		p.f.on["char0002 StartNotify"] = func() error { p.f.reports <- []byte{0xAA, 2, left, 0, right, 1}; return nil }
	}
	p.level(40)
	report(20, 45)
	p.pass(30)
	p.want("the lower side warns", "popup Pad, left: 20% battery left", "Pad, left: 20% battery left")
	p.sound = errSound
	p.pass(4000)
	p.want("too old: the one value is not low", "", "")
	p.sound = nil
	report(18, 40)
	p.pass(100)
	p.want("the same low level does not warn again", "", "")
	report(10, 35)
	p.pass(3700)
	p.want("the next step does", "popup Pad, left: 10% battery left. Charge it soon.", "Pad, left: 10% battery left. Charge it soon.")
}

func TestPartsStopEndsAVisit(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.search = time.Minute
	p.f.found = nil
	started := make(chan struct{})
	p.f.on["hci0 StartDiscovery"] = func() error { close(started); return nil }
	p.clock += 30
	done := make(chan struct{})
	go func() { p.r.step(); p.r.step(); close(done) }()
	<-started
	p.r.stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the visit goes on")
	}
	if calls := p.f.called(); !strings.Contains(calls, "StopDiscovery") {
		t.Error(calls)
	}
}

func TestSilentList(t *testing.T) {
	for in, silent := range map[string]bool{
		"Sink #1\n\tState: SUSPENDED\nSink #2\n\tState: IDLE\n": true,
		"Sink #1\n\tState: SUSPENDED\n\tState: RUNNING\n":       false,
		"": false,
	} {
		if (silentList(in) == nil) != silent {
			t.Errorf("%q", in)
		}
	}
}

func TestSoundEvent(t *testing.T) {
	for in, want := range map[string][2]bool{
		"Event 'new' on sink-input #5":      {true, true},
		"Event 'new' on source-output #5":   {true, true},
		"Event 'change' on sink-input #5":   {false, true},
		"Event 'change' on sink #1":         {false, true},
		"Event 'new' on client #77":         {false, false},
		"Event 'remove' on source-output 3": {false, true},
	} {
		if starts, look := soundEvent(in); [2]bool{starts, look} != want {
			t.Errorf("%s: %v %v", in, starts, look)
		}
	}
}

func TestReportValue(t *testing.T) {
	sig := func(p string, props map[string]dbus.Variant) *dbus.Signal {
		return &dbus.Signal{Path: dbus.ObjectPath(p), Body: []interface{}{"org.bluez.GattCharacteristic1", props, []string{}}}
	}
	if got := reportValue(sig(sideChar, map[string]dbus.Variant{"Value": v([]byte{1, 2})}), sideChar); len(got) != 2 {
		t.Errorf("%v", got)
	}
	if reportValue(sig(sideChar, map[string]dbus.Variant{"Notifying": v(true)}), sideChar) != nil ||
		reportValue(sig(sidePath, map[string]dbus.Variant{"Value": v([]byte{1})}), sideChar) != nil {
		t.Error("not a report")
	}
}

func TestPartsGuardEndsWithTheRealTime(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.guard = 200 * time.Millisecond
	first := true
	p.r.looked = func() { // once in the guard
		if first {
			first = false
			p.clock += 7200 // the phone slept: its timers stood still
			p.f.set(padPath, bluezDevice, "Connected", false)
		}
	}
	p.pass(30)
	if p.reads().Stop != "" {
		t.Errorf("put away two hours later: %+v", p.reads())
	}
}

func TestPartsWarnAgainAfterACharge(t *testing.T) {
	p := newPartsTest(t)
	report := func(left, right byte) {
		p.f.on["char0002 StartNotify"] = func() error { p.f.reports <- []byte{0xAA, 2, left, 0, right, 1}; return nil }
	}
	p.level(40)
	report(20, 45)
	p.pass(30)
	p.u.shown()
	p.disconnect()
	p.connect()
	p.level(40)
	report(18, 45)
	p.pass(700)
	p.want("only connected again", "banner Pad connected - 40%", "")
	p.disconnect()
	p.connect()
	p.level(100)
	p.u.shown()
	p.sound = errSound
	p.pass(9000)
	p.level(40)
	p.sound = nil
	p.pass(100)
	p.want("low again after a charge", "popup Pad, left: 18% battery left", "Pad, left: 18% battery left")
}

func TestPartsTidyWaitsForBluetooth(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["char0002 StartNotify"] = func() error { p.f.set(budsAdapter, "org.bluez.Adapter1", "Powered", false); return nil }
	if calls := p.pass(30); strings.Contains(calls, "RemoveDevice") {
		t.Errorf("BlueZ refuses that while Bluetooth is off: %s", calls)
	}
	before := p.f.opened
	for i := 0; i < 8; i++ {
		p.pass(8)
	}
	if n := p.f.opened - before; n > 2 {
		t.Errorf("%d connections in a minute", n)
	}
	if p.leftover() == "" {
		t.Error("forgotten")
	}
	p.f.mu.Lock()
	adapter := p.f.objs[budsAdapter]
	delete(p.f.objs, budsAdapter) // starting up: BlueZ is there, its adapter not yet
	side := p.f.objs[sidePath]
	delete(p.f.objs, sidePath)
	p.f.mu.Unlock()
	p.pass(100)
	if p.leftover() == "" {
		t.Error("forgotten without an adapter")
	}
	p.f.mu.Lock()
	adapter["org.bluez.Adapter1"]["Powered"] = v(true)
	p.f.objs["/org/bluez/hci1"] = adapter // it may come back under another number
	p.f.objs["/org/bluez/hci1/dev_side"] = side
	p.f.mu.Unlock()
	if calls := p.pass(100); !strings.Contains(calls, "hci1 RemoveDevice") || p.leftover() != "" {
		t.Errorf("not removed: %s", calls)
	}
}

func TestPartsSoundLostDuringTheSearch(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["hci0 StartDiscovery"] = func() error {
		p.disconnect()
		p.f.set(padPath, bluezDevice, "Connected", false)
		return nil
	}
	if calls := p.pass(30); strings.Contains(calls, "Connect") {
		t.Errorf("went on without the earbuds: %s", calls)
	}
	if p.reads().Stop != "lost" {
		t.Errorf("%+v", p.reads())
	}
}

func TestPartsDisconnectAlsoWhenBlueZIsSlow(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["char0002 StartNotify"] = func() error { p.f.deaf = 2; return errors.New("no answer") }
	calls := p.pass(30)
	if !strings.Contains(calls, "dev_side Disconnect") {
		t.Errorf("still connected: %s", calls)
	}
	p.wantClean()
}

func TestPlainErrorsNameNoDevice(t *testing.T) {
	err := dbus.Error{Name: "org.bluez.Error.Failed", Body: []interface{}{"/org/bluez/hci0/dev_00_00"}}
	if got := plainError(err); got != "org.bluez.Error.Failed" {
		t.Error(got)
	}
}

func TestPartsBluetoothOffIsNoLoss(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["hci0 RemoveDevice"] = func() error {
		p.f.set(budsAdapter, "org.bluez.Adapter1", "Powered", false)
		p.f.set(padPath, bluezDevice, "Connected", false)
		return nil
	}
	p.pass(30)
	if r := p.reads(); r.Stop != "" || r.Lost != 0 {
		t.Errorf("%+v", r)
	}
}

// The lock is held while the home screen takes a notice, for seconds at times.
func TestPartsCallDoesNotWaitForTheHomeScreen(t *testing.T) {
	p := newPartsTest(t)
	ctx, halt := context.WithCancelCause(context.Background())
	p.startVisit(partsTarget{path: padPath, addr: padAddr, turn: p.devs[padPath].turn}, halt)
	p.mu.Lock()
	done := make(chan struct{})
	go func() { p.setCall(true); close(done) }()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("the visit goes on")
	}
	p.mu.Unlock()
	<-done
}

// A file of the version before, without anything about left and right.
func TestPartsKeepWhatTheVersionBeforeSaved(t *testing.T) {
	p := newPartsTest(t)
	file := filepath.Join(t.TempDir(), "bluetooth.json")
	old := map[string]interface{}{"noticesOff": true, "devices": map[string]interface{}{
		padAddr: map[string]interface{}{"warned": 20, "levels": map[string]int{"level": 15}, "seen": p.clock - 60}}}
	if err := writeJSONAtomic(file, old); err != nil {
		t.Fatal(err)
	}
	p.restart(file, map[string]btFacts{padPath: facts(false)}, nil)
	p.wantList("the last level", "Pad 15% 60 s ago")
	if p.noticesOn() || p.leftRightOn() || p.st.Devices[padAddr].Warned != 20 {
		t.Errorf("%+v", p.st)
	}
}

// The Bluetooth levels, the drain warnings and the reminder share the home
// screen: each clears and changes only what is its own.
func TestNoticesKeepApart(t *testing.T) {
	owners := []string{notifyOwner, noteOwner, remindOwner}
	var list []listedNotice
	for i, o := range owners {
		list = append(list, listedNotice{ID: uint32(i + 1), Hints: map[string]dbus.Variant{"x-nemo-owner": v(o)}})
	}
	for i, o := range owners {
		if got := ownNotices(list, o); !reflect.DeepEqual(got, []uint32{uint32(i + 1)}) {
			t.Errorf("%s: %v", o, got)
		}
	}
}

func TestPartsASpeakerIsNoProblem(t *testing.T) {
	p := newPartsTest(t)
	p.f.found = nil
	for i := 0; i < partsTries; i++ {
		p.pass(700)
	}
	if p.reads().Stop != "failed" {
		t.Fatalf("%+v", p.reads())
	}
	p.wantList("it never told left and right", "Pad 100%")
	if p.leftRightReply().Stopped {
		t.Error("the settings speak of problems")
	}
}

func TestPartsStoppedEarbudsSaySo(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["char0002 StartNotify"] = nil // the right service, but silent
	for i := 0; i < partsTries; i++ {
		p.f.found = btObjects{sidePath: device("Some Buds", "RSSI")}
		p.pass(700)
	}
	p.wantList("earbuds of the right kind", "Pad 100% stopped")
}

func TestPartsLostInAVisitAndThenAsleep(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["char0002 StartNotify"] = func() error {
		p.disconnect()
		p.f.set(padPath, bluezDevice, "Connected", false)
		return nil
	}
	p.f.on["hci0 RemoveDevice"] = func() error {
		time.AfterFunc(100*time.Millisecond, func() { p.mu.Lock(); p.clock += 300; p.mu.Unlock() })
		return nil
	}
	p.r.limits.settle = 200 * time.Millisecond
	p.r.limits.guard = time.Millisecond
	p.pass(30)
	if p.reads().Stop != "lost" {
		t.Errorf("%+v", p.reads())
	}
}

// Put away: the sound channel can close some seconds before the connection.
func TestPartsPutAwaySlowly(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.guard = 300 * time.Millisecond
	p.r.limits.settle = 10 * time.Millisecond
	p.r.looked = sync.OnceFunc(func() {
		p.f.mu.Lock()
		delete(p.f.objs, padPath+"/fd0")
		p.f.mu.Unlock()
		time.AfterFunc(25*time.Millisecond, func() { p.f.set(padPath, bluezDevice, "Connected", false) })
	})
	p.pass(30)
	if r := p.reads(); r.Stop != "" || r.Pause == 0 {
		t.Errorf("not a pause: %+v", r)
	}
}

func TestPartsAnOldLossIsForgotten(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.guard = 100 * time.Millisecond
	p.putAway()
	p.clock += partsForget + 1
	p.putAway()
	if r := p.reads(); r.Stop != "" || r.Lost != 1 {
		t.Fatalf("a week later it is the first time again: %+v", r)
	}
}

func TestPartsNeverAnswered(t *testing.T) {
	for icon, want := range map[string]string{"audio-headset": "Pad 100% none", "audio-card": "Pad 100%"} {
		p := newPartsTest(t)
		p.device(padPath, deviceFacts(map[string]dbus.Variant{"Icon": v(icon)}))
		p.f.mu.Lock()
		p.f.found = nil
		p.f.mu.Unlock()
		for i := 0; i < partsTries; i++ {
			p.pass(700)
		}
		if r := p.reads(); r.Stop != "failed" {
			t.Fatalf("%s: %+v", icon, r)
		}
		p.wantList(icon, want)
		if p.leftRightReply().Stopped {
			t.Errorf("%s: nothing was stopped that ever worked", icon)
		}
	}
}

// ---------- a busy radio ----------

func (p *partsTest) refuse(n int) {
	p.f.mu.Lock()
	p.f.refuse = n
	p.f.mu.Unlock()
}

func TestPartsConnectWaitsForAGap(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.atOnce, p.r.limits.refused = time.Minute, time.Minute
	p.refuse(5)
	calls := p.pass(30)
	if strings.Count(calls, "dev_side Connect") != 6 || strings.Count(calls, "StartDiscovery") != 1 {
		t.Error(calls)
	}
	p.wantClean()
	p.wantList("it got through", "Pad left 90%, right 100%")
	if r := p.reads(); r.Busy != 0 || !r.OK {
		t.Errorf("%+v", r)
	}
}

func TestPartsABusyRadioIsNoFailure(t *testing.T) {
	p := newPartsTest(t)
	// each wait is longer, up to an hour
	for i, wait := range []int64{30, 600, 1200, 2400, 3600, 3600} {
		if i > 0 {
			p.wantCalls("too early", p.pass(wait-100), "")
			wait = 100
		}
		p.refuse(1 << 30)
		if calls := p.pass(wait); strings.Count(calls, "dev_side Connect") < 3 {
			t.Fatalf("visit %d: %s", i+1, calls)
		}
		p.wantClean()
	}
	if r := p.reads(); r.Fails != 0 || r.Stop != "" || r.Lost != 0 {
		t.Errorf("%+v", r)
	}
	p.refuse(0)
	p.pass(3700)
	p.wantList("the radio is free again", "Pad left 90%, right 100%")
	if r := p.reads(); r.Busy != 0 {
		t.Errorf("%+v", r)
	}
}

func TestPartsASlowRefusalIsAFailure(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["dev_side Connect"] = func() error {
		time.Sleep(80 * time.Millisecond)
		return dbus.Error{Name: "org.bluez.Error.Failed"}
	}
	if calls := p.pass(30); strings.Count(calls, "dev_side Connect") != 1 {
		t.Error(calls)
	}
	if r := p.reads(); r.Fails != 1 || r.Busy != 0 {
		t.Errorf("%+v", r)
	}
}

func TestPartsWaitingForAGapEndsAtOnce(t *testing.T) {
	for what, end := range map[string]func(p *partsTest){
		"a call":       func(p *partsTest) { p.setCall(true) },
		"off":          func(p *partsTest) { p.setLeftRight(false) },
		"disconnected": func(p *partsTest) { p.f.set(padPath, bluezDevice, "Connected", false); p.disconnect() },
	} {
		p := newPartsTest(t)
		p.r.limits.instant, p.r.limits.atOnce, p.r.limits.refused = time.Second, time.Minute, time.Minute
		p.refuse(1 << 30)
		tries := 0
		p.f.on["dev_side Connect"] = func() error {
			if tries++; tries == 30 { // well after the search
				end(p)
			}
			return nil
		}
		start := time.Now()
		p.pass(30)
		if d := time.Since(start); d > 10*time.Second || tries > 33 {
			t.Errorf("%s: went on for %v, %d tries", what, d, tries)
		}
		p.wantClean()
		if r := p.reads(); r.Fails != 0 || r.Stop != "" || r.Lost != 0 {
			t.Errorf("%s: %+v", what, r)
		}
	}
}

// BlueZ forgets a device with a passing address after half a minute.
func TestPartsSearchesAgainWhenBlueZForgot(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.atOnce, p.r.limits.refused = time.Minute, time.Minute
	p.refuse(4)
	tries := 0
	p.f.on["dev_side Connect"] = func() error {
		if tries++; tries == 3 {
			p.f.mu.Lock()
			delete(p.f.objs, sidePath)
			p.f.found = btObjects{sidePath: device("Some Buds", "RSSI")}
			p.f.mu.Unlock()
		}
		return nil
	}
	if calls := p.pass(30); strings.Count(calls, "StartDiscovery") != 2 || strings.Count(calls, "StopDiscovery") != 2 {
		t.Error(calls)
	}
	p.wantClean()
	p.wantList("read in the end", "Pad left 90%, right 100%")
}

func TestPartsWaitsUntilTheSoundConnectionStands(t *testing.T) {
	for what, change := range map[string]func(p *partsTest, up bool){
		"half connected": func(p *partsTest, up bool) {
			p.f.set(padPath, bluezDevice, "ServicesResolved", up)
			p.f.mu.Lock()
			defer p.f.mu.Unlock()
			if delete(p.f.objs, padPath+"/fd0"); up {
				p.f.objs[padPath+"/fd0"] = map[string]map[string]dbus.Variant{"org.bluez.MediaTransport1": {}}
			}
		},
		"channel": func(p *partsTest, up bool) {
			p.f.mu.Lock()
			defer p.f.mu.Unlock()
			if delete(p.f.objs, padPath+"/fd0"); up {
				p.f.objs[padPath+"/fd0"] = map[string]map[string]dbus.Variant{"org.bluez.MediaTransport1": {}}
			}
		},
	} {
		p := newPartsTest(t)
		change(p, false)
		p.wantCalls(what+" missing", p.pass(30), "")
		p.wantCalls(what+" still missing", p.pass(100), "")
		if r := p.reads(); r != (btReads{}) {
			t.Errorf("%s: no visit was made: %+v", what, r)
		}
		change(p, true)
		p.wantCalls(what+" there", p.pass(100), wholeVisit)
	}
	// BlueZ leaves ServicesResolved false for earbuds that connected by themselves
	p := newPartsTest(t)
	p.f.set(padPath, bluezDevice, "ServicesResolved", false)
	p.wantCalls("the music channel is proof enough", p.pass(30), wholeVisit)
	// a headset for calls has no such channel
	p = newPartsTest(t)
	p.f.set(padPath, bluezDevice, "UUIDs", []string{"0000111e-0000-1000-8000-00805f9b34fb"})
	p.f.mu.Lock()
	delete(p.f.objs, padPath+"/fd0")
	p.f.mu.Unlock()
	p.f.set(padPath, bluezDevice, "ServicesResolved", false)
	p.wantCalls("not yet", p.pass(30), "")
	p.wantCalls("connected long enough", p.pass(100), wholeVisit)
}

func TestPartsLooksTwiceAtTheSameConnection(t *testing.T) {
	p := newPartsTest(t)
	p.clock += 30
	p.r.step()
	p.disconnect()
	p.connect()
	p.clock += 30
	p.r.step()
	p.wantCalls("the first look was at the connection before", p.f.called(), "")
	p.r.step()
	p.wantCalls("the second at this one", p.f.called(), wholeVisit)
}

func TestPartsTheLogNamesTheStep(t *testing.T) {
	var out strings.Builder
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	for want, prepare := range map[string]func(p *partsTest){
		"search: its low energy side did not show up": func(p *partsTest) { p.f.found = nil },
		"connect: the radio was busy":                 func(p *partsTest) { p.refuse(1 << 30) },
		"services: its services did not get known": func(p *partsTest) {
			p.f.on["dev_side Connect"] = func() error { p.f.set(sidePath, bluezDevice, "ServicesResolved", false); return nil }
		},
		"report: it did not report left and right": func(p *partsTest) { p.f.on["char0002 StartNotify"] = nil },
		"report: sound or a call has started": func(p *partsTest) {
			p.f.on["char0002 StartNotify"] = func() error { p.setCall(true); return nil }
		},
		"report: org.bluez.Error.Failed": func(p *partsTest) {
			p.f.on["char0002 StartNotify"] = func() error {
				return dbus.Error{Name: "org.bluez.Error.Failed", Body: []interface{}{sideChar}}
			}
		},
	} {
		p := newPartsTest(t)
		prepare(p)
		out.Reset()
		p.pass(30)
		if !strings.Contains(out.String(), "left and right: "+want) || strings.Contains(out.String(), "dev_") {
			t.Errorf("want %q, got %q", want, out.String())
		}
	}
}

// goAway has the earbuds disconnect.
func (p *partsTest) goAway() {
	p.f.set(padPath, bluezDevice, "Connected", false)
	p.disconnect()
}

func (p *partsTest) onConnect(f func(try int) error) {
	tries := 0
	p.f.on["dev_side Connect"] = func() error { tries++; return f(tries) }
}

// What can have been our doing counts as a loss, the rest does not.
func TestPartsWhichLossCounts(t *testing.T) {
	const ms = time.Millisecond
	const calm, slow = 150 * ms, 150 * ms // slow is more than a refusal here
	for _, c := range []struct {
		what string
		// what a connect does, by the time since the first one; true: it ends
		connect func(p *partsTest, since time.Duration, try int) error
		through int // the try that gets through
		lost    bool
	}{
		{"soon after the search", func(p *partsTest, since time.Duration, try int) error {
			if try == 2 {
				p.goAway()
			}
			return nil
		}, 0, true},
		{"long after it, all refused", func(p *partsTest, since time.Duration, try int) error {
			if since > 2*calm {
				p.goAway()
			}
			return nil
		}, 0, false},
		{"in a try that was more than a refusal", func(p *partsTest, since time.Duration, try int) error {
			if since > 2*calm {
				time.Sleep(slow)
				p.goAway()
			}
			return nil
		}, 0, true},
		{"in a slow try that BlueZ could not start", func(p *partsTest, since time.Duration, try int) error {
			if since > 2*calm {
				time.Sleep(slow)
				p.goAway()
				return dbus.Error{Name: "org.bluez.Error.Failed", Body: []interface{}{"Input/output error"}}
			}
			return nil
		}, 0, false},
		{"in a try without an answer", func(p *partsTest, since time.Duration, try int) error {
			if since > 2*calm {
				p.setCall(true)
				p.goAway()
				return context.Canceled
			}
			return nil
		}, 0, true},
		{"in a long try that a call ends", func(p *partsTest, since time.Duration, try int) error {
			if try == 5 {
				time.Sleep(2 * calm)
				p.setCall(true)
				p.goAway()
				return context.Canceled
			}
			return nil
		}, 5, true},
		{"after it got through late", func(p *partsTest, since time.Duration, try int) error {
			p.f.mu.Lock()
			through := p.f.refuse == 0
			if since > 2*calm {
				p.f.refuse = 0 // the next one
			}
			p.f.mu.Unlock()
			if through {
				p.goAway()
			}
			return nil
		}, 0, true},
	} {
		p := newPartsTest(t)
		p.r.limits.instant, p.r.limits.atOnce, p.r.limits.refused, p.r.limits.calm = 100*ms, time.Minute, time.Minute, calm
		p.r.limits.connect = time.Minute
		p.refuse(1 << 30)
		if c.through > 0 {
			p.refuse(c.through - 1)
		}
		var start time.Time
		p.onConnect(func(try int) error {
			if try == 1 {
				start = time.Now()
			}
			return c.connect(p, time.Since(start), try)
		})
		p.pass(30)
		p.wantClean()
		if r := p.reads(); (r.Stop == "lost") != c.lost {
			t.Errorf("%s: %+v", c.what, r)
		}
	}
}

// What was sent keeps its effect for a while: a slow try, and a second search.
func TestPartsLossSoonAfterSomethingWasSent(t *testing.T) {
	const ms = time.Millisecond
	for _, second := range []bool{false, true} {
		p := newPartsTest(t)
		p.r.limits.instant, p.r.limits.atOnce, p.r.limits.refused, p.r.limits.calm = 100*ms, time.Minute, time.Minute, 400*ms
		p.refuse(1 << 30)
		var start time.Time
		sent := 0
		p.onConnect(func(try int) error {
			switch {
			case try == 1:
				start = time.Now()
			case sent > 0 && try > sent+1:
				p.goAway()
			case sent == 0 && time.Since(start) > 500*ms:
				if sent = try; !second {
					time.Sleep(150 * ms)
					break
				}
				p.f.mu.Lock()
				delete(p.f.objs, sidePath)
				p.f.mu.Unlock()
			}
			return nil
		})
		p.pass(30)
		p.wantClean()
		if r := p.reads(); r.Stop != "lost" {
			t.Errorf("second search %v: %+v", second, r)
		}
	}
}

// Refused first, then real tries that fail: at times the radio was taken back,
// but not every time.
func TestPartsRealFailuresAfterWaitingEndIt(t *testing.T) {
	p := newPartsTest(t)
	p.r.limits.refused = time.Minute
	p.r.limits.connect = time.Minute
	p.st.Devices[padAddr].Reader = &btReads{Late: partsLate - 1}
	p.pass(3700)
	if r := p.reads(); !r.OK || r.Late != 0 {
		t.Fatalf("a success forgets them: %+v", r)
	}
	for i := 1; i <= partsLate; i++ {
		p.refuse(2)
		p.onConnect(func(try int) error {
			if try > 2 {
				time.Sleep(80 * time.Millisecond)
				return dbus.Error{Name: "org.bluez.Error.Failed"}
			}
			return nil
		})
		p.pass(3700)
		if r := p.reads(); r.Fails != 0 || (r.Stop != "") != (i == partsLate) {
			t.Fatalf("visit %d: %+v", i, r)
		}
	}
}

// However long that answer took, nothing was sent.
func TestPartsASlowAnswerThatItCouldNotStart(t *testing.T) {
	p := newPartsTest(t)
	p.f.on["dev_side Connect"] = func() error {
		time.Sleep(80 * time.Millisecond) // more than atOnce
		return dbus.Error{Name: "org.bluez.Error.Failed", Body: []interface{}{"Input/output error"}}
	}
	p.pass(30)
	if r := p.reads(); r.Fails != 0 || r.Late != 0 || r.Busy != 1 {
		t.Errorf("%+v", r)
	}
}

// A watch or a keyboard is asked once, also when BlueZ did not ask for its
// services in this connection.
func TestPartsOtherDevicesWithoutResolvedServices(t *testing.T) {
	p := newPartsTest(t)
	p.f.set(padPath, bluezDevice, "UUIDs", []string{"00001124-0000-1000-8000-00805f9b34fb"})
	p.f.set(padPath, bluezDevice, "ServicesResolved", false)
	p.pass(100)
	if r := p.reads(); r.Stop != "other" {
		t.Errorf("a keyboard: %+v", r)
	}
	p = newPartsTest(t)
	p.f.set(padPath, bluezDevice, "UUIDs", []string{"0000180f-0000-1000-8000-00805f9b34fb"})
	p.f.set(padPath, bluezDevice, "Icon", "audio-headset")
	p.f.set(padPath, bluezDevice, "ServicesResolved", false)
	p.pass(100)
	if r := p.reads(); r.Stop != "" || r.Last == 0 {
		t.Errorf("a headset of which not all is known: %+v", r)
	}
}

// Without its services BlueZ may not know yet that it is an audio device.
func TestPartsUnknownServicesAreNoVerdict(t *testing.T) {
	for _, known := range []bool{false, true} {
		p := newPartsTest(t)
		p.f.set(padPath, bluezDevice, "UUIDs", []string{})
		p.f.set(padPath, bluezDevice, "ServicesResolved", known)
		p.wantCalls("nothing is sent", p.pass(100), "")
		if r := p.reads(); r.Last == 0 || (r.Stop == "other") != known || r.Fails != 0 {
			t.Errorf("services known %v: %+v", known, r)
		}
	}
}

func TestPartsFoundAnewElsewhereOrNotAtAll(t *testing.T) {
	const other = "/org/bluez/hci0/dev_other"
	for _, again := range []bool{true, false} {
		p := newPartsTest(t)
		p.refuse(1 << 30)
		p.f.on["dev_other Connect"] = func() error {
			if p.leftover() != other {
				t.Errorf("noted for the tidy-up: %s", p.leftover())
			}
			return nil
		}
		p.onConnect(func(try int) error {
			if try == 3 {
				p.f.mu.Lock()
				delete(p.f.objs, sidePath)
				p.f.found = nil
				if again {
					p.f.found = btObjects{other: device("Some Buds", "RSSI")}
				}
				p.f.mu.Unlock()
			}
			return nil
		})
		calls := p.pass(30)
		if strings.Contains(calls, "dev_other Connect") != again {
			t.Errorf("found again %v: %s", again, calls)
		}
		p.wantClean()
		p.f.mu.Lock()
		if _, left := p.f.objs[other]; left {
			t.Error("the new one is left behind")
		}
		p.f.mu.Unlock()
		if r := p.reads(); r.Fails != 0 || r.Busy != 1 {
			t.Errorf("found again %v: %+v", again, r)
		}
	}
}

// A car connected for calls only has no music channel. It must not keep the
// earbuds, which come after it, from being read.
func TestPartsADeviceWithoutAChannelBlocksNoOther(t *testing.T) {
	const car = "/org/bluez/hci0/dev_00"
	p := newPartsTest(t)
	d := device("Some Car", "Connected", "Paired", "ServicesResolved")
	d[bluezDevice]["UUIDs"] = v([]string{sinkUUID})
	p.f.mu.Lock()
	p.f.objs[car] = d
	p.f.mu.Unlock()
	name, addr, yes := "Some Car", "00:00:5E:00:53:02", true
	p.device(car, btFacts{addr: &addr, name: &name, paired: &yes, connected: &yes})
	p.wantCalls("the earbuds are read", p.pass(30), wholeVisit)
	if r := p.st.Devices[addr]; r != nil && r.Reader != nil {
		t.Errorf("the car: %+v", *r.Reader)
	}
	if !p.reads().OK {
		t.Errorf("the earbuds: %+v", p.reads())
	}
	p.wantCalls("then nothing for an hour", p.pass(300), "")
}
