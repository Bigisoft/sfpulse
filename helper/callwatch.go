package main

import (
	"log"

	"github.com/godbus/dbus/v5"
)

// watchCalls follows whether a phone call is going on: during one no notice
// pops up, and its drain is nothing unusual.
func (h *helper) watchCalls(c *dbus.Conn) error {
	return followCalls(c, h.inCall.Store)
}

// followCalls tells mce's call state now and at every change for as long as
// the connection lives. Without an answer no call is assumed.
func followCalls(c *dbus.Conn, set func(on bool)) error {
	ch := make(chan *dbus.Signal, 16)
	c.Signal(ch)
	o := owners{}
	err := o.watch(c, mceName)
	if err == nil {
		err = c.AddMatchSignal(dbus.WithMatchSender(mceName), dbus.WithMatchInterface(mceSignal),
			dbus.WithMatchMember("sig_call_state_ind"))
	}
	if err != nil {
		c.RemoveSignal(ch) // nobody would read it
		return err
	}
	ask := func() bool {
		var state, kind string
		if err := busCall(c, mceName, "/com/nokia/mce/request",
			"com.nokia.mce.request.get_call_state").Store(&state, &kind); err != nil {
			log.Printf("call state: %v (assuming no call)", err)
			return false
		}
		return state != "none"
	}
	set(ask()) // after the match: what changes from here on arrives as a signal
	go func() {
		for sig := range ch {
			if on, ok := callSignal(o, sig, ask); ok {
				set(on)
			}
		}
	}()
	return nil
}

// callSignal gives the call state a signal tells. Only mce itself counts
// (owners.go), and a mce that just started is asked.
func callSignal(o owners, sig *dbus.Signal, ask func() bool) (on, ok bool) {
	if _, now, ok := o.changed(sig); ok {
		return now != "" && ask(), true
	}
	var state, kind string
	if !o.sent(sig, mceName) || sig.Name != mceSignal+".sig_call_state_ind" ||
		dbus.Store(sig.Body, &state, &kind) != nil {
		return false, false
	}
	return state != "none", true
}
