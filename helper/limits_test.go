package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A process can have a command line of any length.
func TestLongCommandLine(t *testing.T) {
	tab, proc := fakeTable(t, phoneIndex(t))
	proc.put(fp{pid: 10, ppid: 1, comm: "fingerterm", cmd: "fingerterm|" + strings.Repeat("x", 3<<20), uid: fakeUser})
	if g := tab.groups()[10]; g != "s:fingerterm" {
		t.Errorf("group %s", g)
	}
	if n := tab.cache[10].space; n != maxProcFile {
		t.Errorf("read %d bytes", n)
	}
}

// Of a list of packages that is too long the whole lines count: half a line
// could have half a number.
func TestLongPackagesList(t *testing.T) {
	ix := testIndex(t, nil)
	var b strings.Builder
	for i := 0; b.Len() <= maxPackagesList; i++ {
		fmt.Fprintf(&b, "org.example.p%d %d 0 x\n", i, 1000000+i)
	}
	path := filepath.Join(t.TempDir(), "list")
	if err := os.WriteFile(path, []byte(b.String()), 0600); err != nil {
		t.Fatal(err)
	}
	got := readPackagesList(path)
	if len(got) > maxPackagesList || !strings.HasSuffix(got, "\n") || len(got) < maxPackagesList-100 {
		t.Errorf("%d bytes, ends in %q", len(got), got[max(len(got)-20, 0):])
	}
	if got := readPackagesList(ix.packagesList()); got != "" {
		t.Errorf("no list: %q", got)
	}
}
