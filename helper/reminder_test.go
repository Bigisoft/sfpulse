package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeScreen is a home screen that keeps the one notice.
type fakeScreen struct {
	fail   bool
	slow   bool // shows it, but answers too late
	gone   bool // the user closed the notice, the signal is still on its way
	id     uint32
	n      note
	popups int
	posts  int
}

func (f *fakeScreen) keep(owner string, id uint32, n note, popup bool) (uint32, error) {
	if f.fail {
		return 0, errors.New("no answer")
	}
	if id == 0 || f.gone {
		f.gone = false
		f.id++
		id = f.id
	}
	f.n = n
	f.posts++
	if popup {
		f.popups++
	}
	if f.slow {
		return 0, errors.New("too late")
	}
	return id, nil
}
func (f *fakeScreen) closeNotice(uint32) { f.n = note{} }

type remindTest struct {
	*reminder
	t     *testing.T
	s     *fakeScreen
	m     *sleepMgr
	now   int64
	names map[string]string
}

func newRemindTest(t *testing.T) *remindTest {
	m := newSleepMgr(filepath.Join(t.TempDir(), "asleep.json"), func() map[string]bool { return nil })
	r := &remindTest{t: t, m: m, reminder: newReminder(m), s: &fakeScreen{}, now: clock(9, 0),
		names: map[string]string{"org.chat": "Chat", "org.mail": "Mail", "org.map": "Map"}}
	r.setScreen(r.s, nil)
	return r
}

func (r *remindTest) sleep(pkg string) {
	r.m.store.Asleep[pkg] = &sleepEntry{Since: time.Unix(r.now, 0).Format(time.RFC3339)}
}
func (r *remindTest) tick(hours int, using bool) {
	r.now += int64(hours) * 3600
	r.update(r.now, using, r.names)
}
func (r *remindTest) want(title string, popups int) {
	r.t.Helper()
	if r.s.n.title != title || r.s.popups != popups {
		r.t.Fatalf("shown %q after %d popups, want %q after %d", r.s.n.title, r.s.popups, title, popups)
	}
}

const chatAsleep = "Chat is asleep and shows no notifications"

func TestRemindOnceAfterADay(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.tick(23, true)
	r.want("", 0)
	r.tick(1, false) // nobody is looking
	r.want("", 0)
	r.tick(1, true)
	r.want(chatAsleep, 1)
	if len(r.s.n.actions) != 1 || !strings.Contains(r.s.n.actions[0].remote, qvariantString("a:org.chat")) {
		t.Fatalf("no way to wake it: %+v", r.s.n)
	}
	r.tick(48, true)
	r.want(chatAsleep, 1)
	r.dismissed(r.s.id)
	r.s.n = note{}
	r.tick(48, true)
	r.want("", 1)
	// also not after a restart of the service
	r.m = newSleepMgr(r.m.path, r.m.installed)
	r.reminder = newReminder(r.m)
	r.setScreen(r.s, nil)
	r.tick(48, true)
	r.want("", 1)
	// asleep anew is a new time
	delete(r.m.store.Asleep, "org.chat")
	r.tick(1, true)
	r.sleep("org.chat")
	r.tick(25, true)
	r.want(chatAsleep, 2)
}

func TestRemindGoesWhenAwake(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.tick(25, true)
	r.want(chatAsleep, 1)
	delete(r.m.store.Asleep, "org.chat")
	r.refresh()
	r.want("", 1)
}

func TestRemindSeveralInOneNotice(t *testing.T) {
	r := newRemindTest(t)
	for _, p := range []string{"org.chat", "org.mail", "org.map"} {
		r.sleep(p)
	}
	r.tick(25, true)
	r.want("3 apps are asleep and show no notifications", 1)
	if r.s.n.body != "Chat, Mail, Map. Tap to see them." || len(r.s.n.actions) != 0 {
		t.Fatalf("notice: %+v", r.s.n)
	}
	delete(r.m.store.Asleep, "org.mail")
	r.refresh()
	r.want("2 apps are asleep and show no notifications", 1)
	delete(r.m.store.Asleep, "org.map")
	r.refresh()
	r.want(chatAsleep, 1)
}

