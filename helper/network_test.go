package main

import "testing"

func TestSocketOwners(t *testing.T) {
	was := userUID
	defer func() { userUID = was }()
	userUID = fakeUser
	tab, proc := fakeTable(t, phoneIndex(t))
	h := stopHelper(tab)
	android := func(pid int, cmd string, uid uint32) fp {
		return fp{pid: pid, ppid: 1, comm: "x", cmd: cmd, uid: uid, android: true}
	}
	proc.put(
		android(10, "org.example.chat", fakeOffset+10063),
		android(11, "com.android.systemui", fakeOffset+10002),
		android(12, "org.example.chat:sandboxed", fakeOffset+99001),
		android(13, "system_server", fakeOffset+1000),
		android(14, "media", fakeUser), // the container shares the user's own id
	)
	samples := h.procs.scan()
	want := map[uint32]string{
		fakeOffset + 10063: "a:org.example.chat",
		fakeOffset + 10068: "a:org.example.watch", // has no process any more
		fakeOffset + 10002: idAndroidSys,
		fakeOffset + 99001: "a:org.example.chat",
		fakeOffset + 1000:  idAndroidSys,
		fakeOffset + 1051:  idAndroidSys,
		fakeUser:           idSystem,
		510063:             idSystem, // not Android's here
	}
	var socks []sock
	for uid := range want {
		socks = append(socks, sock{uid: uid, inode: uint64(uid)})
	}
	got := h.socketGroups(socks, samples)
	for uid, g := range want {
		if got[uint64(uid)] != g {
			t.Errorf("a socket of %d: %s, want %s", uid, got[uint64(uid)], g)
		}
	}
}

func TestNetworkRowsOfTheSystem(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	p := fp{pid: 50, ppid: 1, comm: "booster [silica", cmd: "booster [silica-qt5]", uid: fakeUser}
	daemon := fp{pid: 51, ppid: 1, comm: "connmand", cmd: "/usr/sbin/connmand"}
	proc.put(p, daemon)
	tab.scan()
	if g := netGroup(tab.cache[50]); g != idSystem {
		t.Errorf("a waiting booster: %s", g)
	}
	if g := netGroup(tab.cache[51]); g != "sys:connmand" {
		t.Errorf("a service: %s", g)
	}
	p.comm, p.cmd = "sync-helper", "/usr/bin/sync-helper"
	proc.put(p)
	tab.scan()
	if g := netGroup(tab.cache[50]); g != "sys:sync-helper" {
		t.Errorf("what the booster became: %s", g)
	}
}
