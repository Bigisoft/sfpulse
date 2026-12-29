package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// The boot guard is what makes "start at boot: off" stick.
//
// An app may switch its own boot receivers back on whenever it runs (AndroidX
// WorkManager does it each time the app schedules background work), and
// nothing in Android lets anyone but the app's own code forbid that. So the
// state on disk cannot be trusted. What can be controlled is the state at the
// one moment that counts: when Android sends LOCKED_BOOT_COMPLETED and
// BOOT_COMPLETED. The guard disables every remembered receiver again at each
// App Support start, after the package manager has come up and before those
// broadcasts go out. On the Jolla Phone 2026 that window is about 2.5 s on a
// warm restart (package manager ready -> broadcasts), longer at a cold boot.
//
// One attach into the container does all the work: a small shell script
// waits inside Android for the package manager, disables all receivers a few
// at a time in parallel (about 30 ms per call), and reports sys.boot_completed
// before and after. Android sets that property just before it sends the two
// broadcasts, so "still empty after the last disable" proves the guard was in
// time. Disabling a receiver that is already off changes nothing; disabling
// one that is on makes Android kill the app's processes, which is harmless
// here because no app runs yet.
//
// Two independent triggers run the same guard; a lock file lets only one of
// them do the work:
//   - App Support's own start sequence runs the hook script
//     /etc/appsupport.conf.d/init/prepare-post-hook.d/50-sfpulse-boot-guard.sh
//     ("sfpulse boot-guard <instance>") as soon as the container is up;
//   - the running helper follows the appsupport@ unit over systemd's D-Bus
//     signals and starts the guard when the unit begins to start. This is the
//     fallback should a future App Support drop the hook directory.
//
// The last runs are kept in android-boot-guard.json (the journal on the phone
// only keeps a few minutes).
const (
	guardLock = "/run/sfpulse-boot-guard.lock"
	guardFile = stateDir + "/android-boot-guard.json"

	guardContainerWait = 2 * time.Minute // for the container to accept an attach
	guardAttachTimeout = 6 * time.Minute // the script itself waits up to 4 minutes for the package manager
	guardParallel      = 6
	guardKeepRuns      = 10
)

var (
	compRe     = regexp.MustCompile(`^[A-Za-z0-9_.]+/[A-Za-z0-9_.$]+$`)
	instanceRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

type guardRun struct {
	At              string   `json:"at"`
	Trigger         string   `json:"trigger"` // hook, systemd
	Result          string   `json:"result"`  // in-time, during-boot, late, no-package-manager, no-container
	Receivers       int      `json:"receivers"`
	Apps            int      `json:"apps"`
	Asleep          int      `json:"asleep"` // apps kept asleep whose background settings were set again
	Gone            []string `json:"gone"`   // receivers that no longer exist (app updated or removed)
	Failed          []string `json:"failed"` // receivers the package manager refused
	BootBefore      string   `json:"bootCompletedBefore"`
	BootAfter       string   `json:"bootCompletedAfter"`
	WaitContainerMs int64    `json:"waitContainerMs"`
	WaitPmMs        int64    `json:"waitPackageManagerMs"`
	ApplyMs         int64    `json:"applyMs"`
}

type guardHistory struct {
	Runs []guardRun `json:"runs"` // newest first
}

// guardScript is run by Android's shell inside the container. The app ops of
// the apps Pulse keeps asleep (sleep.go) are set again after the boot check,
// so they cannot make the guard late.
func guardScript(comps []string, asleep []string) string {
	var b strings.Builder
	b.WriteString(`b0=$(/system/bin/getprop sys.boot_completed)
read u0 x < /proc/uptime
n=0
until /system/bin/cmd package path android >/dev/null 2>&1; do
  n=$((n+1))
  if [ $n -ge 2400 ]; then echo "SFPULSE nopm b0=[$b0]"; exit 0; fi
  /system/bin/sleep 0.1
done
read u1 x < /proc/uptime
d() {
  i=0
  while :; do
    o=$(/system/bin/cmd package disable --user 0 "$1" 2>&1) && return 0
    case "$o" in
      *"Unknown component"*|*"Unknown package"*|*"does not exist in"*) echo "SFPULSE gone $1"; return 0;;
    esac
    i=$((i+1))
    if [ $i -ge 5 ]; then echo "SFPULSE fail $1"; return 0; fi
    /system/bin/sleep 0.2
  done
}
`)
	for i, c := range comps {
		// compRe allows no quote characters, so single quotes are safe ($ stays literal)
		b.WriteString("d '" + c + "' &\n")
		if (i+1)%guardParallel == 0 {
			b.WriteString("wait\n")
		}
	}
	b.WriteString(`wait
b1=$(/system/bin/getprop sys.boot_completed)
read u2 x < /proc/uptime
` + sleepReapplyLines(asleep) + `echo "SFPULSE done b0=[$b0] b1=[$b1] u0=$u0 u1=$u1 u2=$u2"
`)
	return b.String()
}

// runStdin is run() with a script on standard input.
func runStdin(timeout time.Duration, stdin string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return out.String(), ctx.Err()
	}
	return out.String(), err
}

