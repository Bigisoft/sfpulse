package main

import (
	"context"
	"log"
	"time"

	"github.com/godbus/dbus/v5"
)

// watchScreen follows mce's display state; "dimmed" counts as on.
func (h *helper) watchScreen() error {
	ch := make(chan *dbus.Signal, 16)
	h.sys.Signal(ch)
	o := owners{}
	if err := o.watch(h.sys, mceName); err != nil {
		return err
	}
	if err := h.sys.AddMatchSignal(dbus.WithMatchSender(mceName), dbus.WithMatchInterface(mceSignal),
		dbus.WithMatchMember("display_status_ind")); err != nil {
		return err
	}
	ask := func() (string, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var st string
		if err := h.sys.Object(mceName, "/com/nokia/mce/request").
			CallWithContext(ctx, "com.nokia.mce.request.get_display_status", 0).Store(&st); err != nil {
			log.Printf("display status: %v", err)
			return "", false
		}
		return st, true
	}
	set := func(st string) {
		now := time.Now().Unix()
		h.mu.Lock()
		h.bat.screen.set(st != "off", now)
		h.mu.Unlock()
		h.screenEdge(st != "off", now)
	}
	// after the match: what changes from here on arrives as a signal
	st, ok := ask()
	if !ok {
		st = "on" // assumed until mce tells
	}
	set(st)
	go func() {
		for sig := range ch {
			if st, ok := screenSignal(o, sig, ask); ok {
				set(st)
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
