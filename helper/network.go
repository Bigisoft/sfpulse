package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type sock struct {
	proto string
	state string
	raddr string
	rport int
	lport int
	uid   uint32
	inode uint64
}

var tcpStates = map[string]string{
	"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1", "05": "FIN_WAIT2",
	"06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT", "09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING",
}

// parseAddr decodes "0100007F:0035" (IPv4) or the 32 hex digit IPv6 form.
func parseAddr(s string) (net.IP, int, bool) {
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return nil, 0, false
	}
	raw, err := hex.DecodeString(s[:i])
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, 0, false
	}
	port, err := strconv.ParseUint(s[i+1:], 16, 16)
	if err != nil {
		return nil, 0, false
	}
	// the kernel prints each 32-bit word in host (little endian) order
	ip := make(net.IP, len(raw))
	for w := 0; w < len(raw); w += 4 {
		ip[w], ip[w+1], ip[w+2], ip[w+3] = raw[w+3], raw[w+2], raw[w+1], raw[w]
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip, int(port), true
}

func readSockets() []sock {
	var out []sock
	for _, f := range []string{"tcp", "tcp6", "udp", "udp6"} {
		fh, err := os.Open("/proc/net/" + f)
		if err != nil {
			continue
		}
		proto := strings.TrimSuffix(f, "6")
		sc := bufio.NewScanner(fh)
		sc.Scan() // header
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 10 {
				continue
			}
			rip, rport, ok := parseAddr(fs[2])
			if !ok || rip.IsUnspecified() || rport == 0 {
				continue // listening or unconnected
			}
			_, lport, _ := parseAddr(fs[1])
			st := ""
			if proto == "tcp" {
				st = tcpStates[fs[3]]
				if st == "LISTEN" {
					continue
				}
			}
			uid, _ := strconv.ParseUint(fs[7], 10, 32)
			inode, _ := strconv.ParseUint(fs[9], 10, 64)
			if inode == 0 {
				continue // TIME_WAIT and friends: owned by nobody any more
			}
			out = append(out, sock{proto: proto, state: st, raddr: rip.String(), rport: rport,
				lport: lport, uid: uint32(uid), inode: inode})
		}
		fh.Close()
	}
	return out
}

// socketOwners maps socket inodes to pids by reading /proc/PID/fd of the
// given processes.
func socketOwners(ps []sample, want map[uint64]bool) map[uint64]int {
	owners := map[uint64]int{}
	for _, p := range ps {
		if len(owners) == len(want) {
			break
		}
		dir := "/proc/" + strconv.Itoa(p.pid) + "/fd"
		d, err := os.Open(dir)
		if err != nil {
			continue
		}
		names, _ := d.Readdirnames(-1)
		d.Close()
		for _, n := range names {
			l, err := os.Readlink(dir + "/" + n)
			if err != nil || !strings.HasPrefix(l, "socket:[") {
				continue
			}
			ino, err := strconv.ParseUint(l[8:len(l)-1], 10, 64)
			if err == nil && want[ino] {
				owners[ino] = p.pid
			}
		}
	}
	return owners
}

// ---------- reverse DNS, in the background ----------

type dnsEntry struct {
	name string
	at   time.Time
	done bool
}

type rdns struct {
	mu    sync.Mutex
	cache map[string]*dnsEntry
	sem   chan struct{}
}

func newRDNS() *rdns { return &rdns{cache: map[string]*dnsEntry{}, sem: make(chan struct{}, 4)} }

// lookup returns the cached name ("" while unknown) and starts a lookup if needed.
func (r *rdns) lookup(ip string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.cache[ip]
	if e != nil && (!e.done || time.Since(e.at) < 30*time.Minute) {
		return e.name
	}
	if len(r.cache) > 2000 {
		r.cache = map[string]*dnsEntry{}
	}
	e = &dnsEntry{at: time.Now()}
	r.cache[ip] = e
	select {
	case r.sem <- struct{}{}:
	default:
		delete(r.cache, ip) // busy: try again on the next refresh
		return ""
	}
	go func() {
		defer func() { <-r.sem }()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		names, err := net.DefaultResolver.LookupAddr(ctx, ip)
		name := ""
		if err == nil && len(names) > 0 {
			name = strings.TrimSuffix(names[0], ".")
		}
		r.mu.Lock()
		e.name, e.done, e.at = name, true, time.Now()
		r.mu.Unlock()
	}()
	return ""
}

// ---------- replies ----------

