package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakePoster struct {
	fail  bool
	slow  bool // shows it, but answers too late
	notes []note
}

func (f *fakePoster) post(n note) error {
	if f.fail {
		return errors.New("no answer")
	}
	f.notes = append(f.notes, n)
	if f.slow {
		return errors.New("too late")
	}
	return nil
}

func (f *fakePoster) listed(key string) (bool, error) {
	for _, n := range f.notes {
		if n.key == key {
			return true, nil
		}
	}
	return false, nil
}

func TestNotesSlowHomeScreen(t *testing.T) {
	b := newNoteBox()
	u := &fakePoster{slow: true}
	b.setPoster(u)
	b.add(note{title: "one"})
	for i := 0; i < 5; i++ {
		b.setPoster(u)
	}
	if len(u.notes) != 1 || len(b.waiting) != 0 {
		t.Fatalf("shown %d times, waiting %d", len(u.notes), len(b.waiting))
	}
}

func TestNotesGiveUp(t *testing.T) {
	b := newNoteBox()
	u := &fakePoster{fail: true}
	b.add(note{title: "bad"})
	for i := 0; i < noteTries; i++ {
		b.setPoster(u)
	}
	if len(b.waiting) != 0 {
		t.Fatal("tried for ever")
	}
}

func TestNotesPatient(t *testing.T) {
	b := newNoteBox()
	u := &fakePoster{}
	b.setPoster(u)
	b.setBusy(true)
	b.add(note{title: "patient", patient: true})
	b.add(note{title: "now"})
	if len(u.notes) != 1 || u.notes[0].title != "now" {
		t.Fatalf("shown: %+v", u.notes)
	}
	b.setBusy(false)
	if len(u.notes) != 2 {
		t.Fatalf("shown: %+v", u.notes)
	}
}

func TestNotesWaitForTheSession(t *testing.T) {
	now := int64(1000)
	b := &noteBox{now: func() int64 { return now }}
	b.add(note{title: "one"})
	b.add(note{title: "old"})
	u := &fakePoster{fail: true}
	b.setPoster(u)
	u.fail = false
	b.add(note{title: "two"})
	if len(u.notes) != 3 || u.notes[0].title != "one" || u.notes[2].title != "two" {
		t.Fatalf("shown: %+v", u.notes)
	}
	b.dropPoster(&fakePoster{}) // an older connection ending late
	b.add(note{title: "three"})
	if len(u.notes) != 4 {
		t.Fatalf("shown: %+v", u.notes)
	}
	b.dropPoster(u)
	b.add(note{title: "late"})
	now += noteKeep + 1
	b.setPoster(u)
	if len(u.notes) != 4 {
		t.Fatalf("an old note was shown: %+v", u.notes)
	}
}

func TestQVariantString(t *testing.T) {
	// QDataStream: type 10 (QString), not null, length in bytes, UTF-16
	if got := qvariantString("a:b"); got != "AAAACgAAAAAGAGEAOgBi" {
		t.Fatalf("encoded: %s", got)
	}
}

func TestOpenAppAction(t *testing.T) {
	want := appBusName + " / " + appBusName + " openPage " + qvariantString("a:b")
	if got := openPage("a:b"); got != want {
		t.Fatalf("action: %q", got)
	}
}

func TestNoteOnTheWire(t *testing.T) {
	actions, hints := note{open: "o", actions: []noteAction{{"Wake it", "w"}}}.wire()
	if !reflect.DeepEqual(actions, []string{"default", "", "action1", "Wake it"}) ||
		hints["x-nemo-remote-action-default"].Value() != "o" || hints["x-nemo-remote-action-action1"].Value() != "w" {
		t.Fatalf("actions %q, hints %v", actions, hints)
	}
	if actions, hints := (note{}).wire(); actions == nil || len(actions) != 0 || len(hints) != 0 {
		t.Fatalf("a note without actions: %q %v", actions, hints)
	}
}

func TestNotesClosedWhileWaiting(t *testing.T) {
	b := newNoteBox()
	u := &fakePoster{slow: true}
	b.setPoster(u)
	b.add(note{title: "one", patient: true})
	b.setBusy(true) // the phone is picked up, the notice is read and closed
	u.notes, u.slow = nil, false
	b.setBusy(false)
	if len(u.notes) != 0 {
		t.Fatal("shown again")
	}
}

func TestNotesPatientAfterAFailure(t *testing.T) {
	b := newNoteBox()
	u := &fakePoster{fail: true}
	b.setPoster(u)
	b.add(note{title: "one", patient: true})
	u.fail = false
	b.setBusy(true)
	if len(u.notes) != 0 {
		t.Fatal("shown while the phone is in use")
	}
	b.setBusy(false)
	if len(u.notes) != 1 {
		t.Fatal("lost")
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Pad":                         "Pad",
		" a\nb\x00 ":                  "ab",
		"<b>x</b>":                    "\u2039b>x\u2039/b>",
		"":                            "Unnamed app",
		"\u202e\n":                    "Unnamed app",
		strings.Repeat("\u00e9", 100): strings.Repeat("\u00e9", 59) + "\u2026",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
