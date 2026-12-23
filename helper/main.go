// sfpulse: task manager and battery use recorder for Sailfish OS on the
// Jolla Phone (2026). Runs as root as the system service sfpulse.service.
//
//   - Once a minute it reads the battery (status, level, current, fuel gauge
//     count), the screen state (mce signals) and the CPU time of every
//     process, and splits the drain since the charger was unplugged into
//     Standby, Screen, apps (by CPU share) and the system. The current and
//     the previous discharge are kept in /var/lib/sfpulse/battery.json.
//   - It answers the Pulse app on the user's session bus as org.sfpulse with
//     JSON replies: Battery, Apps, Network, Services, Startup, Detail, and
//     the actions StopApp, ServiceAction and SetStartup. A stopped Android
//     app is kept asleep until the user opens it again (sleep.go). Anything it reports
//     as locked is refused here, whatever the app sends.
//   - "sfpulse boot-guard" is a one-shot mode run by App Support's start
//     hook: it keeps Android apps whose start at boot was turned off from
//     starting (bootguard.go). The service does the same when it sees App
//     Support start.
package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	svcName  = "org.sfpulse"
	svcPath  = "/org/sfpulse"
	stateDir = "/var/lib/sfpulse"
)

type helper struct {
	mu    sync.Mutex
	sys   *dbus.Conn
	sess  *dbus.Conn
	procs *procTable
	cpu   *cpuTracker
	pss   *pssCache
	bat   *recorder
	boot  *bootMgr
	sleep *sleepMgr
	dns   *rdns
	hlth  *healthStore
}

// ---------- D-Bus API ----------

type api struct{ h *helper }

// guard runs one request under the helper lock and turns panics into an
// error reply, so a bug never takes the service down.
func (a api) guard(name string, f func() string) (res string, derr *dbus.Error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("%s: panic: %v", name, r)
			res, derr = errJSON(fmt.Sprintf("internal error in %s", name)), nil
		}
	}()
	a.h.mu.Lock()
	defer a.h.mu.Unlock()
	return f(), nil
}

func (a api) Battery() (string, *dbus.Error) {
	status, cur := readBatteryQuick()
	pct := 0
	if v, ok := readInt64(batDir + "/capacity"); ok {
		pct = int(v)
	}
	return a.guard("Battery", func() string { return toJSON(a.h.batteryReply(status, cur, pct)) })
}

// BatteryHealth does not take the helper lock: it only reads the gauge and
// its own small store.
func (a api) BatteryHealth() (string, *dbus.Error) {
	return toJSON(a.h.hlth.reply()), nil
}

// Temperatures only reads sysfs; no helper lock.
func (a api) Temperatures() (string, *dbus.Error) {
	return toJSON(temperaturesReply()), nil
}

func (a api) Apps(sortBy string) (string, *dbus.Error) {
	return a.guard("Apps", func() string { return toJSON(a.h.appsReply(sortBy)) })
}

func (a api) Network() (string, *dbus.Error) {
	return a.guard("Network", func() string { return toJSON(a.h.networkReply()) })
}

func (a api) Services() (string, *dbus.Error) {
	return a.guard("Services", func() string {
		r := a.h.servicesReply()
		if !r.OK {
			return errJSON("systemd did not answer")
		}
		return toJSON(r)
	})
}

func (a api) Startup() (string, *dbus.Error) {
	return a.guard("Startup", func() string {
		android := a.h.boot.items(a.h.procs.ix.androidMeta)
		return toJSON(a.h.startupReply(android))
	})
}

func (a api) Detail(id string) (string, *dbus.Error) {
	return a.guard("Detail", func() string { return toJSON(a.h.detailReply(id)) })
}

func (a api) StopApp(id string) (string, *dbus.Error) {
	return a.guard("StopApp", func() string {
		if err := a.h.stopApp(id); err != nil {
			return errJSON(err.Error())
		}
		return `{"ok":true}`
	})
}

func (a api) ServiceAction(id, action string) (string, *dbus.Error) {
	return a.guard("ServiceAction", func() string {
		h := a.h
		h.mu.Unlock() // systemd may take a while; nothing shared is touched
		defer h.mu.Lock()
		if err := h.serviceAction(id, action); err != nil {
			return errJSON(err.Error())
		}
		return `{"ok":true}`
	})
}

type setReply struct {
	OK bool `json:"ok"`
	On bool `json:"on"`
}

func (a api) SetStartup(id string, on bool) (string, *dbus.Error) {
	if strings.HasPrefix(id, "a:") {
		now, err := a.h.boot.set(id[2:], on)
		if err != nil {
			return errJSON(err.Error()), nil
		}
		return toJSON(setReply{OK: true, On: now}), nil
	}
	return a.guard("SetStartup", func() string {
		scope, unit, ok := splitUnitID(id)
		if !ok {
			return errJSON("unknown item")
		}
		now, err := a.h.setUnitStartup(scope, unit, on)
		if err != nil {
			return errJSON(err.Error())
		}
		return toJSON(setReply{OK: true, On: now})
	})
}

