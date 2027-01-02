package main

import (
	"bufio"
	"bytes"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const appsDir = "/usr/share/applications"

// the user's own launchers (Android launchers may live here) and the
// installed Android packages
func userAppsDir() string { return "/home/" + userName + "/.local/share/applications" }
func androidData() string { return "/home/.appsupport/instance/" + userName + "/data/app" }

// maxDesktopSize caps what is read of one .desktop file.
const maxDesktopSize = 1 << 20

// Group ids that are not apps.
const (
	idScreen     = "screen"
	idStandby    = "standby"
	idSystem     = "system"      // Sailfish OS: every host process that is not an app
	idAndroidSys = "sys:android" // the Android container itself and its system packages
	idHome       = "s:lipstick"
	idSelf       = "s:sfpulse"
)

type appMeta struct {
	Kind string
	Name string
	Icon string
	Desc string // package or executable, for the secondary line
}

type sfApp struct {
	id     string
	prog   program
	name   string
	icon   string
	hidden bool

	mine   bool   // from the user's directory
	shared bool   // mine, and an entry of the system starts the same program
	copied bool   // mine, and the system has an entry of the same name
	file   string // where the program really is, "" when it was not found
}

// appIndex maps processes to apps using the .desktop files and the list of
// installed Android packages. Reloaded when one of them changes.
type appIndex struct {
	sysDir, userDir string // launcher entries
	androidDir      string // installed Android apps
	programDirs     []string

	gen       uint64 // counts the changes: what was decided before one may be wrong
	entries   uint64 // the entry files as they were read
	dataStamp time.Time
	listStamp time.Time
	checked   time.Time

	byBin      map[string]*sfApp // program.key -> app
	sfByID     map[string]*sfApp
	android    map[string]appMeta // package -> launcher name/icon
	thirdParty map[string]bool    // packages installed by the user
	owners     map[int64][]string // Android user id -> group ids of its packages installed by the user, sorted
	tpShared   atomic.Value       // thirdParty for other goroutines
}

func newAppIndex() *appIndex {
	ix := &appIndex{sysDir: appsDir, userDir: userAppsDir(), androidDir: androidData(),
		programDirs: append([]string{"/home/" + userName + "/.local/bin", "/home/" + userName + "/bin"}, systemBins...)}
	ix.refresh(true)
	return ix
}

func modTime(path string) time.Time {
	st, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// stampEntries changes when an entry file is added, removed or written again,
// also in place, which a directory's own time does not tell.
func (ix *appIndex) stampEntries() uint64 {
	h := fnv.New64a()
	for _, dir := range []string{ix.sysDir, ix.userDir} {
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			if !strings.HasSuffix(f.Name(), ".desktop") {
				continue
			}
			path := filepath.Join(dir, f.Name())
			stat := os.Stat
			if dir == ix.userDir {
				stat = os.Lstat // not followed when read either
			}
			if st, err := stat(path); err == nil {
				fmt.Fprintln(h, path, st.Size(), st.ModTime().UnixNano())
			}
		}
	}
	return h.Sum64()
}

// refresh reloads what changed; it looks at most every 20 s.
func (ix *appIndex) refresh(force bool) {
	if !force && time.Since(ix.checked) < 20*time.Second {
		return
	}
	ix.checked = time.Now()
	if n := ix.stampEntries(); force || n != ix.entries {
		ix.entries = n
		ix.loadDesktop()
		ix.gen++
	}
	d, l := modTime(ix.androidDir), modTime(ix.packagesList())
	if !force && d.Equal(ix.dataStamp) && l.Equal(ix.listStamp) {
		return
	}
	ix.loadThirdParty()
	ix.dataStamp, ix.listStamp = d, l
	if l.IsZero() {
		return // not there at the moment: the owners stay as they were
	}
	if o := parsePackagesList(readPackagesList(ix.packagesList()), ix.thirdParty); !reflect.DeepEqual(o, ix.owners) {
		ix.owners = o
		ix.gen++
	}
}

// openRegular opens a file for reading only if it is a regular file. The
// helper runs as root and also reads the user's own directory, where a FIFO
// would block the open or read forever and a symlink could point anywhere:
// O_NONBLOCK keeps the open from waiting, noFollow refuses a symlink, and
// anything that is not a regular file is skipped.
func openRegular(path string, noFollow bool) (*os.File, error) {
	flags := syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	if noFollow {
		flags |= syscall.O_NOFOLLOW
	}
	fd, err := syscall.Open(path, flags, 0)
	if err != nil {
		return nil, err
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		syscall.Close(fd)
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	return os.NewFile(uintptr(fd), path), nil
}

// parseDesktop reads the [Desktop Entry] keys of a .desktop file. Files in
// the user's directory are not followed through symlinks.
func parseDesktop(path string, noFollow bool) map[string]string {
	f, err := openRegular(path, noFollow)
	if err != nil {
		return nil
	}
	defer f.Close()
	kv := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(f, maxDesktopSize))
	inMain := false
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "[") {
			inMain = l == "[Desktop Entry]"
			continue
		}
		if !inMain {
			continue
		}
		if i := strings.IndexByte(l, '='); i > 0 {
			k := strings.TrimSpace(l[:i])
			if _, seen := kv[k]; !seen {
				kv[k] = strings.TrimSpace(l[i+1:])
			}
		}
	}
	return kv
}

