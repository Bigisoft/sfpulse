package main

import (
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// Data per app, the side towards the phone: when the counters are read, whose
// they are and which interface is Wi-Fi or mobile data.
//
// The counters are read in the recorder's minute, which runs anyway, and when
// the screen goes off or on. The kernel counts in between without waking
// anything.

const (
	dataSave   = 10 * time.Minute
	dataAsk    = 5 * time.Minute
	dataAskFor = 64 << 10 // bytes on an unknown interface worth a question
	nightLoads = 1 << 20  // bytes that make an app worth naming in the night report
)

// dataWatch is used under the helper lock.
type dataWatch struct {
	counter *byteCounter // nil when the kernel does not let us count
	t       *dataTracker
	who     dataWho
	links   *linkTable
	list    time.Time // of the package list that is in who
	index   time.Time // and of the app index
	saved   time.Time
	asked   int64 // bytes on unknown interfaces at the last question
}

func newDataWatch() *dataWatch {
	w := &dataWatch{t: newDataTracker(stateDir), links: newLinkTable("/sys/class/net")}
	root, err := cgroup2Root("/proc/self/mountinfo")
	if err == nil {
		w.counter, err = newByteCounter(root)
	}
	if err != nil {
		log.Printf("data: not counting: %v", err)
	}
	return w
}

// learnWho keeps up with installed and removed apps.
func (w *dataWatch) learnWho(procs *procTable) {
	if w.who.host == nil {
		w.who.host = parsePasswd(readTrimRaw("/etc/passwd"))
	}
	if len(w.who.ids) == 0 {
		for pid, e := range procs.cache {
			if e.android {
				if w.who.ids = parseUidMap(readTrimRaw("/proc/" + strconv.Itoa(pid) + "/uid_map")); len(w.who.ids) > 0 {
					break
				}
			}
		}
	}
	file := filepath.Join(filepath.Dir(androidData()), "system", "packages.list")
	if at := modTime(file); !at.IsZero() && (!at.Equal(w.list) || !procs.ix.dataStamp.Equal(w.index)) {
		w.list, w.index = at, procs.ix.dataStamp
		w.who.apps = parsePackagesList(readTrimRaw(file), procs.ix.thirdParty)
	}
}

// readData books what was counted since the last time; off is whether the
// screen was off until now. The helper lock is held.
func (h *helper) readData(off bool) {
	w := h.data
	if w == nil || w.counter == nil {
		return
	}
	counts, err := w.counter.read()
	if err != nil {
		log.Printf("data: reading: %v", err)
		return
	}
	w.learnWho(h.procs)
	booked := w.t.book(localTime(time.Now().Unix()).Format("2006-01-02"), counts, w.who.who, w.links.kind, off)
	if off {
		h.night.addData(booked)
	}
	if w.t.waiting < w.asked {
		w.asked = 0
	}
	// only for news: a tunnel (VPN) stays unknown for good
	if w.t.waiting-w.asked >= dataAskFor {
		w.asked = w.t.waiting
		go w.links.ask(h.sys)
	}
	if w.t.dirty && time.Since(w.saved) >= dataSave {
		w.saved = time.Now()
		w.t.save()
	}
}

// stop books the last bytes. The kernel stops counting with the process.
func (h *helper) stopData() {
	h.readData(h.night.off)
	if h.data != nil && h.data.t.dirty {
		h.data.t.save()
	}
}

// loads names the three apps that moved the most data in a night.
func (h *helper) loads(use map[string]int64) []nightLoad {
	out := []nightLoad{}
	for id, n := range use {
		if n >= nightLoads {
			out = append(out, nightLoad{ID: id, Name: h.procs.ix.meta(id).Name, Bytes: n})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// ---------- interfaces ----------

type linkTable struct {
	mu     sync.Mutex
	net    string
	known  map[uint32]string
	mobile map[string]bool // names, as the connection manager last said
	asked  time.Time
}

func newLinkTable(net string) *linkTable {
	return &linkTable{net: net, known: map[uint32]string{}, mobile: map[string]bool{}}
}

// kind says what an interface is. What it was once it stays: the bytes may be
// read after the connection has ended.
func (l *linkTable) kind(index uint32) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if k := l.known[index]; k != "" {
		return k
	}
	name := l.name(index)
	k := ""
	switch {
	case name == "":
	case readTrim(filepath.Join(l.net, name, "type")) == "772": // loopback
		k = linkSkip
	case exists(filepath.Join(l.net, name, "phy80211")):
		k = linkWifi
	case l.mobile[name]:
		k = linkMobile
	}
	if k != "" {
		l.known[index] = k
	}
	return k
}

func (l *linkTable) name(index uint32) string {
	entries, _ := os.ReadDir(l.net)
	for _, e := range entries {
		if v, ok := readInt64(filepath.Join(l.net, e.Name(), "ifindex")); ok && v == int64(index) {
			return e.Name()
		}
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// ask hears from the connection manager, or else the phone service, which
// interfaces carry mobile data. A tunnel (VPN) is none: what goes through it
// is counted again on the way out, for the program that runs it.
func (l *linkTable) ask(c *dbus.Conn) {
	l.mu.Lock()
	wait := !l.asked.IsZero() && time.Since(l.asked) < dataAsk
	if !wait {
		l.asked = time.Now()
	}
	l.mu.Unlock()
	if wait {
		return
	}
	names := mobileInterfaces(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, n := range names {
		l.mobile[n] = true
	}
}

type dbusObject struct {
	Path  dbus.ObjectPath
	Props map[string]dbus.Variant
}

func mobileInterfaces(c *dbus.Conn) []string {
	var services, modems []dbusObject
	call := func(dest string, path dbus.ObjectPath, method string, out *[]dbusObject) {
		if o := c.Object(dest, path).Call(method, 0); o.Err == nil {
			_ = o.Store(out)
		}
	}
	call("net.connman", "/", "net.connman.Manager.GetServices", &services)
	names := cellularServices(services)
	call("org.ofono", "/", "org.ofono.Manager.GetModems", &modems)
	for _, m := range modems {
		var contexts []dbusObject
		call("org.ofono", m.Path, "org.ofono.ConnectionManager.GetContexts", &contexts)
		names = append(names, activeContexts(contexts)...)
	}
	return names
}

func cellularServices(services []dbusObject) []string {
	var out []string
	for _, s := range services {
		if t, _ := s.Props["Type"].Value().(string); t != "cellular" {
			continue
		}
		e, _ := s.Props["Ethernet"].Value().(map[string]dbus.Variant)
		if n, _ := e["Interface"].Value().(string); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func activeContexts(contexts []dbusObject) []string {
	var out []string
	for _, x := range contexts {
		if on, _ := x.Props["Active"].Value().(bool); !on {
			continue
		}
		if t, _ := x.Props["Type"].Value().(string); t != "internet" {
			continue
		}
		for _, k := range []string{"Settings", "IPv6.Settings"} {
			s, _ := x.Props[k].Value().(map[string]dbus.Variant)
			if n, _ := s["Interface"].Value().(string); n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}

// ---------- reply ----------

type dataAppJSON struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Icon  string  `json:"icon"`
	Kind  string  `json:"kind"`
	Today dataUse `json:"today"` // bytes: Wi-Fi, mobile, and how much of both with the screen off
	Month dataUse `json:"month"`
}

type dataJSON struct {
	OK        bool          `json:"ok"`
	Available bool          `json:"available"` // the kernel lets Pulse count
	Since     string        `json:"since"`     // first day of this month with a count
	Today     dataUse       `json:"today"`
	Month     dataUse       `json:"month"`
	Apps      []dataAppJSON `json:"apps"` // biggest of the month first, the rest last
}

func (h *helper) dataReply() dataJSON {
	h.readData(false)
	rep := dataJSON{OK: true, Apps: []dataAppJSON{}}
	if h.data == nil {
		return rep
	}
	rep.Available = h.data.counter != nil
	day := localTime(time.Now().Unix()).Format("2006-01-02")
	rep.Since = h.data.t.since(day)
	for _, a := range h.data.t.apps(day) {
		m := appMeta{Kind: "system", Name: "Sailfish and system", Icon: "icon-m-sailfish"}
		if a.id != idDataRest {
			m = h.procs.ix.meta(a.id)
		}
		rep.Today.add(a.today)
		rep.Month.add(a.month)
		rep.Apps = append(rep.Apps, dataAppJSON{ID: a.id, Name: m.Name, Icon: m.Icon, Kind: m.Kind, Today: a.today, Month: a.month})
	}
	return rep
}

// ---------- check by hand ----------

// dataCheck is "sfpulse data-check SECONDS": it counts for a while with
// counters of its own and prints them. It changes and stores nothing.
func dataCheck(args []string) int {
	secs := 60
	if len(args) > 0 {
		secs, _ = strconv.Atoi(args[0])
	}
	root, err := cgroup2Root("/proc/self/mountinfo")
	if err != nil {
		fmt.Println("FAILED:", err)
		return 1
	}
	before, err := attached(root)
	fmt.Printf("top control group %s, programs there now: %d %v\n", root, before, errText(err))
	if secs <= 0 {
		return 0
	}
	c, err := newByteCounter(root)
	if err != nil {
		fmt.Println("FAILED:", err)
		return 1
	}
	defer c.close()
	n, _ := attached(root)
	ns, err := c.cost()
	fmt.Printf("attached, programs there now: %d; one packet costs %d ns %v\n", n, ns, errText(err))
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		fmt.Println("FAILED: system bus:", err)
		return 1
	}
	procs := newProcTable(newAppIndex())
	w := &dataWatch{links: newLinkTable("/sys/class/net")}
	procs.scan()
	w.learnWho(procs)
	fmt.Printf("Android's user ids: %v, apps with an id of their own: %d\n", w.who.ids, len(w.who.apps))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	wire := linkBytes(w.links.net)
	for left := secs; left > 0; left -= 15 {
		select {
		case <-stop:
			left = 0
		case <-time.After(time.Duration(min(left, 15)) * time.Second):
		}
		procs.scan()
		w.learnWho(procs)
		t := time.Now()
		counts, err := c.read()
		took := time.Since(t)
		if err != nil {
			fmt.Println("FAILED:", err)
			return 1
		}
		for k := range counts {
			if w.links.kind(k.ifindex) == "" {
				w.links.ask(sys)
				break
			}
		}
		printCounts(counts, w, wire, took)
	}
	c.close()
	time.Sleep(200 * time.Millisecond) // the kernel lets go a moment later
	after, err := attached(root)
	fmt.Printf("closed, programs there now: %d %v\n", after, errText(err))
	if after != before {
		fmt.Println("FAILED: not as before")
		return 1
	}
	fmt.Println("ok: as before")
	return 0
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return "(" + err.Error() + ")"
}

func linkBytes(net string) map[string]int64 {
	out := map[string]int64{}
	entries, _ := os.ReadDir(net)
	for _, e := range entries {
		in, _ := readInt64(filepath.Join(net, e.Name(), "statistics/rx_bytes"))
		sent, _ := readInt64(filepath.Join(net, e.Name(), "statistics/tx_bytes"))
		out[e.Name()] = in + sent
	}
	return out
}

func printCounts(counts map[counterKey]int64, w *dataWatch, wire map[string]int64, took time.Duration) {
	fmt.Printf("--- %s, %d counters read in %d us\n", time.Now().Format("15:04:05"), len(counts), took.Microseconds())
	now := linkBytes(w.links.net)
	links := map[uint32]map[string]int64{}
	for k, n := range counts {
		if links[k.ifindex] == nil {
			links[k.ifindex] = map[string]int64{}
		}
		id := w.who.who(k.uid)
		if id == "" {
			id = "nobody known"
		}
		links[k.ifindex][id] += n
	}
	for index, use := range links {
		kind, name := w.links.kind(index), w.links.name(index)
		if kind == linkSkip {
			continue
		}
		if kind == "" {
			kind = "unknown"
		}
		var sum int64
		var rows []string
		for id, n := range use {
			sum += n
			rows = append(rows, fmt.Sprintf("  %8d KB  %s", n>>10, id))
		}
		sort.Sort(sort.Reverse(sort.StringSlice(rows)))
		all := now[name] - wire[name]
		share := 0.0
		if all > 0 {
			share = math.Round(float64(sum) / float64(all) * 100)
		}
		fmt.Printf("%s (%s): counted %d KB, the interface says %d KB (%.0f%%)\n%s\n", name, kind, sum>>10, all>>10, share,
			strings.Join(rows, "\n"))
	}
}
