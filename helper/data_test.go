package main

import (
	"path/filepath"
	"reflect"
	"testing"
)

type dataTest struct {
	*dataTracker
	t      *testing.T
	counts map[counterKey]int64
	kinds  map[uint32]string
}

func newDataTest(t *testing.T) *dataTest {
	return &dataTest{t: t, dataTracker: newDataTracker(t.TempDir()), counts: map[counterKey]int64{},
		kinds: map[uint32]string{1: linkSkip, 2: linkWifi, 3: linkMobile}}
}

func testWho(uid uint32) string {
	if uid == 0 || uid == 100000 {
		return idDataRest
	}
	return map[uint32]string{510001: "a:org.chat", 510002: "a:org.map", 501000: idAndroidSys}[uid]
}

func (d *dataTest) read(day string, off bool) map[string]int64 {
	return d.book(day, d.counts, testWho, func(i uint32) string { return d.kinds[i] }, off)
}

func (d *dataTest) want(id string, today, month dataUse) {
	d.t.Helper()
	for _, a := range d.apps("2026-03-10") {
		if a.id == id {
			if a.today != today || a.month != month {
				d.t.Fatalf("%s: today %v month %v, want %v and %v", id, a.today, a.month, today, month)
			}
			return
		}
	}
	if today != (dataUse{}) || month != (dataUse{}) {
		d.t.Fatalf("%s is missing", id)
	}
}

func TestDataByAppAndLink(t *testing.T) {
	d := newDataTest(t)
	d.counts[counterKey{510001, 2}] = 100
	d.counts[counterKey{510001, 3}] = 7
	d.counts[counterKey{510001, 1}] = 5000 // inside the phone
	d.counts[counterKey{0, 2}] = 40
	d.counts[counterKey{100000, 2}] = 2
	d.read("2026-03-10", false)
	d.counts[counterKey{510001, 2}] = 150
	d.counts[counterKey{510002, 3}] = 9
	if got := d.read("2026-03-10", true); !reflect.DeepEqual(got, map[string]int64{"a:org.chat": 50, "a:org.map": 9}) {
		t.Fatalf("booked: %v", got)
	}
	d.want("a:org.chat", dataUse{150, 7, 50}, dataUse{150, 7, 50})
	d.want("a:org.map", dataUse{0, 9, 9}, dataUse{0, 9, 9})
	d.want(idDataRest, dataUse{42, 0, 0}, dataUse{42, 0, 0})
	if apps := d.apps("2026-03-10"); apps[0].id != "a:org.chat" || apps[len(apps)-1].id != idDataRest {
		t.Fatalf("order: %+v", apps)
	}
}

func TestDataUnknownLinkWaits(t *testing.T) {
	d := newDataTest(t)
	d.counts[counterKey{510001, 9}] = 100
	d.read("2026-03-10", false)
	d.want("a:org.chat", dataUse{}, dataUse{})
	if d.waiting != 100 {
		t.Fatalf("waiting: %d", d.waiting)
	}
	d.kinds[9] = linkMobile
	d.counts[counterKey{510001, 9}] = 120
	d.read("2026-03-10", false)
	d.want("a:org.chat", dataUse{0, 120, 0}, dataUse{0, 120, 0})
	if d.waiting != 0 {
		t.Fatalf("waiting: %d", d.waiting)
	}
}

func TestDataDaysAndMonths(t *testing.T) {
	d := newDataTest(t)
	k := counterKey{510001, 2}
	for _, s := range []struct {
		day string
		n   int64
	}{{"2026-01-31", 1000}, {"2026-02-20", 100}, {"2026-03-01", 10}, {"2026-03-10", 1}} {
		d.counts[k] += s.n
		d.read(s.day, false)
	}
	d.want("a:org.chat", dataUse{1, 0, 0}, dataUse{11, 0, 0})
	for i := 0; i < dataSettled; i++ {
		d.prune()
	}
	for _, x := range d.hist {
		if x.Day == "2026-01-31" {
			t.Fatal("January was not dropped")
		}
	}
	// a restart of the service: the counters start from zero, the days stay
	d.save()
	d.dataTracker = newDataTracker(d.dir)
	d.counts = map[counterKey]int64{k: 5}
	d.read("2026-03-10", false)
	d.want("a:org.chat", dataUse{6, 0, 0}, dataUse{16, 0, 0})
}

