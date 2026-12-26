package main

import "github.com/godbus/dbus/v5"

// Whom a signal is from. Every program on a bus can send any signal, also
// straight to this service, past the match rules. Only the sender's address
// cannot be made up, the bus writes it: so a signal counts when it comes from
// the present owner of the name it speaks for, and news about owners only when
// they come from the bus itself.
//
// A connection used with this needs dbus.NewSequentialSignalHandler: owners
// have to be learned in the order they changed.

const busItself = "org.freedesktop.DBus"

// owners holds, by name, the bus address of its owner; "" means nobody.
type owners map[string]string

// watch follows a name from now on. The match comes first: a change after the
// question arrives as a signal.
func (o owners) watch(c *dbus.Conn, name string) error {
	if err := c.AddMatchSignal(dbus.WithMatchSender(busItself), dbus.WithMatchInterface(busItself),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, name)); err != nil {
		return err
	}
	var owner string
	if c.BusObject().Call(busItself+".GetNameOwner", 0, name).Store(&owner) != nil {
		owner = ""
	}
	o[name] = owner
	return nil
}

// changed takes in the news that a followed name has a new owner.
func (o owners) changed(sig *dbus.Signal) (name, now string, ok bool) {
	var before string
	if sig.Sender != busItself || sig.Name != busItself+".NameOwnerChanged" ||
		dbus.Store(sig.Body, &name, &before, &now) != nil {
		return "", "", false
	}
	if _, followed := o[name]; !followed {
		return "", "", false
	}
	o[name] = now
	return name, now, true
}

// sent tells whether a signal comes from the owner of a followed name.
func (o owners) sent(sig *dbus.Signal, name string) bool {
	return o[name] != "" && sig.Sender == o[name]
}
