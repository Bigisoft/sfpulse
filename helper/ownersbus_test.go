package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// testBus starts a bus of its own and gives a way to connect to it.
func testBus(t *testing.T) (join func() *dbus.Conn) {
	t.Helper()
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
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return func() *dbus.Conn {
		c, err := dbus.Connect(strings.TrimSpace(addr), inOrder())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
}

// fakeMce answers for the display; "" is no answer it can give.
type fakeMce struct{ state atomic.Value }

func (m *fakeMce) Status() (string, *dbus.Error) {
	if s, _ := m.state.Load().(string); s != "" {
		return s, nil
	}
	return "", dbus.MakeFailedError(errors.New("not yet"))
}

// The whole way of the screen's state, with a mce that starts late, restarts
// and does not answer at once.
func TestFollowScreen(t *testing.T) {
	join := testBus(t)
	us, other := join(), join()
	got := make(chan bool, 16)
	want := func(what string, on bool) {
		t.Helper()
		select {
		case v := <-got:
			if v != on {
				t.Fatalf("%s: on is %v", what, v)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nothing", what)
		}
	}
	start := func(state string) (*dbus.Conn, *fakeMce) {
		c, m := join(), &fakeMce{}
		m.state.Store(state)
		if err := c.ExportMethodTable(map[string]interface{}{"get_display_status": m.Status},
			"/com/nokia/mce/request", "com.nokia.mce.request"); err != nil {
			t.Fatal(err)
		}
		if r, err := c.RequestName(mceName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
			t.Fatal(r, err)
		}
		return c, m
	}
	tell := func(c *dbus.Conn, state string) {
		if err := c.Emit("/com/nokia/mce/signal", mceSignal+".display_status_ind", state); err != nil {
			t.Fatal(err)
		}
	}
	if err := followScreen(us, 20*time.Millisecond, func(on bool) { got <- on }); err != nil {
		t.Fatal(err)
	}
	want("without mce", true)
	first, _ := start("off")
	want("mce came up", false)
	tell(other, "on")
	tell(first, "dimmed")
	want("dimmed", true)
	tell(other, "on")
	tell(first, "off")
	want("off", false)
	first.Close()
	_, m := start("")
	time.Sleep(50 * time.Millisecond)
	m.state.Store("on")
	want("the new mce answers late", true)
	select {
	case v := <-got:
		t.Errorf("one more: %v", v)
	case <-time.After(100 * time.Millisecond):
	}
}

// homeScreen has one notice for each owner it is asked about.
type homeScreen struct{ closed chan uint32 }

func (h homeScreen) List(owner string) ([]listedNotice, *dbus.Error) {
	id := map[string]uint32{"sfpulse-bluetooth": 1, remindOwner: 2, noteOwner: 3}[owner]
	return []listedNotice{{App: "Pulse", ID: id, Summary: "x", Actions: []string{},
		Hints: map[string]dbus.Variant{"x-nemo-owner": v(owner)}}}, nil
}

func (h homeScreen) Close(id uint32) *dbus.Error { h.closed <- id; return nil }

// A low battery notice of a test build of 1.8.0 that crashed goes too; what
// was said once (notes.go) stays.
func TestClearNotices(t *testing.T) {
	join := testBus(t)
	us, screen := join(), join()
	h := homeScreen{closed: make(chan uint32, 8)}
	if err := screen.ExportMethodTable(map[string]interface{}{"GetNotifications": h.List, "CloseNotification": h.Close},
		notifyPath, notifyName); err != nil {
		t.Fatal(err)
	}
	if r, err := screen.RequestName(notifyName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal(r, err)
	}
	reminders, err := newSessionNotices(us).clear()
	if err != nil || len(reminders) != 1 {
		t.Fatal(reminders, err)
	}
	got := map[uint32]bool{}
	for len(h.closed) > 0 { // each was answered, so all are in it
		got[<-h.closed] = true
	}
	if len(got) != 2 || !got[1] || !got[2] {
		t.Errorf("closed: %v", got)
	}
}

type fakeCalls struct{ state atomic.Value }

func (m *fakeCalls) State() (string, string, *dbus.Error) {
	return m.state.Load().(string), "normal", nil
}

// The whole way of the call state, with a mce that starts late and restarts
// during a call.
func TestFollowCalls(t *testing.T) {
	join := testBus(t)
	us, other := join(), join()
	got := make(chan bool, 16)
	want := func(what string, on bool) {
		t.Helper()
		select {
		case v := <-got:
			if v != on {
				t.Fatalf("%s: a call is %v", what, v)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nothing", what)
		}
	}
	start := func(state string) *dbus.Conn {
		c, m := join(), &fakeCalls{}
		m.state.Store(state)
		if err := c.ExportMethodTable(map[string]interface{}{"get_call_state": m.State},
			"/com/nokia/mce/request", "com.nokia.mce.request"); err != nil {
			t.Fatal(err)
		}
		if r, err := c.RequestName(mceName, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
			t.Fatal(r, err)
		}
		return c
	}
	tell := func(c *dbus.Conn, state string) {
		if err := c.Emit("/com/nokia/mce/signal", mceSignal+".sig_call_state_ind", state, "normal"); err != nil {
			t.Fatal(err)
		}
	}
	if err := followCalls(us, func(on bool) { got <- on }); err != nil {
		t.Fatal(err)
	}
	want("without mce", false)
	first := start("none")
	want("mce came up", false)
	tell(other, "ringing")
	tell(first, "active")
	want("a call", true)
	first.Close()
	want("mce is gone", false)
	second := start("active")
	want("the new mce knows of the call", true)
	tell(second, "none")
	want("the call is over", false)
}

// On a real bus: a signal sent straight to a connection arrives although no
// match asks for it, and only the sender tells it from a true one.
func TestOwnersOnBus(t *testing.T) {
	join := testBus(t)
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
