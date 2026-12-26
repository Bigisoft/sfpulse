package main

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// These run the real programs in the kernel, in a control group of their own;
// they need root (CI runs them with sudo).
func bpfGroup(t *testing.T) string {
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	root, err := cgroup2Root("/proc/self/mountinfo")
	if err != nil {
		t.Skip(err)
	}
	dir := filepath.Join(root, "sfpulse-test-"+strconv.Itoa(os.Getpid()))
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { os.Remove(dir) })
	return dir
}

// talk sends and receives from a process of its own inside the group.
func talk(t *testing.T, dir, network, addr string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestBPFTalker")
	cmd.Env = append(os.Environ(), "SFPULSE_TALK="+network+","+addr, "SFPULSE_GROUP="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("talker: %v: %s", err, out)
	}
}

func TestBPFTalker(t *testing.T) {
	v := os.Getenv("SFPULSE_TALK")
	if v == "" {
		t.Skip("only as a helper")
	}
	if err := os.WriteFile(os.Getenv("SFPULSE_GROUP")+"/cgroup.procs", []byte(strconv.Itoa(os.Getpid())), 0); err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial(v[:3], v[4:])
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1000)
	for i := 0; i < 10; i++ {
		if _, err := c.Write(buf); err != nil {
			t.Fatal(err)
		}
		for got := 0; got < 1000; {
			n, err := c.Read(buf)
			if err != nil {
				t.Fatal(err)
			}
			got += n
		}
	}
	c.Close()
}

func TestBPFCounts(t *testing.T) {
	dir := bpfGroup(t)
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		buf := make([]byte, 2000)
		for {
			n, a, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			udp.WriteTo(buf[:n], a)
		}
	}()
	tcp, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				buf := make([]byte, 2000)
				for {
					n, err := c.Read(buf)
					if err != nil {
						return
					}
					c.Write(buf[:n])
				}
			}()
		}
	}()
	b, err := newByteCounter(dir)
	if err != nil {
		t.Fatal(err)
	}
	// a second one, as another program there: both count
	b2, err := newByteCounter(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b2.close()
	if n, err := attached(dir); err != nil || n != 4 {
		t.Fatalf("attached: %d %v, want 4", n, err)
	}
	before := int64(0)
	for _, x := range []struct{ network, addr string }{{"udp", udp.LocalAddr().String()}, {"tcp", tcp.Addr().String()}} {
		talk(t, dir, x.network, x.addr)
		for _, c := range []*byteCounter{b, b2} {
			counts, err := c.read()
			if err != nil {
				t.Fatal(err)
			}
			var sum int64
			for k, n := range counts {
				if k.uid == 0 && k.ifindex != 0 {
					sum += n
				}
			}
			// ten times 1000 bytes each way, and some headers
			if got := sum - before; got < 20000 || got > 24000 {
				t.Errorf("%s: counted %d bytes, want 20000 and some", x.network, got)
			}
			if c == b2 {
				before = sum
			}
		}
	}
	all, _ := b.read()
	for k := range all {
		b.forget([]counterKey{k})
		break
	}
	if rest, err := b.read(); err != nil || len(rest) != len(all)-1 {
		t.Errorf("%d of %d left after forgetting one: %v", len(rest), len(all), err)
	}
	ns, err := b.cost()
	if err != nil {
		t.Logf("cost per packet not measured: %v", err)
	} else {
		t.Logf("cost per packet: %d ns", ns)
	}
	b.close()
	if n, err := attached(dir); err != nil || n != 2 {
		t.Fatalf("after closing one: %d attached %v, want the other 2", n, err)
	}
}

func TestBPFGoesWithTheProcess(t *testing.T) {
	dir := bpfGroup(t)
	cmd := exec.Command(os.Args[0], "-test.run=TestBPFKilled")
	cmd.Env = append(os.Environ(), "SFPULSE_HOLD="+dir)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out.Read(make([]byte, 1)) // attached
	if n, err := attached(dir); err != nil || n != 2 {
		t.Fatalf("attached: %d %v", n, err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	if n, err := attached(dir); err != nil || n != 0 {
		t.Fatalf("after a kill %d are left: %v", n, err)
	}
}

func TestBPFKilled(t *testing.T) {
	dir := os.Getenv("SFPULSE_HOLD")
	if dir == "" {
		t.Skip("only as a helper")
	}
	if _, err := newByteCounter(dir); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("x")
	select {}
}

func TestCgroup2Root(t *testing.T) {
	f := filepath.Join(t.TempDir(), "mountinfo")
	os.WriteFile(f, []byte("31 1 0:26 / /sys/fs/cgroup ro shared:6 - tmpfs tmpfs ro\n"+
		"32 31 0:27 / /sys/fs/cgroup/unified rw,relatime shared:7 - cgroup2 cgroup2 rw,nsdelegate\n"), 0600)
	if got, err := cgroup2Root(f); err != nil || got != "/sys/fs/cgroup/unified" {
		t.Fatalf("%q %v", got, err)
	}
	os.WriteFile(f, []byte("31 1 0:26 / /sys rw - sysfs sysfs rw\n"), 0600)
	if _, err := cgroup2Root(f); err == nil {
		t.Fatal("no error without one")
	}
}
