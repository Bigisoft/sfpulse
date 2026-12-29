package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// Counts the bytes of every user id and network interface inside the kernel.
//
// Two tiny programs hang on the top control group, one for what comes in and
// one for what goes out. For each packet of a socket they add its size to a
// counter for (user id, interface) and let the packet pass; they cannot do
// anything else. Every Android app has a user id of its own. Counting is by
// packet, so everything counts that goes over IPv4 or IPv6, QUIC too.
//
// The programs are held by this process only (a "link" that is not pinned):
// when it ends, also by a crash or a kill, the kernel removes them. There is
// nothing to clean up, no firewall rule and no mark on a connection. Links
// share the place with other programs and replace none; when one there does not
// share, attaching fails and nothing is counted. The other way round, a program
// that wants this place for itself alone is refused while the helper runs.

const (
	bpfMapCreate   = 0
	bpfMapLookup   = 1
	bpfMapDelete   = 3
	bpfMapNextKey  = 4
	bpfProgLoad    = 5
	bpfProgTestRun = 10
	bpfProgQuery   = 16
	bpfLinkCreate  = 28

	bpfMapHash       = 1
	bpfNoPrealloc    = 1
	bpfCgroupSkb     = 8
	bpfIngress       = 0
	bpfEgress        = 1
	bpfFnLookup      = 1
	bpfFnUpdate      = 2
	bpfFnSocketUID   = 47
	bpfNoExist       = 1
	skbLen, skbIndex = 0, 40 // in struct __sk_buff

	maxCounters = 4096
)

func sysBPF(cmd uintptr, attr unsafe.Pointer, size uintptr) (int, error) {
	nr := uintptr(280) // arm64
	if runtime.GOARCH == "amd64" {
		nr = 321 // the tests in CI
	}
	for {
		r, _, e := syscall.Syscall(nr, cmd, uintptr(attr), size)
		if e == syscall.EINTR || e == syscall.EAGAIN && cmd == bpfProgLoad {
			continue
		}
		if e != 0 {
			return -1, e
		}
		return int(r), nil
	}
}

type counterKey struct{ uid, ifindex uint32 }

type byteCounter struct {
	fds []int // map, programs, links
}

type bpfInsn struct {
	op, dst, src byte
	off          int16
	imm          int32
}

// countProgram is the program, by hand:
//
//	key = { uid of the socket, interface }
//	counter[key] += length of the packet
//	return 1 (let it pass)
func countProgram(mapFd int) []byte {
	const (
		r0, r1, r2, r3, r4, r6, r7, fp = 0, 1, 2, 3, 4, 6, 7, 10
		movReg, movImm, addImm         = 0xbf, 0xb7, 0x07
		load32, store32, store64Imm    = 0x61, 0x63, 0x7a
		call, exit, jeqImm, jneImm     = 0x85, 0x95, 0x15, 0x55
		atomicAdd64, loadImm64         = 0xdb, 0x18
	)
	lookup := []bpfInsn{
		{loadImm64, r1, 1, 0, int32(mapFd)}, {}, // 1: the number is a map
		{movReg, r2, fp, 0, 0}, {addImm, r2, 0, 0, -8},
		{call, 0, 0, 0, bpfFnLookup},
	}
	p := []bpfInsn{
		{movReg, r6, r1, 0, 0},
		{load32, r7, r6, skbLen, 0},
		{call, 0, 0, 0, bpfFnSocketUID},
		{store32, fp, r0, -8, 0},
		{load32, r1, r6, skbIndex, 0},
		{store32, fp, r1, -4, 0},
	}
	p = append(p, lookup...)
	// there: skip the 9 + 5 + 1 that create it
	p = append(p, bpfInsn{jneImm, r0, 0, 15, 0},
		bpfInsn{store64Imm, fp, 0, -16, 0},
		bpfInsn{loadImm64, r1, 1, 0, int32(mapFd)}, bpfInsn{},
		bpfInsn{movReg, r2, fp, 0, 0}, bpfInsn{addImm, r2, 0, 0, -8},
		bpfInsn{movReg, r3, fp, 0, 0}, bpfInsn{addImm, r3, 0, 0, -16},
		bpfInsn{movImm, r4, 0, 0, bpfNoExist},
		bpfInsn{call, 0, 0, 0, bpfFnUpdate})
	p = append(p, lookup...)
	p = append(p, bpfInsn{jeqImm, r0, 0, 1, 0}, // full: not counted
		bpfInsn{atomicAdd64, r0, r7, 0, 0},
		bpfInsn{movImm, r0, 0, 0, 1},
		bpfInsn{exit, 0, 0, 0, 0})
	b := make([]byte, 0, 8*len(p))
	for _, i := range p {
		b = append(b, i.op, i.src<<4|i.dst)
		b = binary.LittleEndian.AppendUint16(b, uint16(i.off))
		b = binary.LittleEndian.AppendUint32(b, uint32(i.imm))
	}
	return b
}

