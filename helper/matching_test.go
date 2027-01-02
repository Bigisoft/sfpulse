package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A script counts as the program of an entry only if it is the same file,
// also through a symlink; the same name is not enough.
func TestScriptIsTheSameFile(t *testing.T) {
	ix := testIndex(t, nil)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"bin", "share", "home"} {
		os.Mkdir(filepath.Join(dir, d), 0700)
	}
	for _, f := range []string{"share/main.py", "share/other.py", "bin/named", "home/named", "home/demo"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for to, from := range map[string]string{"bin/demo": "../share/main.py", "bin/other": "../share/other.py"} {
		if err := os.Symlink(from, filepath.Join(dir, to)); err != nil {
			t.Fatal(err)
		}
	}
	ix.programDirs = []string{dir + "/bin"}
	ix.putEntry(t, "demo", dir+"/bin/demo")
	ix.putEntry(t, "named", "named")
	ix.putEntry(t, "nowhere", "nowhere")
	ix.putEntry(t, "module", "python3 "+dir+"/bin/other --x")
	ix.again()
	for script, want := range map[string]string{
		"bin/demo":       "s:demo",
		"bin/other":      "s:module",
		"bin/named":      "s:named",
		"home/named":     "",
		"home/demo":      "",
		"home/nowhere":   "",
		"share/main.py":  "s:demo",
		"share/other.py": "s:module",
	} {
		got := ""
		if a := ix.entryOf(programOf([]string{"python3", dir + "/" + script})); a != nil {
			got = a.id
		}
		if got != want {
			t.Errorf("%s: %q, want %q", script, got, want)
		}
	}
}