// A wrong clock must cost no days, however long it stays wrong.
func TestDataClockJump(t *testing.T) {
	d := newDataTest(t)
	k := counterKey{510001, 2}
	for i, day := range []string{"2026-02-20", "2026-03-10", "2031-01-01", "1970-01-01", "2026-03-10"} {
		d.counts[k] += []int64{1000, 1, 10, 10, 100}[i]
		d.read(day, false)
		for i := 0; i < 2*dataSettled; i++ {
			d.prune()
		}
	}
	d.want("a:org.chat", dataUse{101, 0, 0}, dataUse{101, 0, 0})
	found := false
	for _, x := range d.hist {
		found = found || x.Day == "2026-02-20"
	}
	if !found {
		t.Fatal("a real day was lost")
	}
}

func TestDataLeftOut(t *testing.T) {
	d := newDataTest(t)
	tunnel := counterKey{510001, 9}
	d.counts[tunnel] = 100
	d.read("2026-03-09", false)
	if day, month := d.left("2026-03-09"); day != 100 || month != 100 {
		t.Fatalf("while it waits: %d %d", day, month)
	}
	d.kinds[9] = linkGone
	d.read("2026-03-09", false)
	d.forget([]counterKey{tunnel})
	delete(d.counts, tunnel)
	d.read("2026-03-10", false)
	if day, month := d.left("2026-03-10"); day != 0 || month != 100 {
		t.Fatalf("after it ended: %d %d", day, month)
	}
	d.want("a:org.chat", dataUse{}, dataUse{})
}

