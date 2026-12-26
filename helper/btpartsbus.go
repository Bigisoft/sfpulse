package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// The outside of btparts.go: BlueZ, the sound server and the wake lock.

type busLink struct {
	c      *dbus.Conn
	closed chan struct{}
}

func openPartsLink() (partsLink, error) {
	c, err := dbus.ConnectSystemBus(dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		return nil, err
	}
	return &busLink{c: c, closed: make(chan struct{})}, nil
}

func (b *busLink) close() {
	close(b.closed)
	b.c.Close()
}

func (b *busLink) objects(ctx context.Context) (btObjects, error) {
	var objs btObjects
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := b.c.Object(bluezName, "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects",
		dbus.FlagNoAutoStart).Store(&objs)
	return objs, err
}

func (b *busLink) call(ctx context.Context, path, method string, args ...interface{}) error {
	return b.c.Object(bluezName, dbus.ObjectPath(path)).CallWithContext(ctx, method, dbus.FlagNoAutoStart, args...).Err
}

func (b *busLink) reports(path string) (<-chan []byte, error) {
	if err := b.c.AddMatchSignal(dbus.WithMatchSender(bluezName), dbus.WithMatchObjectPath(dbus.ObjectPath(path)),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")); err != nil {
		return nil, err
	}
	sigs, out := make(chan *dbus.Signal, 32), make(chan []byte, 32)
	b.c.Signal(sigs)
	go func() {
		for {
			select {
			case <-b.closed:
				return
			case s := <-sigs:
				if s == nil {
					return
				}
				if v := reportValue(s, path); v != nil {
					select {
					case out <- v:
					case <-b.closed:
						return
					}
				}
			}
		}
	}()
	return out, nil
}

// reportValue is the new value of the characteristic in a signal, or nil.
func reportValue(s *dbus.Signal, path string) []byte {
	if string(s.Path) != path || len(s.Body) < 2 {
		return nil
	}
	changed, _ := s.Body[1].(map[string]dbus.Variant)
	v, _ := changed["Value"].Value().([]byte)
	return v
}

// ---------- sound ----------

// pactl speaks to the sound server of the user's session as that user.
// PULSE_SERVER keeps it from starting a server of its own.
func pactl(ctx context.Context, args ...string) (*exec.Cmd, error) {
	fi, err := os.Stat(userRuntime)
	if err != nil {
		return nil, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, errors.New("no owner")
	}
	cmd := exec.CommandContext(ctx, "pactl", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: userUID, Gid: st.Gid}}
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "XDG_RUNTIME_DIR=" + userRuntime,
		"PULSE_SERVER=unix:" + userRuntime + "/pulse/native"}
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

// soundSilent is nil when nothing is played or recorded. Not knowing counts as
// sound.
func soundSilent(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, what := range []string{"sinks", "sources"} {
		cmd, err := pactl(ctx, "list", what)
		if err != nil {
			return err
		}
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("sound state: %v", err)
		}
		if err := silentList(string(out)); err != nil {
			return err
		}
	}
	return nil
}

func silentList(out string) error {
	known := false
	for _, l := range strings.Split(out, "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(l), "State: "); ok {
			known = true
			if s == "RUNNING" {
				return errSound
			}
		}
	}
	if !known {
		return errors.New("sound state: nothing listed")
	}
	return nil
}

// soundEvent sorts a line of "pactl subscribe": a new stream is sound that
// starts; other changes of streams and devices are worth a look. The rest,
// such as our own pactl coming and going, is not.
func soundEvent(line string) (starts, look bool) {
	stream := strings.Contains(line, " on sink-input ") || strings.Contains(line, " on source-output ")
	device := strings.Contains(line, " on sink ") || strings.Contains(line, " on source ")
	return stream && strings.Contains(line, "'new'"), stream || device
}

func soundWatch(ctx context.Context, stop func(error)) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd, err := pactl(ctx, "subscribe")
	if err != nil {
		stop(errSound)
		return
	}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		stop(errSound)
		return
	}
	look := make(chan struct{}, 1)
	read := make(chan struct{})
	go func() {
		defer close(read)
		for s := bufio.NewScanner(out); s.Scan(); {
			starts, worth := soundEvent(s.Text())
			if starts {
				stop(errSound)
			}
			if worth {
				select {
				case look <- struct{}{}:
				default:
				}
			}
		}
	}()
	defer func() {
		cancel()
		<-read
		_ = cmd.Wait()
	}()
	tick := time.NewTicker(5 * time.Second) // in case an event was missed
	defer tick.Stop()
	for {
		if err := soundSilent(ctx); err != nil {
			stop(errSound)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-read: // without events the start of sound would be seen late
			stop(errSound)
			return
		case <-look:
		case <-tick.C:
		}
	}
}

// ---------- wake lock ----------

// holdAwake keeps the phone from sleeping in the middle of a visit; the lock
// ends by itself after 200 seconds, longer than a visit that waits for the
// radio. Without one BlueZ ends a search itself when
// the phone goes to sleep.
func holdAwake() func() {
	const name = "sfpulse-bluetooth"
	_ = os.WriteFile("/sys/power/wake_lock", []byte(name+" 200000000000"), 0)
	return func() { _ = os.WriteFile("/sys/power/wake_unlock", []byte(name), 0) }
}