func newByteCounter(cgroup string) (c *byteCounter, err error) {
	c = &byteCounter{}
	defer func() {
		if err != nil {
			c.close()
			c = nil
		}
	}()
	m := struct{ kind, key, value, max, flags uint32 }{bpfMapHash, 8, 8, maxCounters, bpfNoPrealloc}
	mapFd, err := sysBPF(bpfMapCreate, unsafe.Pointer(&m), unsafe.Sizeof(m))
	if err != nil {
		return c, fmt.Errorf("counters: %w", err)
	}
	c.fds = append(c.fds, mapFd)
	dir, err := syscall.Open(cgroup, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return c, fmt.Errorf("control group: %w", err)
	}
	defer syscall.Close(dir)
	for _, at := range []uint32{bpfIngress, bpfEgress} {
		prog, err := loadCount(mapFd, at)
		if err != nil {
			return c, err
		}
		c.fds = append(c.fds, prog)
		l := struct{ prog, target, at, flags uint32 }{uint32(prog), uint32(dir), at, 0}
		link, err := sysBPF(bpfLinkCreate, unsafe.Pointer(&l), unsafe.Sizeof(l))
		if err != nil {
			return c, fmt.Errorf("attaching: %w", err)
		}
		c.fds = append(c.fds, link)
	}
	return c, nil
}

func loadCount(mapFd int, at uint32) (int, error) {
	code, license, text := countProgram(mapFd), []byte("MIT\x00"), make([]byte, 16<<10)
	p := struct {
		kind, count       uint32
		insns, license    unsafe.Pointer
		logLevel, logSize uint32
		log               unsafe.Pointer
		version, flags    uint32
		name              [16]byte
		ifindex, expected uint32
	}{kind: bpfCgroupSkb, count: uint32(len(code) / 8), insns: unsafe.Pointer(&code[0]), license: unsafe.Pointer(&license[0]),
		expected: at}
	copy(p.name[:15], "sfpulse_count")
	fd, err := sysBPF(bpfProgLoad, unsafe.Pointer(&p), unsafe.Sizeof(p))
	if err != nil { // once more, to hear why
		p.logLevel, p.logSize, p.log = 1, uint32(len(text)), unsafe.Pointer(&text[0])
		if fd, err2 := sysBPF(bpfProgLoad, unsafe.Pointer(&p), unsafe.Sizeof(p)); err2 == nil {
			return fd, nil
		}
		err = fmt.Errorf("program: %w %s", err, lastLine(strings.TrimRight(string(text), "\x00")))
	}
	runtime.KeepAlive(code)
	runtime.KeepAlive(license)
	runtime.KeepAlive(text)
	return fd, err
}

// close ends the counting. The kernel does the same when the process ends.
func (c *byteCounter) close() {
	for i := len(c.fds) - 1; i >= 0; i-- {
		syscall.Close(c.fds[i])
	}
	c.fds = nil
}

type mapAttr struct {
	fd, _      uint32
	key, value unsafe.Pointer
	flags      uint64
}

