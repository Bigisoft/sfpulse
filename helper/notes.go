package main

import (
	"encoding/base64"
	"encoding/binary"
	"log"
	"sync"
	"time"
	"unicode/utf16"
)

// Notices that are said once and then belong to the user: the drain warning
// and the like. Unlike the Bluetooth ones they are never changed or taken
// back. A note waits while there is no session or the home screen does not
// answer.

const noteKeep = 12 * 3600 // seconds a note may wait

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
	at          int64
}

type notePoster interface {
	post(n note) error
}

type noteBox struct {
	mu      sync.Mutex
	now     func() int64
	out     notePoster // nil while there is no session
	waiting []note
}

func newNoteBox() *noteBox {
	return &noteBox{now: func() int64 { return time.Now().Unix() }}
}

func (b *noteBox) add(n note) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n.at = b.now()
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

func (b *noteBox) flush() {
	for b.out != nil && len(b.waiting) > 0 {
		if n := b.waiting[0]; b.now()-n.at <= noteKeep {
			if err := b.out.post(n); err != nil {
				log.Printf("notice: %v (trying again)", err)
				return
			}
		}
		b.waiting = b.waiting[1:]
	}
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
