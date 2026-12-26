package main

import (
	"errors"
	"reflect"
	"testing"
)

type fakePoster struct {
	fail  bool
	notes []note
}

func (f *fakePoster) post(n note) error {
	if f.fail {
		return errors.New("no answer")
	}
	f.notes = append(f.notes, n)
	return nil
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
