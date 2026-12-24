package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	bin    string // basename of the executable, or "sailfish-qml:<name>"
	name   string
	icon   string
	hidden bool
}

// appIndex maps processes to apps using the .desktop files and the list of
// installed Android packages. Reloaded when the directories change.
type appIndex struct {
	dirStamp  time.Time
	userStamp time.Time
	dataStamp time.Time
	checked   time.Time

	byBin      map[string]*sfApp // executable basename -> app
	sfByID     map[string]*sfApp
	android    map[string]appMeta // package -> launcher name/icon
	thirdParty map[string]bool    // packages installed by the user
	tpShared   atomic.Value       // the same map, for other goroutines
}

func newAppIndex() *appIndex {
	ix := &appIndex{}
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

// refresh reloads the index when a directory changed; checks at most every 20 s.
func (ix *appIndex) refresh(force bool) {
	if !force && time.Since(ix.checked) < 20*time.Second {
		return
	}
	ix.checked = time.Now()
	d, u := modTime(appsDir), modTime(userAppsDir())
	if force || !d.Equal(ix.dirStamp) || !u.Equal(ix.userStamp) {
		ix.dirStamp, ix.userStamp = d, u
		ix.loadDesktop()
	}
	if d := modTime(androidData()); force || !d.Equal(ix.dataStamp) {
		ix.dataStamp = d
		ix.loadThirdParty()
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

// execBinary finds the program a .desktop Exec line starts, past invoker,
// sailjail and their options. "sailfish-qml X" becomes "sailfish-qml:X".
func execBinary(execLine string) string {
	toks := strings.Fields(execLine)
	wrapper := map[string]bool{"invoker": true, "sailjail": true, "firejail": true, "env": true}
	withValue := map[string]bool{"-p": true, "--profile": true, "-d": true, "--delay": true, "-t": true, "--type": true,
		"-r": true, "--respawn": true, "-a": true, "--app": true, "-F": true, "--desktop-file": true}
	skipNext := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if skipNext {
			skipNext = false
			continue
		}
		if t == "--" {
			continue
		}
		if strings.HasPrefix(t, "-") {
			if withValue[t] {
				skipNext = true
			}
			continue
		}
		if strings.Contains(t, "=") && !strings.HasPrefix(t, "/") {
			continue // VAR=value for env
		}
		base := filepath.Base(t)
		if wrapper[base] {
			continue
		}
		if strings.HasSuffix(base, ".desktop") || strings.HasPrefix(base, "%") {
			continue
		}
		if base == "sailfish-qml" && i+1 < len(toks) {
			return "sailfish-qml:" + toks[i+1]
		}
		return base
	}
	return ""
}

func (ix *appIndex) loadDesktop() {
	ix.byBin = map[string]*sfApp{}
	ix.sfByID = map[string]*sfApp{}
	ix.android = map[string]appMeta{}
	files, _ := filepath.Glob(filepath.Join(appsDir, "*.desktop"))
	nSystem := len(files)
	local, _ := filepath.Glob(filepath.Join(userAppsDir(), "*.desktop"))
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
		bin := execBinary(kv["Exec"])
		if bin == "" {
			continue
		}
		a := &sfApp{id: "s:" + base, bin: bin, name: kv["Name"], icon: kv["Icon"],
			hidden: strings.EqualFold(kv["NoDisplay"], "true")}
		if a.name == "" {
			a.name = base
		}
		ix.sfByID[a.id] = a
		// A visible entry wins over a hidden one for the same program.
		if old, ok := ix.byBin[bin]; !ok || (old.hidden && !a.hidden) {
			ix.byBin[bin] = a
		}
	}
}

func (ix *appIndex) loadThirdParty() {
	tp := map[string]bool{}
	dirs, _ := filepath.Glob(filepath.Join(androidData(), "*", "*"))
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
			desc := a.bin
			if strings.HasPrefix(desc, "sailfish-qml:") {
				desc = "sailfish-qml " + desc[len("sailfish-qml:"):]
			}
			return appMeta{Kind: "sailfish", Name: a.name, Icon: a.icon, Desc: desc}
		}
		return appMeta{Kind: "sailfish", Name: id[2:], Icon: "", Desc: id[2:]}
	case strings.HasPrefix(id, "sys:"):
		return appMeta{Kind: "system", Name: id[4:], Icon: "icon-m-setting", Desc: id[4:]}
	}
	return appMeta{Kind: "system", Name: id, Icon: "icon-m-setting", Desc: id}
}