// read returns all counters; they only grow while the counter lives.
func (c *byteCounter) read() (map[counterKey]int64, error) {
	if c == nil || len(c.fds) == 0 {
		return nil, errors.New("not counting")
	}
	out := map[counterKey]int64{}
	key, next, value := new(counterKey), new(counterKey), new(uint64)
	a := mapAttr{fd: uint32(c.fds[0]), value: unsafe.Pointer(next)}
	for n := 0; n <= maxCounters; n++ {
		if _, err := sysBPF(bpfMapNextKey, unsafe.Pointer(&a), unsafe.Sizeof(a)); err != nil {
			if err == syscall.ENOENT {
				return out, nil
			}
			return nil, err
		}
		*key = *next
		g := mapAttr{fd: a.fd, key: unsafe.Pointer(key), value: unsafe.Pointer(value)}
		if _, err := sysBPF(bpfMapLookup, unsafe.Pointer(&g), unsafe.Sizeof(g)); err != nil {
			return nil, err
		}
		out[*key] = int64(*value)
		a.key = unsafe.Pointer(key)
	}
	return out, nil
}

// forget drops counters, of interfaces that are gone.
func (c *byteCounter) forget(keys []counterKey) {
	for _, k := range keys {
		key := new(counterKey)
		*key = k
		a := mapAttr{fd: uint32(c.fds[0]), key: unsafe.Pointer(key)}
		_, _ = sysBPF(bpfMapDelete, unsafe.Pointer(&a), unsafe.Sizeof(a))
	}
}

// cost measures the program on a made-up packet, in ns. It uses counters of
// its own and is not attached to anything.
func (c *byteCounter) cost() (int, error) {
	m := struct{ kind, key, value, max, flags uint32 }{bpfMapHash, 8, 8, 16, bpfNoPrealloc}
	mapFd, err := sysBPF(bpfMapCreate, unsafe.Pointer(&m), unsafe.Sizeof(m))
	if err != nil {
		return 0, err
	}
	defer syscall.Close(mapFd)
	prog, err := loadCount(mapFd, bpfIngress)
	if err != nil {
		return 0, err
	}
	defer syscall.Close(prog)
	packet := make([]byte, 1400)
	packet[12], packet[14] = 0x08, 0x45 // IPv4
	r := struct {
		prog, ret, sizeIn, sizeOut uint32
		in, out                    unsafe.Pointer
		repeat, ns                 uint32
		ctxIn, ctxOut              uint32
		ctx, ctx2                  unsafe.Pointer
	}{prog: uint32(prog), sizeIn: uint32(len(packet)), in: unsafe.Pointer(&packet[0]), repeat: 100000}
	_, err = sysBPF(bpfProgTestRun, unsafe.Pointer(&r), unsafe.Sizeof(r))
	runtime.KeepAlive(packet)
	if err == nil && r.ret != 1 {
		err = fmt.Errorf("the program answered %d", r.ret)
	}
	return int(r.ns), err
}

// attached says how many programs, ours and others, hang on a control group.
func attached(cgroup string) (int, error) {
	dir, err := syscall.Open(cgroup, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	defer syscall.Close(dir)
	sum := 0
	for _, at := range []uint32{bpfIngress, bpfEgress} {
		q := struct {
			target, at, query, flags uint32
			ids                      unsafe.Pointer
			count, _                 uint32
		}{target: uint32(dir), at: at}
		if _, err := sysBPF(bpfProgQuery, unsafe.Pointer(&q), unsafe.Sizeof(q)); err != nil {
			return 0, err
		}
		sum += int(q.count)
	}
	return sum, nil
}

// cgroup2Root finds the top of the control groups all processes are in.
func cgroup2Root(mountinfo string) (string, error) {
	b, err := os.ReadFile(mountinfo)
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		for i := 6; i+1 < len(f); i++ {
			if f[i] == "-" && f[i+1] == "cgroup2" && f[3] == "/" {
				return filepath.Clean(f[4]), nil
			}
		}
	}
	return "", errors.New("no control groups of version 2")
}
