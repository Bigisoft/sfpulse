package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Test builds of 1.8.0 left a block in the system's lists of Bluetooth
// devices. testdata/old-list-block.qml is testdata/old-list.qml (made up) as
// their script changed it.
func TestOldBlockIsTakenOut(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh here")
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	original := read(filepath.Join("testdata", "old-list.qml"))
	blocked := read(filepath.Join("testdata", "old-list-block.qml"))
	if !strings.Contains(blocked, "sfpulse begin") {
		t.Fatal("no block in the test data")
	}
	otherBlock := "Item {\n    // sfpulse begin: Background use (taken out when Pulse is removed)\n    // sfpulse end\n}\n"
	for name, c := range map[string]struct{ is, want string }{
		"block":                   {blocked, original},
		"block, no last newline":  {strings.TrimSuffix(blocked, "\n"), strings.TrimSuffix(original, "\n")},
		"block of another build":  {strings.Replace(blocked, "BluetoothLevel.qml", "Older.qml", 1), original},
		"changed by an update":    {strings.Replace(blocked, "Icon { id: lock }", "Icon { id: other }", 1), strings.Replace(original, "Icon { id: lock }", "Icon { id: other }", 1)},
		"original":                {original, original},
		"block of the other page": {otherBlock, otherBlock},
		"not a whole block":       {strings.Replace(blocked, "// sfpulse end", "//", 1), strings.Replace(blocked, "// sfpulse end", "//", 1)},
	} {
		root := t.TempDir()
		files := []string{filepath.Join(root, "pages", "some-page", "List.qml"), filepath.Join(root, "module", "View.qml")}
		old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
		for _, f := range files {
			if err := os.MkdirAll(filepath.Dir(f), 0755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, f, c.is)
			if err := os.Chtimes(f, old, old); err != nil {
				t.Fatal(err)
			}
		}
		for run := 1; run <= 2; run++ {
			cmd := exec.Command("sh", "sfpulse-old-block.sh")
			// forward slashes: the shell reads the list of folders unquoted
			cmd.Env = append(os.Environ(), "SFPULSE_OLD_DIRS="+filepath.ToSlash(root)+"/pages "+filepath.ToSlash(root)+"/module /nowhere")
			if out, err := cmd.CombinedOutput(); (err != nil) != (name == "not a whole block") {
				t.Errorf("%s: %v %s", name, err, out)
			}
			for _, f := range files {
				if read(f) != c.want {
					t.Errorf("%s, run %d: %s is not as it should be:\n%s", name, run, filepath.Base(f), read(f))
				}
				if st, _ := os.Stat(f); !st.ModTime().Equal(old) {
					t.Errorf("%s: the time changed", name)
				}
				if left, _ := filepath.Glob(filepath.Join(filepath.Dir(f), "*")); len(left) != 1 {
					t.Errorf("%s: files left behind: %v", name, left)
				}
			}
		}
	}
}
