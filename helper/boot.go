package main

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// Android apps start at boot through their BOOT_COMPLETED (and
// LOCKED_BOOT_COMPLETED) broadcast receivers. Turning "start at boot" off
// disables exactly those receiver components with the package manager
// inside App Support (persistent, survives app updates and reboots); turning
// it on enables the components we disabled. The components we disabled are
// remembered in android-boot.json.

const bootFile = stateDir + "/android-boot.json"

var bootActions = []string{"android.intent.action.BOOT_COMPLETED", "android.intent.action.LOCKED_BOOT_COMPLETED"}

type bootStore struct {
	Disabled map[string][]string `json:"disabled"` // package -> components we disabled
}

type bootMgr struct {
	mu      sync.Mutex
	store   bootStore
	enabled map[string][]string // package -> enabled boot receivers (third-party packages only)
	at      time.Time
	ok      bool
	running bool
	ix      func() map[string]bool // third-party packages
}

func newBootMgr(thirdParty func() map[string]bool) *bootMgr {
	m := &bootMgr{ix: thirdParty, enabled: map[string][]string{}}
	if err := readJSONFile(bootFile, &m.store); err != nil || m.store.Disabled == nil {
		m.store.Disabled = map[string][]string{}
	}
	return m
}

// queryReceivers asks the package manager for every enabled boot receiver.
func queryReceivers() (map[string][]string, error) {
	res := map[string][]string{}
	for _, a := range bootActions {
		out, err := run(15*time.Second, attachCmd, "cmd", "package", "query-receivers", "--components", "-a", a)
		if err != nil {
			return nil, fmt.Errorf("App Support is not running")
		}
		for _, l := range strings.Split(out, "\n") {
			l = strings.TrimSpace(l)
			i := strings.IndexByte(l, '/')
			if i <= 0 || strings.ContainsAny(l, " \t") {
				continue
			}
			pkg := l[:i]
			comp := l
			if strings.HasPrefix(l[i+1:], ".") {
				comp = pkg + "/" + pkg + l[i+1:]
			}
			dup := false
			for _, c := range res[pkg] {
				if c == comp {
					dup = true
				}
			}
			if !dup {
				res[pkg] = append(res[pkg], comp)
			}
		}
	}
	return res, nil
}

func (m *bootMgr) refreshNow() error {
	r, err := queryReceivers()
	tp := m.ix()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.at = time.Now()
	if err != nil {
		m.ok = false
		return err
	}
	m.enabled = map[string][]string{}
	for pkg, cs := range r {
		if tp[pkg] {
			m.enabled[pkg] = cs
		}
	}
	m.ok = true
	return nil
}

// ensure refreshes in the background when the data is older than a minute.
// Replies never wait for the package manager (attaching to the container can
// take seconds); until the first answer the Android section is simply empty.
func (m *bootMgr) ensure() {
	m.mu.Lock()
	stale := time.Since(m.at) > time.Minute
	if !stale || m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.mu.Unlock()
	go func() {
		if err := m.refreshNow(); err != nil {
			log.Printf("android boot receivers: %v", err)
		}
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()
}

// state: whether a package starts at boot, and whether we know.
func (m *bootMgr) state(pkg string) (on, known bool) {
	m.ensure()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ok {
		return false, false
	}
	if len(m.enabled[pkg]) > 0 {
		return true, true
	}
	if len(m.store.Disabled[pkg]) > 0 {
		return false, true
	}
	return false, false
}

func (m *bootMgr) items(meta func(string) appMeta) []startupJSON {
	m.ensure()
	type st struct {
		pkg string
		on  bool
	}
	var list []st
	m.mu.Lock()
	if m.ok {
		pkgs := map[string]bool{}
		for p := range m.enabled {
			pkgs[p] = true
		}
		for p, cs := range m.store.Disabled {
			if len(cs) > 0 {
				pkgs[p] = true
			}
		}
		for p := range pkgs {
			list = append(list, st{p, len(m.enabled[p]) > 0})
		}
	}
	m.mu.Unlock()
	out := []startupJSON{}
	for _, x := range list {
		mt := meta(x.pkg)
		out = append(out, startupJSON{ID: "a:" + x.pkg, Kind: "android", Group: "android", Name: mt.Name,
			Desc: x.pkg, Icon: mt.Icon, On: x.on, Locked: protectedPackages[x.pkg]})
	}
	sort.Slice(out, func(i, j int) bool {
		if strings.ToLower(out[i].Name) != strings.ToLower(out[j].Name) {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Desc < out[j].Desc
	})
	return out
}

// set turns boot start of a third-party package on or off.
func (m *bootMgr) set(pkg string, on bool) (bool, error) {
	if protectedPackages[pkg] && !on {
		return false, fmt.Errorf("needed by the phone, cannot be turned off")
	}
	if !pkgRe.MatchString(pkg) || !m.ix()[pkg] {
		return false, fmt.Errorf("not an installed app")
	}
	if err := m.refreshNow(); err != nil {
		return false, err
	}
	m.mu.Lock()
	enabled := append([]string(nil), m.enabled[pkg]...)
	disabled := append([]string(nil), m.store.Disabled[pkg]...)
	m.mu.Unlock()
	var failed []string
	if on {
		var still []string
		for _, c := range disabled {
			if out, err := run(15*time.Second, attachCmd, "cmd", "package", "enable", "--user", "0", c); err != nil {
				failed = append(failed, strings.TrimSpace(out))
				still = append(still, c)
			}
		}
		m.mu.Lock()
		if len(still) > 0 {
			m.store.Disabled[pkg] = still
		} else {
			delete(m.store.Disabled, pkg)
		}
		m.mu.Unlock()
		log.Printf("android boot start on: %s (%d receivers)", pkg, len(disabled)-len(still))
	} else {
		done := disabled
		for _, c := range enabled {
			if out, err := run(15*time.Second, attachCmd, "cmd", "package", "disable", "--user", "0", c); err != nil {
				failed = append(failed, strings.TrimSpace(out))
			} else {
				done = append(done, c)
			}
		}
		m.mu.Lock()
		if len(done) > 0 {
			m.store.Disabled[pkg] = done
		}
		m.mu.Unlock()
		log.Printf("android boot start off: %s (%d receivers)", pkg, len(enabled))
	}
	m.mu.Lock()
	err := writeJSONAtomic(bootFile, &m.store)
	m.mu.Unlock()
	if err != nil {
		log.Printf("save %s: %v", bootFile, err)
	}
	_ = m.refreshNow()
	now, _ := m.state(pkg)
	if len(failed) > 0 {
		return now, fmt.Errorf("package manager: %s", strings.Join(failed, "; "))
	}
	return now, nil
}