func TestDataFilesAreForRootOnly(t *testing.T) {
	d := newDataTest(t)
	d.counts[counterKey{510001, 2}] = 1
	d.read("2026-03-09", false)
	d.read("2026-03-10", false)
	d.save()
	for _, f := range []string{dataTodayFile, dataHistFile} {
		var v interface{}
		if err := readJSONFile(filepath.Join(d.dir, f), &v); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestDataSavesOnlyNews(t *testing.T) {
	d := newDataTest(t)
	d.counts[counterKey{510001, 2}] = 1
	d.read("2026-03-10", false)
	if !d.dirty {
		t.Fatal("not marked")
	}
	d.save()
	d.read("2026-03-10", false)
	if d.dirty {
		t.Fatal("marked without news")
	}
}

func TestUidMap(t *testing.T) {
	m := parseUidMap("         0     500000      99999\n    100000     100000          1\n    100001     600001      99999\n")
	for host, want := range map[uint32]int64{510071: 10071, 500000: 0, 600001: 100001, 100000: -1, 0: -1, 599999: -1} {
		if got := m.inside(host); got != want {
			t.Errorf("inside(%d) = %d, want %d", host, got, want)
		}
	}
	if got := parseUidMap("0 0 4294967295\n"); len(got) != 0 {
		t.Errorf("no container at all: %v", got)
	}
	if got := parseUidMap("junk\n1 2\n"); len(got) != 0 {
		t.Errorf("junk: %v", got)
	}
}

func TestPackagesList(t *testing.T) {
	list := "org.chat 10001 0 /data/user/0/org.chat default 3003 0 1\norg.b 10002 0 x\norg.a 10002 0 x\n" +
		"com.android.shared 10003 0 x\norg.tool 10003 0 x\ncom.android.phone 1001 0 x\nbad\n"
	third := map[string]bool{"org.chat": true, "org.a": true, "org.b": true, "org.tool": true}
	got := parsePackagesList(list, third)
	want := map[int64][]string{10001: {"a:org.chat"}, 10002: {"a:org.a", "a:org.b"}, 10003: {"a:org.tool"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestDataWho(t *testing.T) {
	w := dataWho{ids: parseUidMap("0 500000 99999\n"), apps: map[int64][]string{10001: {"a:org.chat", "a:org.chat.extra"}}}
	early := dataWho{host: parsePasswd("root:x:0:0::/:/bin/sh\nuser:x:100000:100000::/home/user:/bin/sh\n")}
	for uid, want := range map[uint32]string{510001: "", 0: idDataRest, 100000: idDataRest, 65534: idDataRest} {
		if got := early.who(uid); got != want {
			t.Errorf("before the container is known: who(%d) = %q, want %q", uid, got, want)
		}
	}
	for uid, want := range map[uint32]string{510001: "a:org.chat", 501051: idAndroidSys, 100000: idDataRest, 0: idDataRest, 65534: idDataRest} {
		if got := w.who(uid); got != want {
			t.Errorf("who(%d) = %q, want %q", uid, got, want)
		}
	}
}

func TestDataCrashWhileClosingADay(t *testing.T) {
	d := newDataTest(t)
	d.counts[counterKey{510001, 2}] = 5
	d.read("2026-03-10", false)
	d.save()
	d.hist = append(d.hist, d.today)
	d.saveHist()
	d.dataTracker = newDataTracker(d.dir)
	d.want("a:org.chat", dataUse{5, 0, 0}, dataUse{5, 0, 0})
}

// Bytes of an app that was seen before the container's numbers were known.
func TestDataUnknownUserWaits(t *testing.T) {
	d := newDataTest(t)
	d.counts[counterKey{777, 2}] = 100
	d.read("2026-03-10", false)
	if len(d.apps("2026-03-10")) != 0 {
		t.Fatal("booked for nobody")
	}
	link := func(uint32) string { return linkWifi }
	d.book("2026-03-10", d.counts, func(uint32) string { return "a:org.chat" }, link, false)
	d.want("a:org.chat", dataUse{100, 0, 0}, dataUse{100, 0, 0})
}

func TestDataTunnelOverMidnight(t *testing.T) {
	d := newDataTest(t)
	k := counterKey{510001, 9}
	for i, day := range []string{"2026-03-08", "2026-03-09", "2026-03-10"} {
		d.counts[k] = int64(i+1) * 100
		d.read(day, false)
		d.counts[k] += 50
		d.read(day, false)
	}
	if day, month := d.left("2026-03-10"); day != 50 || month != 350 {
		t.Fatalf("today %d, month %d", day, month)
	}
	// the end of the run
	d.settle(d.counts, testWho, func(i uint32) string { return d.kinds[i] })
	d.save()
	d.dataTracker = newDataTracker(d.dir)
	if day, month := d.left("2026-03-10"); day != 50 || month != 350 {
		t.Fatalf("after a restart: today %d, month %d", day, month)
	}
}

// Bytes that waited keep the screen state of the time they were counted in.
func TestDataWaitingKeepsTheScreenState(t *testing.T) {
	d := newDataTest(t)
	k := counterKey{510001, 9}
	d.counts[k] = 100
	d.read("2026-03-10", true)
	d.counts[k] = 130
	d.read("2026-03-10", false)
	d.read("2026-03-10", true) // nothing new
	d.kinds[9] = linkMobile
	d.counts[k] = 135
	if got := d.read("2026-03-10", true); got["a:org.chat"] != 105 {
		t.Fatalf("booked with the screen off: %v", got)
	}
	d.want("a:org.chat", dataUse{0, 135, 105}, dataUse{0, 135, 105})
	d.counts[k] = 140
	d.read("2026-03-10", false)
	d.want("a:org.chat", dataUse{0, 140, 105}, dataUse{0, 140, 105})

	// what was left out at the end of a day is not counted again
	d = newDataTest(t)
	d.counts[k] = 100
	d.read("2026-03-09", true)
	d.counts[k] = 110
	d.read("2026-03-10", false)
	d.kinds[9] = linkMobile
	d.counts[k] = 120
	d.read("2026-03-10", false)
	d.want("a:org.chat", dataUse{0, 10, 0}, dataUse{0, 10, 0})
}
