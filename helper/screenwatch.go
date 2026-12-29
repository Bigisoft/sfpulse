package main

import (
	"log"
	"time"

	"github.com/godbus/dbus/v5"
)

// mce tells about the screen and about calls (callwatch.go).
const (
	mceName   = "com.nokia.mce"
	mceSignal = "com.nokia.mce.signal"
)

// watchScreen follows mce's display state; "dimmed" counts as on.
func (h *helper) watchScreen(c *dbus.Conn) error {
	return followScreen(c, busWait, func(on bool) {
		now := time.Now().Unix()
		h.mu.Lock()
		h.bat.screen.set(on, now)
		h.mu.Unlock()
		h.screenEdge(on, now)
	})
}

// followScreen tells the state of the screen now and at every change for as
// long as the connection lives. A mce that is there but does not answer is
// asked again after a while.
func followScreen(c *dbus.Conn, again time.Duration, set func(on bool)) error {
	ch := make(chan *dbus.Signal, 16)
	c.Signal(ch)
	o := owners{}
	err := o.watch(c, mceName)
	if err == nil {
		err = c.AddMatchSignal(dbus.WithMatchSender(mceName), dbus.WithMatchInterface(mceSignal),
			dbus.WithMatchMember("display_status_ind"))
	}
	if err != nil {
		c.RemoveSignal(ch) // nobody would read it
		return err
	}
	var retry <-chan time.Time
	ask := func() (st string, ok bool) {
		retry = nil
		if err := busCall(c, mceName, "/com/nokia/mce/request",
			"com.nokia.mce.request.get_display_status").Store(&st); err != nil {
			log.Printf("display status: %v", err)
			if o[mceName] != "" {
				retry = time.After(again)
			}
			return "", false
		}
		return st, true
	}
	// after the match: what changes from here on arrives as a signal
	st, ok := ask()
	if !ok {
		st = "on" // assumed until mce tells
	}
	set(st != "off")
	go func() {
		for {
			select {
			case sig, open := <-ch:
				if !open {
					return
				}
				if st, ok := screenSignal(o, sig, ask); ok {
					retry = nil
					set(st != "off")
				}
			case <-retry:
				if st, ok := ask(); ok {
					set(st != "off")
				}
			}
		}
	}()
	return nil
}

// screenSignal gives the display state a signal tells. Only mce itself counts
// (owners.go), and a mce that just started is asked.
func screenSignal(o owners, sig *dbus.Signal, ask func() (string, bool)) (st string, ok bool) {
	if _, now, ok := o.changed(sig); ok {
		if now == "" {
			return "", false
		}
		return ask()
	}
	if !o.sent(sig, mceName) || sig.Name != mceSignal+".display_status_ind" {
		return "", false
	}
	ok = dbus.Store(sig.Body, &st) == nil
	return st, ok
}
