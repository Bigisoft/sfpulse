package main

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
)

// Notices that are said once and then belong to the user: the drain warning
// and the like. Unlike the reminder (reminder.go) they are never changed or taken
// back. A note waits while there is no session or the home screen does not
// answer.

const (
	noteKeep  = 12 * 3600 // seconds a note may wait
	noteTries = 5

	nameMaxLen = 60 // of an app's name in a notice, in characters
)

// appBusName is the Pulse app itself on the session bus; a call to it starts
// the app when it is not running (app/org.sfpulse.app.service).
const appBusName = "org.sfpulse.app"

type noteAction struct {
	label  string // of the button
	remote string // what a tap calls, in the home screen's form
}

type note struct {
	title, body string
	icon        string
	open        string       // what a tap on the notice itself calls
	actions     []noteAction // more buttons
	patient     bool         // waits until the phone is neither in use, charging nor in a call
	at          int64
	key         string // finds it again in the home screen's list
	tries       int
	absent      bool // looked up after a failed try: the user never saw it
}

type notePoster interface {
	post(n note) error
	// listed tells whether the home screen has the note
	listed(key string) (bool, error)
}

type noteBox struct {
	mu      sync.Mutex
	now     func() int64
	out     notePoster // nil while there is no session
	busy    bool       // patient notes wait
	waiting []note
}

func newNoteBox() *noteBox {
	return &noteBox{now: func() int64 { return time.Now().Unix() }}
}

func (b *noteBox) add(n note) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n.at = b.now()
	n.key = fmt.Sprintf("%d %s", time.Now().UnixNano(), n.title)
	b.waiting = append(b.waiting, n)
	b.flush()
}

func (b *noteBox) setPoster(p notePoster) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.out = p
	b.flush()
}

// dropPoster ends a session; a newer one that has taken over stays.
func (b *noteBox) dropPoster(p notePoster) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.out == p {
		b.out = nil
	}
}

// setBusy says whether the phone is in use, charging or in a call.
func (b *noteBox) setBusy(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy = on
	b.flush()
}

func (b *noteBox) flush() {
	if b.out == nil {
		return
	}
	var rest []note
	failed := false
	for _, n := range b.waiting {
		if b.now()-n.at > noteKeep {
			continue
		}
		if !failed && !(n.patient && b.busy && (n.tries == 0 || n.absent)) {
			done, err := b.send(&n)
			if done {
				continue
			}
			if err == nil {
				rest = append(rest, n)
				continue
			}
			failed = true // the session side starts over
			log.Printf("notice: %v", err)
			if n.tries >= noteTries {
				continue
			}
		}
		rest = append(rest, n)
	}
	b.waiting = rest
}

// send shows a note. A call that failed may still have come through, when the
// home screen was only slow, so after that it looks first, also while the
// note has to wait: the user may close it in the meantime.
func (b *noteBox) send(n *note) (done bool, err error) {
	if n.tries > 0 && !n.absent {
		there, err := b.out.listed(n.key)
		if err != nil || there {
			return there, err
		}
		n.absent = true
	}
	if n.patient && b.busy {
		return false, nil
	}
	n.tries, n.absent = n.tries+1, false
	err = b.out.post(*n)
	return err == nil, err
}

// remoteAction is a D-Bus call the home screen makes for a tap.
func remoteAction(service, path, method, arg string) string {
	return service + " " + path + " " + service + " " + method + " " + qvariantString(arg)
}

// openPage opens Pulse at an app's page, or at "battery" or "sleeping".
func openPage(page string) string { return remoteAction(appBusName, "/", "openPage", page) }

// qvariantString is a QVariant with a QString as QDataStream writes it, the
// form of the arguments of a remote action.
func qvariantString(s string) string {
	u := utf16.Encode([]rune(s))
	b := []byte{0, 0, 0, 10, 0}
	b = binary.BigEndian.AppendUint32(b, uint32(2*len(u)))
	for _, c := range u {
		b = binary.BigEndian.AppendUint16(b, c)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// cleanName makes an app's own name safe to show in a notice: one line, not
// endless, and without "<" it cannot become rich text.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '<' {
			return '\u2039'
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	r := []rune(strings.TrimSpace(s))
	if len(r) > nameMaxLen {
		r = append(r[:nameMaxLen-1], '\u2026')
	}
	if len(r) == 0 {
		return "Unnamed app"
	}
	return string(r)
}