// packagesList is Android's own list of packages and their user ids.
func (ix *appIndex) packagesList() string {
	return filepath.Join(filepath.Dir(ix.androidDir), "system", "packages.list")
}

// maxPackagesList is far above any real list: a line has about 200 bytes.
const maxPackagesList = 4 << 20

// readPackagesList reads the whole lines of the list.
func readPackagesList(path string) string {
	f, err := openRegular(path, false)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPackagesList+1))
	if err != nil {
		return ""
	}
	if len(b) > maxPackagesList {
		b = b[:bytes.LastIndexByte(b[:maxPackagesList], '\n')+1]
	}
	return string(b)
}

// before tells which of two entries stands for the program they both start: a
// visible one, and then one that starts just the program and nothing in it
// (the Terminal, not an entry that runs a command in the Terminal). Otherwise
// the one that was there first.
func (a *sfApp) before(b *sfApp) bool {
	if a.hidden != b.hidden {
		return b.hidden
	}
	return !a.prog.args && b.prog.args
}

// entryOf finds the entry for a program. A script runs under its full path; its
// entry may name it as a program, or go through a symlink.
func (ix *appIndex) entryOf(p program) *sfApp {
	if p.key == "" {
		return nil
	}
	if a := ix.byBin[p.key]; a != nil && a.means(p) {
		return a
	}
	if script, ok := strings.CutPrefix(p.key, scriptKey); ok {
		real := realPath(script)
		for _, key := range []string{scriptKey + real, filepath.Base(script)} {
			if a := ix.byBin[key]; a != nil && (a.prog.path == script || a.file == real) && a.means(p) {
				return a
			}
		}
	}
	return nil
}

var systemBins = []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"}

// systemProgram tells whether a program is part of the system: it came with
// the phone or a package and not from the user. What is called harbour- is an
// app wherever it is.
func systemProgram(path string) bool {
	if strings.Contains(path, "/harbour-") || strings.HasPrefix(path, "/usr/local/") {
		return false
	}
	for _, d := range []string{"/usr/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/etc/"} {
		if strings.HasPrefix(path, d) {
			return true
		}
	}
	return false
}

// locate finds where the program of an entry is, past symlinks.
func (ix *appIndex) locate(p program) string {
	path := p.path
	if path == "" && !strings.Contains(p.key, ":") {
		for _, d := range ix.programDirs {
			if _, err := os.Stat(filepath.Join(d, p.key)); err == nil {
				path = filepath.Join(d, p.key)
				break
			}
		}
	}
	if path == "" {
		return ""
	}
	return realPath(path)
}

// means tells whether an entry can stand for a running program that has the
// name of its own. One of the system always can. One the user made can only for
// a program the user has, so that nobody makes a part of the system an app
// by naming it, and with it everything it started.
func (a *sfApp) means(p program) bool {
	switch {
	case !a.mine || a.shared || strings.HasPrefix(p.key, qmlKey) || strings.HasPrefix(p.key, flatpakKey):
		return true
	case p.path == "": // its name is all it says
		for _, d := range systemBins {
			if _, err := os.Stat(filepath.Join(d, p.key)); err == nil {
				return false
			}
		}
		return !systemProgram(a.file)
	case systemProgram(p.path) || systemProgram(a.file):
		return false
	}
	return a.file == "" || p.path == a.prog.path || realPath(p.path) == a.file
}

func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// entryStarting finds the entry for a program whose name was cut, if only one
// can be meant.
func (ix *appIndex) entryStarting(key string) *sfApp {
	var found *sfApp
	for k, a := range ix.byBin {
		if key != "" && strings.HasPrefix(k, key) && (!a.mine || a.shared || !systemProgram(a.file) && a.file != "") {
			if found != nil {
				return nil
			}
			found = a
		}
	}
	return found
}

