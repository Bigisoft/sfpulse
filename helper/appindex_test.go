package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Android packages without a launcher entry have no name or icon of their
// own: the known ones get a name, and microG's icon for microG's parts. The
// launcher names that mislead for a whole app are replaced too.
func TestAndroidMetaNames(t *testing.T) {
	ix := &appIndex{android: map[string]appMeta{
		"com.google.android.gms": {Kind: "android", Name: "microG Settings", Icon: "/icons/microg.png", Desc: "com.google.android.gms"},
		"org.sfbridge":           {Kind: "android", Name: "Sailfish", Icon: "/icons/bridge.png", Desc: "org.sfbridge"},
		"com.example.app":        {Kind: "android", Name: "Example", Icon: "/icons/example.png", Desc: "com.example.app"},
	}}
	cases := []struct{ pkg, name, icon string }{
		{"com.google.android.gms", "microG", "/icons/microg.png"},
		{"com.android.vending", "microG Companion", "/icons/microg.png"},
		{"app.revanced.android.gms", "ReVanced microG", "/icons/microg.png"},
		{"com.google.android.gsf", "microG Services Framework", "/icons/microg.png"},
		{"org.sfbridge", "Notification bridge", "/icons/bridge.png"},
		{"com.example.app", "Example", "/icons/example.png"},
		{"com.example.other", "com.example.other", ""},
	}
	for _, c := range cases {
		m := ix.androidMeta(c.pkg)
		if m.Name != c.name || m.Icon != c.icon || m.Desc != c.pkg || m.Kind != "android" {
			t.Errorf("%s: want %q %q, got %+v", c.pkg, c.name, c.icon, m)
		}
	}
}

// Without microG's launcher entry the borrowed icon is left empty, so the UI
// shows its Android icon.
func TestAndroidMetaNoMicroG(t *testing.T) {
	ix := &appIndex{android: map[string]appMeta{}}
	if m := ix.androidMeta("com.android.vending"); m.Name != "microG Companion" || m.Icon != "" {
		t.Errorf("got %+v", m)
	}
}

// testIndex reads launcher entries (file name -> Exec and more lines) from
// directories of its own.
func testIndex(t *testing.T, entries map[string]string) *appIndex {
	t.Helper()
	dir := t.TempDir()
	ix := &appIndex{sysDir: dir + "/system", userDir: dir + "/user", androidDir: dir + "/data/app", programDirs: systemBins}
	for _, d := range []string{ix.sysDir, ix.userDir, ix.androidDir, dir + "/data/system"} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, exec := range entries {
		ix.putEntry(t, name, exec)
	}
	ix.refresh(true)
	return ix
}

func (ix *appIndex) putEntry(t *testing.T, name, exec string) {
	t.Helper()
	dir := ix.sysDir
	if strings.HasPrefix(name, "user/") {
		dir, name = ix.userDir, name[5:]
	}
	text := "[Desktop Entry]\nName=" + name + "\nExec=" + exec + "\n"
	if err := os.WriteFile(filepath.Join(dir, name+".desktop"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// again makes the next refresh look, as 20 seconds later.
func (ix *appIndex) again() { ix.checked = time.Time{}; ix.refresh(false) }

func TestEntriesOfOneProgram(t *testing.T) {
	ix := testIndex(t, map[string]string{
		"a-hidden": "/usr/libexec/demo/launch --entry lock\nNoDisplay=true",
		"b-first":  "/usr/libexec/demo/launch --entry one",
		"c-second": "/usr/libexec/demo/launch --entry two",
		"d-watch":  "fingerterm -e /usr/bin/top",
		"terminal": "fingerterm",
		"py-one":   "python3 /usr/share/harbour-one/main.py",
		"py-two":   "python3 /usr/share/harbour-two/main.py",
		"code":     "python3 -c print",
	})
	for key, want := range map[string]string{
		"launch":                                "s:b-first",  // a visible one, always the same
		"fingerterm":                            "s:terminal", // the one that is the program, not one that runs something in it
		"script:/usr/share/harbour-one/main.py": "s:py-one",
		"script:/usr/share/harbour-two/main.py": "s:py-two",
		"python3":                               "",
	} {
		got := ""
		if a := ix.byBin[key]; a != nil {
			got = a.id
		}
		if got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	if ix.sfByID["s:code"] == nil {
		t.Error("an entry without a program of its own is still an entry: a unit can have its name")
	}
	if d := ix.meta("s:py-one").Desc; d != "/usr/share/harbour-one/main.py" {
		t.Errorf("description %q", d)
	}
}

func TestEntryChangedInPlace(t *testing.T) {
	ix := testIndex(t, map[string]string{"harbour-demo": "harbour-old", "user/mine": "mine"})
	gen := ix.gen
	ix.again()
	if ix.gen != gen {
		t.Error("read again without a change")
	}
	ix.putEntry(t, "harbour-demo", "harbour-newer")
	ix.again()
	if ix.byBin["harbour-newer"] == nil || ix.byBin["harbour-old"] != nil || ix.gen == gen {
		t.Error("the changed entry was not read again")
	}
	gen = ix.gen
	ix.putEntry(t, "user/mine", "my-own")
	ix.again()
	if ix.byBin["my-own"] == nil || ix.gen == gen {
		t.Error("the user's changed entry was not read again")
	}
	gen = ix.gen
	os.Remove(filepath.Join(ix.sysDir, "harbour-demo.desktop"))
	ix.again()
	if ix.sfByID["s:harbour-demo"] != nil || ix.gen == gen {
		t.Error("the removed entry is still there")
	}
}

func (ix *appIndex) putPackages(t *testing.T, list string, installed ...string) {
	t.Helper()
	for i, p := range installed {
		if err := os.MkdirAll(filepath.Join(ix.androidDir, "~~"+strconv.Itoa(i)+p, p+"-x=="), 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := ix.packagesList()
	if err := os.WriteFile(file, []byte(list), 0600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Duration(len(list)) * time.Second) // another time for another list
	if err := os.Chtimes(file, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestPackageOwners(t *testing.T) {
	ix := testIndex(t, nil)
	ix.putPackages(t, "org.example.chat 10063 0 x\ncom.android.systemui 10002 0 x\n", "org.example.chat")
	gen := ix.gen
	ix.again()
	if got := ix.owners[10063]; len(got) != 1 || got[0] != "a:org.example.chat" || ix.owners[10002] != nil {
		t.Fatalf("owners: %v", ix.owners)
	}
	if ix.gen == gen {
		t.Error("new owners, but nothing is looked at again")
	}
	// Android writes the list often; only news count
	gen = ix.gen
	ix.putPackages(t, "org.example.chat 10063 1 x\ncom.android.systemui 10002 0 x\n ")
	ix.again()
	if ix.gen != gen {
		t.Error("looked at again without news")
	}
}
