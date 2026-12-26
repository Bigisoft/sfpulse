package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------- small file helpers ----------

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readInt64(path string) (int64, bool) {
	v, err := strconv.ParseInt(readTrim(path), 10, 64)
	return v, err == nil
}

func writeJSONAtomic(path string, v interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readJSONFile(path string, v interface{}) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// hasUnknownFields tells whether a file holds more than v has fields for.
func hasUnknownFields(path string, v interface{}) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v) != nil
}

// meminfo returns MemTotal and MemAvailable in kB.
func meminfo() (total, avail int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(fs[1], 10, 64)
		switch fs[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	return
}

// cpuTotals reads the aggregate line of /proc/stat: busy and total ticks.
func cpuTotals() (busy, total uint64) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, 0
	}
	fs := strings.Fields(sc.Text())
	if len(fs) < 5 || fs[0] != "cpu" {
		return 0, 0
	}
	var idle uint64
	for i, s := range fs[1:] {
		v, _ := strconv.ParseUint(s, 10, 64)
		total += v
		if i == 3 || i == 4 { // idle, iowait
			idle += v
		}
	}
	return total - idle, total
}

func numCPU() int {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 1
	}
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "cpu") && len(l) > 3 && l[3] >= '0' && l[3] <= '9' {
			n++
		}
	}
	if n < 1 {
		n = 1
	}
	return n
}

// ---------- the phone's user ----------

// The user whose session bus the app talks to. Sailfish's device owner is
// defaultuser, uid 100000; detectSessionUser replaces these with the owner of
// the seat0 session when there is one.
var (
	userName    = "defaultuser"
	userUID     = uint32(100000)
	userRuntime = "/run/user/100000"
	sessionAddr = "unix:path=/run/user/100000/dbus/user_bus_socket"
)

var userNameRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]*$`)

// detectSessionUser is called once at service start. Early at boot there
// may be no session yet: then the name of uid 100000 from /etc/passwd, else
// the defaults above.
func detectSessionUser() {
	name, uid := "", uint32(0)
	if out, err := run(5*time.Second, "loginctl", "list-sessions", "--no-legend"); err == nil {
		name, uid = seat0User(out)
	}
	if name == "" {
		name, uid = passwdName(readTrimRaw("/etc/passwd"), 100000), 100000
	}
	if name == "" {
		return
	}
	userName, userUID = name, uid
	userRuntime = fmt.Sprintf("/run/user/%d", uid)
	sessionAddr = "unix:path=" + userRuntime + "/dbus/user_bus_socket"
	if name != "defaultuser" || uid != 100000 {
		log.Printf("session user: %s (%d)", name, uid)
	}
}

// seat0User picks the user of the seat0 session from "loginctl
// list-sessions --no-legend" (SESSION UID USER SEAT ...). Only regular users
// (uid 100000 and up) count; with more than one of them nothing is picked.
func seat0User(out string) (string, uint32) {
	name, uid := "", uint32(0)
	for _, l := range strings.Split(out, "\n") {
		fs := strings.Fields(l)
		if len(fs) < 4 || fs[3] != "seat0" {
			continue
		}
		u, err := strconv.ParseUint(fs[1], 10, 32)
		if err != nil || u < 100000 || !userNameRe.MatchString(fs[2]) {
			continue
		}
		if name != "" && (fs[2] != name || uint32(u) != uid) {
			return "", 0
		}
		name, uid = fs[2], uint32(u)
	}
	return name, uid
}

// passwdName returns the name of a uid from the text of /etc/passwd.
func passwdName(passwd string, uid int) string {
	want := strconv.Itoa(uid)
	for _, l := range strings.Split(passwd, "\n") {
		fs := strings.Split(l, ":")
		if len(fs) > 2 && fs[2] == want && userNameRe.MatchString(fs[0]) {
			return fs[0]
		}
	}
	return ""
}

func readTrimRaw(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// ---------- commands ----------

// run executes a command without a shell and returns its combined output.
func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	cmd.WaitDelay = 2 * time.Second // a leftover grandchild holding the pipe must not block us
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return out.String(), ctx.Err()
	}
	return out.String(), err
}

var safeArg = regexp.MustCompile(`^[A-Za-z0-9@._:=/-]+$`)

// runUser executes a command as the device user with the session environment.
// The arguments are checked against a strict pattern because su takes one
// shell command line.
func runUser(timeout time.Duration, args ...string) (string, error) {
	for _, a := range args {
		if !safeArg.MatchString(a) {
			return "", fmt.Errorf("refusing argument %q", a)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	line := "export XDG_RUNTIME_DIR=" + userRuntime + " DBUS_SESSION_BUS_ADDRESS=" + sessionAddr +
		" PATH=/usr/bin:/bin LANG=C; exec " + strings.Join(args, " ")
	cmd := exec.CommandContext(ctx, "/bin/su", userName, "-s", "/bin/sh", "-c", line)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}
	cmd.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

// ---------- numbers ----------

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	i := int(p * float64(len(s)-1))
	return s[i]
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func errJSON(msg string) string {
	b, _ := json.Marshal(map[string]interface{}{"ok": false, "error": msg})
	return string(b)
}

func toJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return errJSON(err.Error())
	}
	return string(b)
}