func guardField(line, key string) string {
	i := strings.Index(line, key+"=")
	if i < 0 {
		return ""
	}
	v := line[i+len(key)+1:]
	if strings.HasPrefix(v, "[") {
		if j := strings.IndexByte(v, ']'); j > 0 {
			return v[1:j]
		}
		return ""
	}
	if j := strings.IndexByte(v, ' '); j >= 0 {
		v = v[:j]
	}
	return v
}

func secondsBetween(a, b string) int64 {
	x, e1 := strconv.ParseFloat(a, 64)
	y, e2 := strconv.ParseFloat(b, 64)
	if e1 != nil || e2 != nil || y < x {
		return 0
	}
	return int64((y - x) * 1000)
}

// runBootGuard disables the remembered boot receivers in a starting App
// Support and sets the background settings of the apps kept asleep again. It
// returns false when another guard holds the lock or there is nothing to do.
func runBootGuard(trigger, instance string, disabled map[string][]string, asleep []string) bool {
	var comps []string
	apps := 0
	for _, cs := range disabled {
		n := 0
		for _, c := range uniq(cs) {
			if compRe.MatchString(c) {
				comps = append(comps, c)
				n++
			}
		}
		if n > 0 {
			apps++
		}
	}
	if len(comps) == 0 && len(asleep) == 0 {
		return false // nothing was ever turned off: App Support is not touched
	}
	sort.Strings(comps)

	lock, err := os.OpenFile(guardLock, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		log.Printf("android boot guard (%s): %v", trigger, err)
		return false
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return false // the other trigger is already at work
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)

	args := []string{}
	if instanceRe.MatchString(instance) {
		args = append(args, "-i", instance)
	}
	args = append(args, "/system/bin/sh")
	script := guardScript(comps, asleep)

	r := guardRun{Trigger: trigger, Receivers: len(comps), Apps: apps, Asleep: len(asleep), Gone: []string{}, Failed: []string{}}
	t0 := time.Now()
	var tIn time.Time
	final := ""
	for {
		tIn = time.Now()
		out, _ := runStdin(guardAttachTimeout, script, attachCmd, args...)
		r.Gone, r.Failed = []string{}, []string{}
		for _, l := range strings.Split(out, "\n") {
			l = strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(l, "SFPULSE gone "):
				r.Gone = append(r.Gone, l[len("SFPULSE gone "):])
			case strings.HasPrefix(l, "SFPULSE fail "):
				r.Failed = append(r.Failed, l[len("SFPULSE fail "):])
			case strings.HasPrefix(l, "SFPULSE done "), strings.HasPrefix(l, "SFPULSE nopm "):
				final = l
			}
		}
		if final != "" {
			break
		}
		// no container yet (or it went away under us): try again shortly
		if time.Since(t0) > guardContainerWait {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	r.At = time.Now().Format(time.RFC3339)
	r.WaitContainerMs = tIn.Sub(t0).Milliseconds()
	r.BootBefore = guardField(final, "b0")
	switch {
	case final == "":
		r.Result = "no-container"
		log.Printf("android boot guard (%s): App Support did not come up within %v, nothing applied", trigger, guardContainerWait)
	case strings.HasPrefix(final, "SFPULSE nopm "):
		r.Result = "no-package-manager"
		log.Printf("android boot guard (%s): Android's package manager did not answer, nothing applied", trigger)
	default:
		r.BootAfter = guardField(final, "b1")
		r.WaitPmMs = secondsBetween(guardField(final, "u0"), guardField(final, "u1"))
		r.ApplyMs = secondsBetween(guardField(final, "u1"), guardField(final, "u2"))
		switch {
		case r.BootAfter == "":
			r.Result = "in-time"
		case r.BootBefore == "":
			r.Result = "during-boot"
		default:
			r.Result = "late"
		}
		detail := fmt.Sprintf("%d receivers of %d apps off (package manager after %d ms, applied in %d ms, %d gone, %d refused), %d apps kept asleep",
			r.Receivers, r.Apps, r.WaitPmMs, r.ApplyMs, len(r.Gone), len(r.Failed), r.Asleep)
		switch r.Result {
		case "in-time":
			log.Printf("android boot guard (%s): in time, before Android's boot broadcasts: %s", trigger, detail)
		case "during-boot":
			log.Printf("android boot guard (%s): Android finished booting while the guard was applying, some apps may have started: %s", trigger, detail)
		default:
			log.Printf("android boot guard (%s): LATE, Android had already finished booting, apps may have started: %s", trigger, detail)
		}
	}
	var h guardHistory
	_ = readJSONFile(guardFile, &h)
	h.Runs = append([]guardRun{r}, h.Runs...)
	if len(h.Runs) > guardKeepRuns {
		h.Runs = h.Runs[:guardKeepRuns]
	}
	if err := writeJSONAtomic(guardFile, &h); err != nil {
		log.Printf("save %s: %v", guardFile, err)
	}
	return true
}

// bootGuardMain is "sfpulse boot-guard [instance]", run by the App Support
// hook script. It never fails: a hook must not disturb App Support's start.
func bootGuardMain(args []string) {
	logToJournal() // the hook gives it no output to write to
	instance := ""
	if len(args) > 0 {
		instance = args[0]
	}
	var st bootStore
	_ = readJSONFile(bootFile, &st) // missing: nothing was ever turned off
	asleep := newSleepMgr(sleepFile, func() map[string]bool { return nil }).packages()
	runBootGuard("hook", instance, st.Disabled, asleep)
}

const systemdName = "org.freedesktop.systemd1"

// watchAppSupport starts the guard when the App Support unit begins to
// start. It costs nothing while idle: the match is for this one unit, so the
// helper is only woken when App Support changes state.
func (h *helper) watchAppSupport(c *dbus.Conn) (err error) {
	const sd = systemdName
	ch := make(chan *dbus.Signal, 16)
	c.Signal(ch)
	defer func() {
		if err != nil {
			c.RemoveSignal(ch) // nobody would read it
		}
	}()
	o := owners{}
	if err := o.watch(c, sd); err != nil {
		return err
	}
	unit := "appsupport@" + userName + ".service"
	mgr := func(method string, args ...interface{}) *dbus.Call {
		return busCall(c, sd, "/org/freedesktop/systemd1", sd+".Manager."+method, args...)
	}
	var path dbus.ObjectPath
	if err := mgr("LoadUnit", unit).Store(&path); err != nil {
		return err
	}
	// systemd only sends unit signals to connections that asked for them
	if err := subscribed(mgr("Subscribe").Err); err != nil {
		return err
	}
	if err := c.AddMatchSignal(dbus.WithMatchSender(sd), dbus.WithMatchObjectPath(path),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")); err != nil {
		return err
	}
	starting := func() bool {
		var a, s dbus.Variant
		// without a limit: a start must not be missed because systemd is busy
		get := func(p string, v *dbus.Variant) error {
			return c.Object(sd, path).Call("org.freedesktop.DBus.Properties.Get", 0, sd+".Unit", p).Store(v)
		}
		if get("ActiveState", &a) != nil || get("SubState", &s) != nil {
			return false
		}
		active, _ := a.Value().(string)
		sub, _ := s.Value().(string)
		// "start" lasts from the launch of the container until Android has
		// booted; auto-restart (waiting to start) and start-post (already
		// booted) are not it
		return active == "activating" && (sub == "start" || sub == "start-pre")
	}
	fire := func() {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("android boot guard: panic: %v", r)
				}
			}()
			runBootGuard("systemd", userName, h.boot.remembered(), h.sleep.packages())
		}()
	}
	go func() {
		was := starting()
		if was {
			fire() // the helper came up while App Support is starting
		}
		for sig := range ch {
			news, restarted := unitSignal(o, sig, path)
			if restarted { // it knows nothing of who had asked for signals
				if err := subscribed(mgr("Subscribe").Err); err != nil {
					log.Printf("App Support signals: %v", err)
				}
			}
			if !news {
				continue
			}
			now := starting()
			if now && !was {
				fire()
			}
			was = now
		}
	}()
	return nil
}

// unitSignal tells whether systemd itself (owners.go) has news about the unit,
// and whether it is a systemd that just came back. What the news are is asked.
func unitSignal(o owners, sig *dbus.Signal, unit dbus.ObjectPath) (news, restarted bool) {
	if _, now, ok := o.changed(sig); ok {
		return now != "", now != ""
	}
	return o.sent(sig, systemdName) && sig.Path == unit &&
		sig.Name == "org.freedesktop.DBus.Properties.PropertiesChanged", false
}

// subscribed: asking systemd for its signals a second time is no failure.
func subscribed(err error) error {
	var refused dbus.Error
	if errors.As(err, &refused) && refused.Name == systemdName+".AlreadySubscribed" {
		return nil
	}
	return err
}