// ---------- buses ----------

func (h *helper) connectSession() error {
	c, err := dbus.Connect(sessionAddr)
	if err != nil {
		return err
	}
	if err := c.Export(api{h}, svcPath, svcName); err != nil {
		c.Close()
		return err
	}
	r, err := c.RequestName(svcName, dbus.NameFlagDoNotQueue)
	if err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		c.Close()
		return fmt.Errorf("could not own %s (%v, %v)", svcName, r, err)
	}
	h.mu.Lock()
	h.sess = c
	h.mu.Unlock()
	go func() {
		<-c.Context().Done()
		log.Printf("session bus closed")
		h.mu.Lock()
		if h.sess == c {
			h.sess = nil
		}
		h.mu.Unlock()
	}()
	log.Printf("session bus connected")
	return nil
}

// watchScreen follows mce's display state; "dimmed" counts as on.
func (h *helper) watchScreen() error {
	var st string
	err := h.sys.Object("com.nokia.mce", "/com/nokia/mce/request").
		Call("com.nokia.mce.request.get_display_status", 0).Store(&st)
	if err != nil {
		log.Printf("display status: %v (assuming on)", err)
		st = "on"
	}
	h.mu.Lock()
	h.bat.screen.set(st != "off", time.Now().Unix())
	h.mu.Unlock()
	if err := h.sys.AddMatchSignal(dbus.WithMatchInterface("com.nokia.mce.signal"),
		dbus.WithMatchMember("display_status_ind")); err != nil {
		return err
	}
	ch := make(chan *dbus.Signal, 16)
	h.sys.Signal(ch)
	go func() {
		for sig := range ch {
			if sig.Name != "com.nokia.mce.signal.display_status_ind" || len(sig.Body) == 0 {
				continue
			}
			v, _ := sig.Body[0].(string)
			h.mu.Lock()
			h.bat.screen.set(v != "off", time.Now().Unix())
			h.mu.Unlock()
		}
	}()
	return nil
}

func main() {
	log.SetFlags(0)
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "boot-guard" {
		// Run by App Support's start hook: keeps the Android apps whose start
		// at boot was turned off from starting (see bootguard.go).
		bootGuardMain(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "restore-boot" {
		// Run when the package is removed: turns back on the Android boot
		// receivers that were turned off here (see bootrestore.go).
		restoreBootMain()
		return
	}
	detectSessionUser()
	ix := newAppIndex()
	if len(os.Args) > 1 && os.Args[1] == "bench" {
		// Measures the cost of the once-a-minute process scan; changes nothing.
		pt := newProcTable(ix)
		t0 := time.Now()
		n := len(pt.scan())
		t1 := time.Now()
		for i := 0; i < 10; i++ {
			pt.scan()
		}
		fmt.Printf("%d processes: first scan %v, then %v per scan\n", n, t1.Sub(t0), time.Since(t1)/10)
		return
	}
	h := &helper{
		procs: newProcTable(ix),
		cpu:   newCPUTracker(),
		pss:   &pssCache{m: map[int]pssEntry{}},
		bat:   newRecorder(),
		dns:   newRDNS(),
		hlth:  newHealthStore(),
	}
	go h.hlth.loop()
	h.boot = newBootMgr(ix.thirdPartyShared)
	h.boot.ensure() // warm up: the first package manager query is slow
	go h.boot.holdLoop()
	h.sleep = newSleepMgr(sleepFile, ix.thirdPartyShared)
	go h.sleep.loop()

	var err error
	h.sys, err = dbus.ConnectSystemBus()
	if err != nil {
		log.Fatalf("system bus: %v", err)
	}
	if err := h.watchScreen(); err != nil {
		log.Printf("screen signals: %v", err)
	}
	if err := h.watchAppSupport(); err != nil {
		log.Printf("App Support signals: %v", err)
	}
	b := readBattery()
	h.mu.Lock()
	h.minute(b) // baseline for the first interval
	h.mu.Unlock()
	log.Printf("sfpulse: recording battery use (%d Android apps, %d Sailfish apps known)",
		len(ix.thirdParty), len(ix.sfByID))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	fast := time.NewTicker(15 * time.Second)
	defer fast.Stop()
	n := 0
	for {
		h.mu.Lock()
		noSession := h.sess == nil
		h.mu.Unlock()
		if noSession {
			if err := h.connectSession(); err != nil && n%20 == 0 {
				log.Printf("session bus: %v (retrying)", err)
			}
		}
		select {
		case <-stop:
			b := readBattery()
			h.mu.Lock()
			h.minute(b)
			h.bat.save()
			h.mu.Unlock()
			log.Printf("sfpulse: stopped, battery data saved")
			return
		case <-fast.C:
			n++
			st, cur := readBatteryQuick()
			var b batReading
			if n%4 == 0 {
				b = readBattery()
			}
			h.mu.Lock()
			h.bat.sampleCurrent(st, cur)
			if n%4 == 0 {
				h.minute(b)
			}
			h.mu.Unlock()
		}
	}
}
