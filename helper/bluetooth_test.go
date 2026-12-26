package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeUser stands in for the home screen: a log of what was shown and the
// kept notices that are there now.
type fakeUser struct {
	log  []string
	kept map[uint32]string
	last uint32
	fail bool
}

func (u *fakeUser) banner(text string) error {
	if u.fail {
		return errors.New("no home screen")
	}
	u.log = append(u.log, "banner "+text)
	return nil
}

func (u *fakeUser) notice(id uint32, summary, body string, popup bool) (uint32, error) {
	if u.fail {
		return 0, errors.New("no home screen")
	}
	if _, ok := u.kept[id]; !ok {
		u.last++
		id = u.last
	}
	text := strings.TrimSuffix(summary+". "+body, ". ")
	u.kept[id] = text
	how := "quiet "
	if popup {
		how = "popup "
	}
	u.log = append(u.log, how+text)
	return id, nil
}

func (u *fakeUser) closeNotice(id uint32) { delete(u.kept, id) }

// shown returns and empties the log.
func (u *fakeUser) shown() string {
	s := strings.Join(u.log, " | ")
	u.log = nil
	return s
}

func (u *fakeUser) keeps() string {
	var out []string
	for _, s := range u.kept {
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

const (
	padPath = "/org/bluez/hci0/dev_pad"
	padAddr = "00:00:5E:00:53:01" // from the range for documentation
)

type btTest struct {
	*testing.T
	*btTracker
	u     *fakeUser
	clock int64
}

func newBtTest(t *testing.T) *btTest {
	b := &btTest{T: t, clock: time.Now().Unix()} // loading compares with the real clock
	b.restart(filepath.Join(t.TempDir(), "bluetooth.json"), nil, nil)
	return b
}

// restart is a new start of the service with the same file.
func (b *btTest) restart(file string, devs map[string]btFacts, levels map[string]btLevels) {
	b.btTracker = newBtTracker(file)
	b.btTracker.now = func() int64 { return b.clock }
	b.u = &fakeUser{kept: map[uint32]string{}}
	b.snapshot(devs, levels)
	b.setNotifier(b.u)
}

func facts(connected bool) btFacts {
	addr, name, paired := padAddr, "Pad", true
	return btFacts{addr: &addr, name: &name, paired: &paired, connected: &connected}
}

func (b *btTest) connect()    { b.device(padPath, facts(true)) }
func (b *btTest) disconnect() { b.device(padPath, facts(false)) }
func (b *btTest) disconnect2(addr string) {
	off := false
	b.device(padPath, btFacts{addr: &addr, connected: &off})
}
func (b *btTest) level(v int) { b.setLevels(padPath, btLevels{Level: pct(v)}) }

func (b *btTest) want(what, shown, keeps string) {
	b.Helper()
	if got := b.u.shown(); got != shown {
		b.Errorf("%s: shown %q, want %q", what, got, shown)
	}
	if got := b.u.keeps(); got != keeps {
		b.Errorf("%s: kept %q, want %q", what, got, keeps)
	}
}

func TestBtLevelsText(t *testing.T) {
	for want, l := range map[string]btLevels{
		"":                              {},
		"80%":                           {Level: pct(80)},
		"0%":                            {Level: pct(0)},
		"left 80%, right 75%, case 40%": {Left: pct(80), Right: pct(75), Case: pct(40)},
		"left 90%, right 100%":          {Level: pct(100), Left: pct(90), Right: pct(100)},
		"right 5%":                      {Right: pct(5)},
	} {
		if got := l.text(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := (btLevels{Level: pct(255), Left: pct(-1)}).checked(); got != (btLevels{}) {
		t.Errorf("values that are no percentage are kept: %+v", got)
	}
}

func TestBtLowest(t *testing.T) {
	for _, c := range []struct {
		l     btLevels
		level int
		side  string
		ok    bool
	}{
		{btLevels{}, 0, "", false},
		{btLevels{Case: pct(3)}, 0, "", false}, // nothing for the case
		{btLevels{Level: pct(40)}, 40, "", true},
		{btLevels{Level: pct(100), Left: pct(20), Right: pct(90)}, 20, "left", true},
		{btLevels{Left: pct(50), Right: pct(30), Case: pct(3)}, 30, "right", true},
		{btLevels{Left: pct(30), Right: pct(30)}, 30, "", true},
		{btLevels{Right: pct(30)}, 30, "right", true},
	} {
		if v, side, ok := c.l.lowest(); v != c.level || side != c.side || ok != c.ok {
			t.Errorf("%s: %d %q %v", c.l.text(), v, side, ok)
		}
	}
}

func TestBtConnectBanner(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.want("no level yet", "", "")
	b.clock += 10
	b.level(80)
	b.want("level in time", "banner Pad connected - 80%", "")
	b.level(70)
	b.want("later change", "", "")

	b.disconnect()
	b.connect()
	b.clock += 11
	b.level(80)
	b.want("level too late", "", "")

	b.disconnect()
	b.level(60) // an old value after the disconnect
	b.connect()
	b.want("old value", "", "")

	b.disconnect()
	b.connect()
	b.setLevels(padPath, btLevels{Left: pct(80), Right: pct(75), Case: pct(40)})
	b.want("left and right", "banner Pad connected - left 80%, right 75%, case 40%", "")
}

func TestBtNoBannerForWhatWasConnectedBefore(t *testing.T) {
	b := newBtTest(t)
	b.restart(b.file, map[string]btFacts{padPath: facts(true)}, map[string]btLevels{padPath: {Level: pct(80)}})
	b.level(70)
	b.want("start of the service", "", "")
}

func TestBtUnpairedDeviceIsQuiet(t *testing.T) {
	b := newBtTest(t)
	f, no := facts(true), false
	f.paired = &no
	b.device(padPath, f)
	b.level(10)
	b.want("unpaired", "", "")
	yes := true
	b.device(padPath, btFacts{paired: &yes})
	b.want("paired just now", "banner Pad connected - 10% | quiet Pad: 10% battery left. Charge it soon.", "Pad: 10% battery left. Charge it soon.")
}

func TestBtLowNoticesOnceEach(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.level(30)
	b.u.shown()
	b.level(21)
	b.want("21", "", "")
	b.level(20)
	b.want("20", "popup Pad: 20% battery left", "Pad: 20% battery left")
	b.level(20)
	b.want("the same again", "", "Pad: 20% battery left")
	b.level(15)
	b.want("the notice shows the present level", "quiet Pad: 15% battery left", "Pad: 15% battery left")
	b.level(10)
	b.want("10", "popup Pad: 10% battery left. Charge it soon.", "Pad: 10% battery left. Charge it soon.")
	b.level(4)
	b.want("4", "quiet Pad: 4% battery left. Charge it soon.", "Pad: 4% battery left. Charge it soon.")
	b.level(25)
	b.want("charged a little", "", "")
	b.level(20)
	b.level(8)
	b.want("not above 30% in between", "", "")
	b.level(30)
	b.level(20)
	b.want("30 is not above 30", "", "")
	b.level(31)
	b.level(9)
	b.want("after charging, straight to low", "popup Pad: 9% battery left. Charge it soon.", "Pad: 9% battery left. Charge it soon.")
}

func TestBtLowNoticeEndsWithTheConnection(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.level(20)
	b.want("connected low", "banner Pad connected - 20% | quiet Pad: 20% battery left", "Pad: 20% battery left")
	b.disconnect()
	b.want("disconnected", "", "")
	b.connect()
	b.level(20)
	b.want("connected again", "banner Pad connected - 20%", "")
	b.level(10)
	b.want("lower", "popup Pad: 10% battery left. Charge it soon.", "Pad: 10% battery left. Charge it soon.")
	b.setLevels(padPath, btLevels{})
	b.want("level no longer known", "", "")
	b.level(9)
	b.want("known again", "", "")
	b.remove(padPath, false)
	b.want("removed", "", "")
}

func TestBtNamesTheLowerSide(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.setLevels(padPath, btLevels{Level: pct(100), Left: pct(80), Right: pct(75), Case: pct(5)})
	b.want("case low", "banner Pad connected - left 80%, right 75%, case 5%", "")
	b.setLevels(padPath, btLevels{Level: pct(100), Left: pct(80), Right: pct(20), Case: pct(5)})
	b.want("right low", "popup Pad, right: 20% battery left", "Pad, right: 20% battery left")
}

func TestBtRestart(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.level(50)
	b.level(20)
	b.u.shown()
	b.stop()
	b.want("stopped", "", "")
	now := map[string]btFacts{padPath: facts(true)}
	b.restart(b.file, now, map[string]btLevels{padPath: {Level: pct(18)}})
	b.want("back without a banner", "quiet Pad: 18% battery left", "Pad: 18% battery left")

	b.dismissed(b.devs[padPath].notice)
	delete(b.u.kept, 1)
	b.level(17)
	b.want("dismissed", "", "")
	b.stop()
	b.restart(b.file, now, map[string]btLevels{padPath: {Level: pct(16)}})
	b.want("dismissed stays dismissed", "", "")
	b.level(10)
	b.want("the next step still comes", "popup Pad: 10% battery left. Charge it soon.", "Pad: 10% battery left. Charge it soon.")

	// disconnected while the service was down
	b.stop()
	b.restart(b.file, map[string]btFacts{padPath: facts(false)}, nil)
	b.connect()
	b.level(10)
	b.want("connected after the restart", "banner Pad connected - 10%", "")
}

func TestBtNothingDuringCalls(t *testing.T) {
	b := newBtTest(t)
	b.setCall(true)
	b.connect()
	b.level(20)
	b.want("in a call", "", "")
	b.setCall(false)
	b.want("after the call", "popup Pad: 20% battery left", "Pad: 20% battery left")
	b.setCall(true)
	b.level(10)
	b.want("only the text changes", "quiet Pad: 10% battery left. Charge it soon.", "Pad: 10% battery left. Charge it soon.")
	b.setCall(false)
	b.want("the second notice after the call", "popup Pad: 10% battery left. Charge it soon.", "Pad: 10% battery left. Charge it soon.")
	b.setCall(true)
	b.disconnect()
	b.connect()
	b.level(50)
	b.setCall(false)
	b.want("a banner is not made up for", "", "")
}

func TestBtSwitch(t *testing.T) {
	b := newBtTest(t)
	if !b.noticesOn() {
		t.Fatal("off by default")
	}
	b.connect()
	b.level(20)
	b.u.shown()
	if b.setNotices(false) {
		t.Fatal("did not turn off")
	}
	b.want("off takes the notice away", "", "")
	b.level(10)
	b.disconnect()
	b.connect()
	b.level(10)
	b.want("off", "", "")
	b.restart(b.file, nil, nil)
	if b.noticesOn() {
		t.Fatal("the switch is not kept")
	}
	b.connect()
	b.level(9)
	b.setNotices(true)
	b.want("on again", "popup Pad: 9% battery left. Charge it soon.", "Pad: 9% battery left. Charge it soon.")
}

// Without a home screen a low notice is not used up, a banner is.
func TestBtNoSession(t *testing.T) {
	b := newBtTest(t)
	b.setNotifier(nil)
	b.connect()
	b.level(20)
	b.u.fail = true
	b.setNotifier(b.u)
	b.want("failing", "", "")
	b.u.fail = false
	b.setNotifier(b.u)
	b.want("there now", "popup Pad: 20% battery left", "Pad: 20% battery left")
}

// A session side that ends late must not switch off the one after it.
func TestBtDropNotifier(t *testing.T) {
	b := newBtTest(t)
	b.dropNotifier(&fakeUser{})
	b.connect()
	b.level(20)
	b.want("another one ended", "banner Pad connected - 20% | quiet Pad: 20% battery left", "Pad: 20% battery left")
	b.dropNotifier(b.u)
	b.level(10)
	b.want("ended", "", "Pad: 20% battery left")
	b.u.kept = map[uint32]string{} // cleared by the session side before it comes back
	b.setNotifier(b.u)
	b.want("back", "popup Pad: 10% battery left. Charge it soon.", "Pad: 10% battery left. Charge it soon.")
}

func TestBtFileHoldsNoNames(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.level(20)
	raw, err := os.ReadFile(b.file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "Pad") {
		t.Errorf("the name is kept: %s", raw)
	}
	for _, bad := range []string{"", "{", `{"devices":{"x":null}}`} {
		if err := os.WriteFile(b.file, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		b.restart(b.file, nil, nil)
		b.connect()
		b.level(20)
		if b.u.keeps() == "" {
			t.Errorf("damaged file %q stops the notices", bad)
		}
	}
}

func (b *btTest) list() string {
	var out []string
	for _, r := range b.reply().Devices {
		s := r.Name + " " + r.Text
		if !r.Connected {
			s += fmt.Sprintf(" %d s ago", r.Ago)
		}
		if r.Note != "" {
			s += " " + r.Note
		}
		out = append(out, s)
	}
	return strings.Join(out, " | ")
}

func (b *btTest) wantList(what, want string) {
	b.Helper()
	if got := b.list(); got != want {
		b.Errorf("%s: list %q, want %q", what, got, want)
	}
}

func TestBtList(t *testing.T) {
	b := newBtTest(t)
	if raw := toJSON(b.reply()); raw != `{"ok":true,"devices":[]}` {
		t.Errorf("empty: %s", raw)
	}
	b.connect()
	b.wantList("no level yet", "")
	b.level(80)
	b.wantList("connected", "Pad 80%")
	b.clock += 3600 // the same level for an hour
	b.disconnect()
	b.clock += 60
	b.wantList("away: true until the disconnect", "Pad 80% 60 s ago")
	b.connect()
	b.wantList("back, the old level is not the present one", "")
	b.setLevels(padPath, btLevels{Left: pct(70), Right: pct(60)})
	b.wantList("left and right", "Pad left 70%, right 60%")
	b.clock += 10
	b.setLevels(padPath, btLevels{})
	b.wantList("no level any more", "")
	b.clock += 10
	b.disconnect()
	b.wantList("true until the level went", "Pad left 70%, right 60% 10 s ago")
	if raw := toJSON(b.reply()); strings.Contains(raw, padAddr) {
		t.Errorf("the address leaves the service: %s", raw)
	}
	b.clock -= 500
	b.wantList("clock set back", "Pad left 70%, right 60% 0 s ago")
}

func TestBtListAcrossRestarts(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.level(60)
	b.clock += 100
	b.stop()
	b.clock += 7200
	gone := map[string]btFacts{padPath: facts(false)}
	b.restart(b.file, gone, nil)
	b.wantList("after a restart", "Pad 60% 7200 s ago")
	b.restart(b.file, nil, nil)
	b.wantList("BlueZ does not run", "")
	b.restart(b.file, gone, nil)
	b.remove(padPath, false)
	b.device(padPath, facts(false))
	b.wantList("BlueZ was restarted", "Pad 60% 7200 s ago")
	b.remove(padPath, true)
	if raw, _ := os.ReadFile(b.file); strings.Contains(string(raw), padAddr) {
		t.Errorf("unpaired, but still in the file: %s", raw)
	}
}

func TestBtForgetsAfterALongTime(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.level(60)
	b.clock += btKeep + 1
	b.setCall(false) // anything that happens
	b.wantList("connected all the time", "Pad 60%")
	b.disconnect()
	b.wantList("just away", "Pad 60% 0 s ago")
	b.clock += btKeep + 1
	b.wantList("away too long", "")
	b.setCall(false)
	if raw, _ := os.ReadFile(b.file); strings.Contains(string(raw), padAddr) {
		t.Errorf("still in the file: %s", raw)
	}
}

// A low energy device can pair with a passing address and tell its real one after.
func TestBtAddressChanges(t *testing.T) {
	b := newBtTest(t)
	b.connect()
	b.level(20)
	b.u.shown()
	real := "00:00:5E:00:53:99"
	b.device(padPath, btFacts{addr: &real})
	b.disconnect2(real)
	b.wantList("under the new address", "Pad 20% 0 s ago")
	if len(b.st.Devices) != 1 || b.st.Devices[real] == nil || b.st.Devices[real].Warned != 20 {
		t.Errorf("%v", b.st.Devices)
	}
}

func TestBtListLeavesOutUnpairedAndLimitsAway(t *testing.T) {
	b := newBtTest(t)
	for i := 0; i < 5; i++ {
		f := facts(true)
		addr, name, paired := fmt.Sprintf("00:00:5E:00:53:1%d", i), fmt.Sprintf("Pad %d", i), i != 4
		f.addr, f.name, f.paired = &addr, &name, &paired
		path := fmt.Sprintf("/org/bluez/hci0/dev_%d", i)
		b.device(path, f)
		b.setLevels(path, btLevels{Level: pct(50 + i)})
		b.clock++
		off := false
		b.device(path, btFacts{connected: &off})
	}
	b.wantList("the latest three", "Pad 3 53% 1 s ago | Pad 2 52% 2 s ago | Pad 1 51% 3 s ago")
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Pad":                         "Pad",
		" a\nb\x00 ":                  "ab",
		"<b>x</b>":                    "\u2039b>x\u2039/b>",
		"":                            "Bluetooth device",
		"\u202e\n":                    "Bluetooth device",
		strings.Repeat("\u00e9", 100): strings.Repeat("\u00e9", 59) + "\u2026",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// ---------- BlueZ's signals ----------

func v(x interface{}) dbus.Variant { return dbus.MakeVariant(x) }

func TestBtSignals(t *testing.T) {
	b := newBtTest(t)
	objects := "org.freedesktop.DBus.ObjectManager."
	changed := func(iface string, p map[string]dbus.Variant) {
		btObjectSignal(b.btTracker, &dbus.Signal{Path: padPath, Name: "org.freedesktop.DBus.Properties.PropertiesChanged",
			Body: []interface{}{iface, p, []string{}}}, nil)
	}
	added := func(ifaces map[string]map[string]dbus.Variant) {
		btObjectSignal(b.btTracker, &dbus.Signal{Path: "/", Name: objects + "InterfacesAdded",
			Body: []interface{}{dbus.ObjectPath(padPath), ifaces}}, nil)
	}
	removed := func(iface string) {
		btObjectSignal(b.btTracker, &dbus.Signal{Path: "/", Name: objects + "InterfacesRemoved",
			Body: []interface{}{dbus.ObjectPath(padPath), []string{iface}}}, func(dbus.ObjectPath) bool { return true })
	}
	changed(bluezDevice, map[string]dbus.Variant{"Connected": v(true)}) // of a device never announced
	added(map[string]map[string]dbus.Variant{bluezDevice: {"Address": v(padAddr), "Alias": v("Pad"), "Paired": v(true), "Connected": v(false)}})
	changed(bluezDevice, map[string]dbus.Variant{"RSSI": v(int16(-50))})
	changed(bluezDevice, map[string]dbus.Variant{"Connected": v(true)})
	added(map[string]map[string]dbus.Variant{bluezLevel: {"Percentage": v(byte(100)), "Source": v("x")}})
	b.want("connected", "banner Pad connected - 100%", "")
	changed(bluezLevel, map[string]dbus.Variant{"Percentage": v(byte(20))})
	b.want("low", "popup Pad: 20% battery left", "Pad: 20% battery left")
	changed(bluezLevel, map[string]dbus.Variant{"Source": v("y")})
	changed(bluezLevel, map[string]dbus.Variant{"Percentage": v("odd")})
	b.want("nothing about the level", "", "Pad: 20% battery left")
	removed(bluezLevel)
	b.want("level gone", "", "")
	removed(bluezDevice)
	if len(b.devs) != 0 {
		t.Error("the device is still there")
	}
	if len(b.st.Devices) != 0 {
		t.Error("an unpaired device is still remembered")
	}
	btObjectSignal(b.btTracker, &dbus.Signal{Name: objects + "InterfacesAdded", Body: []interface{}{1}}, nil) // malformed
}

func TestOwnNotices(t *testing.T) {
	entry := func(id uint32, hints map[string]dbus.Variant) []interface{} {
		return []interface{}{"Pulse", id, "icon", "summary", "body", []string{}, hints, int32(-1)}
	}
	var list []listedNotice
	if err := dbus.Store([]interface{}{[][]interface{}{
		entry(1, map[string]dbus.Variant{}),
		entry(2, map[string]dbus.Variant{"x-nemo-owner": v(notifyOwner)}),
		entry(3, map[string]dbus.Variant{"x-nemo-owner": v("other")}),
	}}, &list); err != nil {
		t.Fatal(err)
	}
	if got := ownNotices(list, notifyOwner); !reflect.DeepEqual(got, []uint32{2}) {
		t.Errorf("%v", got)
	}
	// the shape of the home screen's reply on the phone (its introspection
	// data leaves out the body)
	if got := dbus.SignatureOf(list).String(); got != "a(susssasa{sv}i)" {
		t.Error(got)
	}
}

func TestBtRowFigures(t *testing.T) {
	r := newBtRow("Pad", btLevels{Left: pct(90), Right: pct(100), Case: pct(40)})
	if r.Low != 90 || r.Left != 90 || r.Right != 100 || r.Box != 40 {
		t.Errorf("pair: %+v", r)
	}
	if r = newBtRow("Box", btLevels{Level: pct(0)}); r.Low != 0 || r.Left != -1 || r.Right != -1 || r.Box != -1 {
		t.Errorf("one value: %+v", r)
	}
	if r = newBtRow("Pad", btLevels{Case: pct(40)}); r.Low != -1 {
		t.Errorf("only the case: %+v", r)
	}
}