func TestRemindBackAfterTheHomeScreen(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.dropScreen(r.s)
	r.tick(25, true)
	r.want("", 0)
	r.setScreen(r.s, nil)
	r.want(chatAsleep, 0) // nobody may be looking now
	r.tick(0, false)
	r.want(chatAsleep, 0)
	r.tick(0, true)
	r.want(chatAsleep, 1)
	r.dropScreen(r.s)
	r.s.n = note{}
	r.setScreen(r.s, nil)
	r.want(chatAsleep, 1) // quiet this time
	r.s.fail = true
	r.names["org.chat"] = "Chat"
	r.sleep("org.mail")
	r.tick(25, true)
	r.s.fail = false
	r.setScreen(r.s, nil)
	r.tick(0, true)
	r.want("2 apps are asleep and show no notifications", 2)
}

func TestRemindSwitch(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	if !r.on() || r.setOn(false) || newReminder(newSleepMgr(r.m.path, r.m.installed)).on() {
		t.Fatal("switch")
	}
	r.tick(25, true)
	r.want("", 0)
	r.setOn(true)
	r.tick(1, true)
	r.want(chatAsleep, 1)
	r.setOn(false)
	r.want("", 1)
	r.setOn(true)
	r.tick(1, true)
	r.want("", 1) // it was said once
}

func TestRemindNotWhenAndroidKeepsWakingIt(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.m.store.Asleep["org.chat"].GaveUp = true
	r.tick(25, true)
	r.want("", 0)
	r.m.store.Asleep["org.chat"].GaveUp = false
	r.tick(1, true)
	r.want(chatAsleep, 1)
	r.m.store.Asleep["org.chat"].GaveUp = true
	r.refresh()
	r.want("", 1)
}

func TestRemindStop(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.tick(25, true)
	r.stop()
	r.want("", 1)
	r.reminder = newReminder(newSleepMgr(r.m.path, r.m.installed))
	r.setScreen(r.s, nil)
	r.tick(0, false)
	r.want(chatAsleep, 1) // back without a banner
}

func TestRemindText(t *testing.T) {
	names := []string{"A", "B", "C", "D", "E", "F"}
	if got := someNames(names); got != "A, B, C, D and 2 more" {
		t.Errorf("names: %q", got)
	}
	if got := someNames(names[:4]); got != "A, B, C, D" {
		t.Errorf("names: %q", got)
	}
}

func TestRemindSlowHomeScreen(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.s.slow = true
	r.tick(25, true)
	r.want(chatAsleep, 1)
	r.dropScreen(r.s)
	r.s.slow = false
	r.setScreen(r.s, []string{r.s.n.title + "\n" + r.s.n.body})
	r.tick(1, true)
	r.want(chatAsleep, 1)
}

func TestRemindClosedDuringAnOutage(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.tick(25, true)
	r.dropScreen(r.s)
	r.dismissed(r.s.id)
	r.s.n = note{}
	r.setScreen(r.s, nil)
	r.tick(1, true)
	r.want("", 1)
}

func TestRemindClosedJustBeforeAChange(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.tick(1, true)
	r.sleep("org.mail")
	r.tick(23, true)
	r.want(chatAsleep, 1)
	old := r.s.id
	r.s.gone = true
	r.tick(1, true)
	if r.s.n.title != "Mail is asleep and shows no notifications" {
		t.Fatalf("shown: %q", r.s.n.title)
	}
	r.dismissed(old)
	if r.s.n.title == "" || r.id == 0 {
		t.Fatal("the late signal closed the new notice")
	}
}

func TestRemindWakeFailed(t *testing.T) {
	r := newRemindTest(t)
	r.sleep("org.chat")
	r.tick(25, true)
	old := r.id
	r.wakeFailed("org.chat", "Android support is not running")
	r.dismissed(old) // by the tap on the button
	r.want("Chat is still asleep", 2)
	if r.s.n.body != "Android support is not running. Tap to see your sleeping apps." {
		t.Fatalf("text: %q", r.s.n.body)
	}
	delete(r.m.store.Asleep, "org.chat")
	r.refresh()
	r.want("", 2)
	r.wakeFailed("org.chat", "x") // awake by now
	r.want("", 2)
}
