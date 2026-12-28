package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// What the kernel counts about sleep: how often the phone slept, how often
// something kept it from sleeping, how long it was asleep, and which part of
// the hardware or system had something to report just then
// (/sys/class/wakeup). The files are only read when the screen goes off and
// on (night.go), about 10 ms each time.

const (
	wakeupDir  = "/sys/class/wakeup"
	suspendDir = "/sys/power/suspend_stats"

	wokenNames = 5 // unknown sources worth naming
)

// sleepMarks is one reading of the counters. They only grow until a reboot.
type sleepMarks struct {
	ok      bool
	slept   float64              // seconds asleep since boot
	sleeps  int64                // completed sleeps; each one ended with a wake-up
	blocked int64                // sleeps that did not come about
	sources map[string]wakeCount // one entry per source, as the kernel lists them
}

// wakeCount is how many events of one source ended or prevented a sleep.
// Sources can share a name, and come and go.
type wakeCount struct {
	name string
	n    int64
}

// sleepCount is what happened between two readings.
type sleepCount struct {
	ok              bool
	slept           float64
	sleeps, blocked int64
	sources         map[string]int64 // by the kernel's own name
}

var processStart = time.Now()

func readSleepMarks() sleepMarks {
	m := sleepMarks{sources: readWakeups(wakeupDir)}
	up, err := strconv.ParseFloat(strings.Split(readTrim("/proc/uptime")+" ", " ")[0], 64)
	// uptime counts sleep, Go's clock does not. Where it started does not
	// matter: only the difference of two readings of one run is used.
	m.slept = up - time.Since(processStart).Seconds()
	var ok1, ok2 bool
	m.sleeps, ok1 = readInt64(suspendDir + "/success")
	m.blocked, ok2 = readInt64(suspendDir + "/fail")
	m.ok = err == nil && ok1 && ok2
	return m
}

// readWakeups reads the wake-up count of every source that has one.
func readWakeups(dir string) map[string]wakeCount {
	out := map[string]wakeCount{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if n, ok := readInt64(p + "/wakeup_count"); ok && n > 0 {
			if name := readTrim(p + "/name"); name != "" {
				out[e.Name()] = wakeCount{name, n}
			}
		}
	}
	return out
}

// since is what was counted between two readings. An entry that has another
// name now or went back is a new source, so all of it counts.
func (m sleepMarks) since(before sleepMarks) sleepCount {
	d := sleepCount{sources: map[string]int64{}}
	if !m.ok || !before.ok || m.sleeps < before.sleeps || m.blocked < before.blocked || m.slept < before.slept-1 {
		return d
	}
	d.ok = true
	d.slept, d.sleeps, d.blocked = m.slept-before.slept, m.sleeps-before.sleeps, m.blocked-before.blocked
	if d.slept < 0 {
		d.slept = 0
	}
	for entry, c := range m.sources {
		n := c.n
		if b := before.sources[entry]; b.name == c.name && b.n <= n {
			n -= b.n
		}
		if n > 0 {
			d.sources[c.name] += n
		}
	}
	return d
}

// wakeKinds turns the kernel's names into parts a person knows. The first
// pattern that fits wins; the patterns say what the thing is, not which exact
// name it has on one phone. What none of them knows is shown as "Other" with
// its own name.
var wakeKinds = []struct {
	re   *regexp.Regexp
	name string
}{
	{regexp.MustCompile(`(?i)wlan|wi-?fi`), "Wi-Fi"},
	{regexp.MustCompile(`(?i)bluetooth|bluez|(^|[^a-z])bt([^a-z]|$)`), "Bluetooth"},
	{regexp.MustCompile(`(?i)ccci|ccmni|cmipc|modem|rild?([^a-z]|$)|radio|qmi|(^|_)md_|sim[0-9]?([^a-z]|$)`), "Mobile network"},
	{regexp.MustCompile(`(?i)gps|gnss`), "Location"},
	{regexp.MustCompile(`(?i)(^|[^a-z])nfc`), "NFC"},
	{regexp.MustCompile(`(?i)usb`), "USB"},
	{regexp.MustCompile(`(?i)accdet|headset|headphone|jack`), "Headset socket"},
	{regexp.MustCompile(`(?i)charger|(^|_)chg|batter|gauge|auxadc|-adc$`), "Battery and charger"},
	{regexp.MustCompile(`(?i)alarm|timer|(^|[^a-z])rtc|iphb`), "Timers"},
	{regexp.MustCompile(`(?i)(^|[^a-z])fp([^a-z]|$)|fpd|finger`), "Fingerprint reader"},
	{regexp.MustCompile(`(?i)pwrkey|power.?key|gpio.?keys|display|touch`), "Buttons and screen"},
	{regexp.MustCompile(`(?i)sensor`), "Sensors"},
}

func wakeKind(name string) string {
	for _, k := range wakeKinds {
		if k.re.MatchString(name) {
			return k.name
		}
	}
	return ""
}

type wokenRow struct {
	Name string  `json:"name"` // "" for the ones no pattern knows
	Pct  float64 `json:"pct"`  // share of the counted events
	Raw  string  `json:"raw"`  // the kernel's names, for those
}

// wokenBy groups the counts. One wake-up by Wi-Fi moves several of its
// counters (interrupt, driver thread, ...), so the busiest one speaks for a
// part, for the unknown ones together too, and only shares are given, not how many wake-ups each part caused.
func wokenBy(sources map[string]int64) []wokenRow {
	kinds := map[string]int64{}
	var unknown []string
	var other, total int64
	for name, n := range sources {
		if n <= 0 {
			continue
		}
		if k := wakeKind(name); k != "" {
			if n > kinds[k] {
				kinds[k] = n
			}
			continue
		}
		unknown = append(unknown, name)
		if n > other {
			other = n
		}
	}
	total = other
	for _, n := range kinds {
		total += n
	}
	rows := []wokenRow{}
	if total == 0 {
		return rows
	}
	for k, n := range kinds {
		rows = append(rows, wokenRow{Name: k, Pct: round1(float64(n) / float64(total) * 100)})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Pct != rows[j].Pct {
			return rows[i].Pct > rows[j].Pct
		}
		return rows[i].Name < rows[j].Name
	})
	if other > 0 {
		sort.Slice(unknown, func(i, j int) bool {
			a, b := sources[unknown[i]], sources[unknown[j]]
			return a > b || a == b && unknown[i] < unknown[j]
		})
		raw := strings.Join(unknown[:min(len(unknown), wokenNames)], ", ")
		if more := len(unknown) - wokenNames; more > 0 {
			raw += " and " + strconv.Itoa(more) + " more"
		}
		rows = append(rows, wokenRow{Pct: round1(float64(other) / float64(total) * 100), Raw: raw})
	}
	return rows
}