type connJSON struct {
	Proto string `json:"proto"`
	State string `json:"state"`
	Raddr string `json:"raddr"`
	Rport int    `json:"rport"`
	Host  string `json:"host"`
	Lport int    `json:"lport"`
}

type netAppJSON struct {
	ID    string     `json:"id"`
	Kind  string     `json:"kind"`
	Name  string     `json:"name"`
	Icon  string     `json:"icon"`
	Conns []connJSON `json:"conns"`
}

type networkJSON struct {
	OK   bool         `json:"ok"`
	Apps []netAppJSON `json:"apps"`
}

// netGroup is the group a socket belongs to on the Network tab: apps as
// everywhere, other host processes by their own name. A booster's is no help.
func netGroup(e *procEntry) string {
	if e.group == idSystem && e.comm != "" && !e.android && e.booster == noBooster {
		return "sys:" + e.comm
	}
	return e.group
}

// socketGroups assigns each socket to a group. Android apps have their own
// uid, so their sockets are matched by uid; the rest through /proc/PID/fd.
func (h *helper) socketGroups(socks []sock, samples []sample) map[uint64]string {
	android := map[uint32]string{}
	var host []sample
	for _, p := range samples {
		if !p.e.android {
			host = append(host, p)
			continue
		}
		uid, g := p.e.uid, p.e.group
		if uid == 0 || uid == userUID {
			continue // shared with the phone's own processes
		}
		if old := android[uid]; old == "" || old == idAndroidSys || g != idAndroidSys && g < old {
			android[uid] = g
		}
	}
	// whoever has no process any more
	owners := dataWho{ids: h.procs.ids, apps: h.procs.ix.owners}
	res := map[uint64]string{}
	want := map[uint64]bool{}
	for _, s := range socks {
		if g, ok := android[s.uid]; ok {
			res[s.inode] = g
		} else if owners.ids.inside(s.uid) >= 0 {
			res[s.inode] = owners.who(s.uid)
		} else {
			want[s.inode] = true
		}
	}
	if len(want) > 0 {
		byPid := map[int]*procEntry{}
		for _, p := range host {
			byPid[p.pid] = p.e
		}
		for ino, pid := range socketOwners(host, want) {
			res[ino] = netGroup(byPid[pid])
		}
	}
	for _, s := range socks {
		if _, ok := res[s.inode]; !ok {
			res[s.inode] = idSystem
		}
	}
	return res
}

func (h *helper) networkReply() networkJSON {
	samples := h.procs.scan()
	socks := readSockets()
	groups := h.socketGroups(socks, samples)
	byGroup := map[string]*netAppJSON{}
	for _, s := range socks {
		g := groups[s.inode]
		a := byGroup[g]
		if a == nil {
			m := h.procs.ix.meta(g)
			a = &netAppJSON{ID: g, Kind: m.Kind, Name: m.Name, Icon: m.Icon, Conns: []connJSON{}}
			byGroup[g] = a
		}
		a.Conns = append(a.Conns, connJSON{Proto: s.proto, State: s.state, Raddr: s.raddr, Rport: s.rport,
			Host: h.dns.lookup(s.raddr), Lport: s.lport})
	}
	rep := networkJSON{OK: true, Apps: []netAppJSON{}}
	for _, a := range byGroup {
		sort.Slice(a.Conns, func(i, j int) bool {
			x, y := a.Conns[i], a.Conns[j]
			if x.Raddr != y.Raddr {
				return x.Raddr < y.Raddr
			}
			if x.Rport != y.Rport {
				return x.Rport < y.Rport
			}
			return x.Lport < y.Lport
		})
		rep.Apps = append(rep.Apps, *a)
	}
	sort.Slice(rep.Apps, func(i, j int) bool {
		if len(rep.Apps[i].Conns) != len(rep.Apps[j].Conns) {
			return len(rep.Apps[i].Conns) > len(rep.Apps[j].Conns)
		}
		return rep.Apps[i].Name < rep.Apps[j].Name
	})
	return rep
}

// countConns counts the open connections of one group (Detail page).
func (h *helper) countConns(id string, procs []sample) int {
	socks := readSockets()
	n := 0
	if len(procs) > 0 && procs[0].e.android {
		uids := map[uint32]bool{}
		for _, p := range procs {
			uids[p.e.uid] = true
		}
		for _, s := range socks {
			if uids[s.uid] {
				n++
			}
		}
		return n
	}
	want := map[uint64]bool{}
	for _, s := range socks {
		want[s.inode] = true
	}
	return len(socketOwners(procs, want))
}
