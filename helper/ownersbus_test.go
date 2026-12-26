package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// On a real bus: a signal sent straight to a connection arrives although no
// match asks for it, and only the sender tells it from a true one.
func TestOwnersOnBus(t *testing.T) {
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err) // it must not be left out unnoticed
		}
		t.Skip("no dbus-daemon here")
	}
	cmd := exec.Command(daemon, "--session", "--nofork", "--print-address=1",
		"--address=unix:path="+filepath.Join(t.TempDir(), "bus"))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	join := func() *dbus.Conn {
		c, err := dbus.Connect(strings.TrimSpace(addr), dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	own := func(c *dbus.Conn) {
		if r, err := c.RequestName(mceName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
			t.Fatal(r, err)
		}
	}
	us, first, second, other := join(), join(), join(), join()
	own(first)
	ch := make(chan *dbus.Signal, 16)
	us.Signal(ch)
	o := owners{}
	if err := o.watch(us, mceName); err != nil {
		t.Fatal(err)
	}
	if o[mceName] != first.Names()[0] {
		t.Fatalf("the owner is %q, not %q", o[mceName], first.Names()[0])
	}
	next := func() *dbus.Signal {
		for {
			select {
			case sig := <-ch:
				if sig.Name != busItself+".NameAcquired" {
					return sig
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no signal")
			}
		}
	}
	direct := func(c *dbus.Conn, iface, member string, body ...interface{}) {
		c.Send(&dbus.Message{Type: dbus.TypeSignal, Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldDestination: dbus.MakeVariant(us.Names()[0]),
			dbus.FieldPath:        dbus.MakeVariant(dbus.ObjectPath("/x")),
			dbus.FieldInterface:   dbus.MakeVariant(iface),
			dbus.FieldMember:      dbus.MakeVariant(member),
			dbus.FieldSender:      dbus.MakeVariant(first.Names()[0]), // the bus writes the true one
			dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf(body...)),
		}, Body: body}, nil)
	}
	direct(other, mceSignal, "display_status_ind", "off")
	if o.sent(next(), mceName) {
		t.Error("somebody else is taken for the owner")
	}
	direct(other, busItself, "NameOwnerChanged", mceName, first.Names()[0], other.Names()[0])
	if _, _, ok := o.changed(next()); ok {
		t.Error("somebody else names a new owner")
	}
	direct(first, mceSignal, "display_status_ind", "off")
	if !o.sent(next(), mceName) {
		t.Error("the owner is not believed")
	}
	if _, err := first.ReleaseName(mceName); err != nil {
		t.Fatal(err)
	}
	if _, now, ok := o.changed(next()); !ok || now != "" {
		t.Error("the owner is gone")
	}
	own(second)
	if _, now, ok := o.changed(next()); !ok || now != second.Names()[0] {
		t.Error("the new owner is not followed")
	}
}

func TestUsersProcess(t *testing.T) {
	was := userUID
	defer func() { userUID = was }()
	pid := syscall.Getpid()
	start, err := readStatStart(pid)
	if err != nil {
		t.Fatal(err)
	}
	userUID = uint32(os.Getuid())
	if !usersProcess(pid, start) {
		t.Error("the user's own process")
	}
	if usersProcess(pid, start+1) {
		t.Error("another process with the same number")
	}
	userUID++
	if usersProcess(pid, start) {
		t.Error("a process of somebody else")
	}
}