func (ix *appIndex) loadDesktop() {
	ix.byBin = map[string]*sfApp{}
	ix.sfByID = map[string]*sfApp{}
	ix.android = map[string]appMeta{}
	files, _ := filepath.Glob(filepath.Join(ix.sysDir, "*.desktop"))
	nSystem := len(files)
	local, _ := filepath.Glob(filepath.Join(ix.userDir, "*.desktop"))
	files = append(files, local...)
	for i, p := range files {
		kv := parseDesktop(p, i >= nSystem)
		if kv == nil {
			continue
		}
		base := strings.TrimSuffix(filepath.Base(p), ".desktop")
		if pkg := kv["X-apkd-packageName"]; pkg != "" {
			ix.android[pkg] = appMeta{Kind: "android", Name: kv["Name"], Icon: kv["Icon"], Desc: pkg}
			continue
		}
		exec := splitExec(kv["Exec"])
		if len(exec) == 0 {
			continue
		}
		a := &sfApp{id: "s:" + base, prog: programOf(exec), name: kv["Name"], icon: kv["Icon"],
			hidden: strings.EqualFold(kv["NoDisplay"], "true"), mine: i >= nSystem}
		a.file = ix.locate(a.prog)
		if a.name == "" {
			a.name = base
		}
		if old := ix.sfByID[a.id]; a.mine && old != nil {
			a.copied = !old.mine || old.copied
		}
		ix.sfByID[a.id] = a
		if a.prog.key == "" {
			continue
		}
		old, ok := ix.byBin[a.prog.key]
		if a.mine && ok {
			a.shared = !old.mine || old.shared
		}
		if !ok || a.before(old) {
			ix.byBin[a.prog.key] = a
		}
		if real := scriptKey + a.file; a.file != "" && a.file != a.prog.path && ix.byBin[real] == nil {
			ix.byBin[real] = a // a script that is started through a symlink
		}
	}
}

func (ix *appIndex) loadThirdParty() {
	tp := map[string]bool{}
	dirs, _ := filepath.Glob(filepath.Join(ix.androidDir, "*", "*"))
	for _, d := range dirs {
		name := filepath.Base(d)
		if i := strings.IndexByte(name, '-'); i > 0 {
			tp[name[:i]] = true
		}
	}
	ix.thirdParty = tp
	ix.tpShared.Store(tp)
}

// thirdPartyShared is safe to call from any goroutine (the map is never
// changed after it is published).
func (ix *appIndex) thirdPartyShared() map[string]bool {
	if m, ok := ix.tpShared.Load().(map[string]bool); ok {
		return m
	}
	return map[string]bool{}
}

// Packages that are installed by the user but belong to the phone's own
// setup: shown, never stopped and never part of "stop all".
var protectedPackages = map[string]bool{
	"org.sfbridge":             true, // notification bridge companion
	"app.revanced.android.gms": true, // microG: push for every app
	"com.google.android.gms":   true,
}

// knownPackage names an Android package that has no launcher entry, or whose
// launcher name misleads for the whole app, and the package whose launcher
// icon it borrows ("" for its own).
type knownPackage struct {
	name     string
	iconFrom string
}

const microG = "com.google.android.gms"

var knownPackages = map[string]knownPackage{
	microG:                     {"microG", ""}, // launcher: "microG Settings"
	"com.android.vending":      {"microG Companion", microG},
	"com.google.android.gsf":   {"microG Services Framework", microG},
	"app.revanced.android.gms": {"ReVanced microG", microG},
	"org.sfbridge":             {"Notification bridge", ""}, // launcher: "Sailfish"
}

func (ix *appIndex) androidMeta(pkg string) appMeta {
	m, ok := ix.android[pkg]
	if !ok {
		m = appMeta{Kind: "android", Desc: pkg}
	}
	if k, ok := knownPackages[pkg]; ok {
		m.Name = k.name
		if k.iconFrom != "" {
			m.Icon = ix.android[k.iconFrom].Icon
		}
	}
	if m.Name == "" {
		m.Name = pkg
	}
	return m
}

// meta describes a group id for the UI.
func (ix *appIndex) meta(id string) appMeta {
	switch {
	case id == idScreen:
		return appMeta{Kind: "screen", Name: "Screen", Icon: "icon-m-display", Desc: "Display and touch"}
	case id == idStandby:
		return appMeta{Kind: "standby", Name: "Standby", Icon: "icon-m-night", Desc: "Idle with the screen off"}
	case id == idSystem:
		return appMeta{Kind: "system", Name: "Sailfish OS", Icon: "icon-m-sailfish", Desc: "System services"}
	case id == idAndroidSys:
		return appMeta{Kind: "system", Name: "Android system", Icon: "icon-m-android", Desc: "App Support"}
	case id == idHome:
		return appMeta{Kind: "sailfish", Name: "Home screen", Icon: "icon-m-home", Desc: "lipstick"}
	case strings.HasPrefix(id, "a:"):
		return ix.androidMeta(id[2:])
	case strings.HasPrefix(id, "s:"):
		if a, ok := ix.sfByID[id]; ok {
			desc := a.prog.shown()
			if desc == "" {
				desc = id[2:]
			}
			return appMeta{Kind: "sailfish", Name: a.name, Icon: a.icon, Desc: desc}
		}
		return appMeta{Kind: "sailfish", Name: id[2:], Icon: "", Desc: id[2:]}
	case strings.HasPrefix(id, "sys:"):
		return appMeta{Kind: "system", Name: id[4:], Icon: "icon-m-setting", Desc: id[4:]}
	}
	return appMeta{Kind: "system", Name: id, Icon: "icon-m-setting", Desc: id}
}
