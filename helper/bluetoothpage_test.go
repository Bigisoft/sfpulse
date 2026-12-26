package main

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// bluetoothList is a made-up device list with only what
// sfpulse-bluetooth-page.sh looks for. The real ones belong to Jolla and are
// not copied here; SFPULSE_REAL_LISTS may name a folder with copies of them,
// then the tests of applying and restoring run on those too.
//
//go:embed testdata/bluetooth-list.qml
var bluetoothList string

func realLists(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{"made up": bluetoothList}
	files, _ := filepath.Glob(filepath.Join(os.Getenv("SFPULSE_REAL_LISTS"), "*.qml"))
	if os.Getenv("SFPULSE_REAL_LISTS") == "" {
		files = nil
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(f)] = string(b)
	}
	return out
}

type btLists struct {
	t      *testing.T
	pages  string // stands in for the Settings pages, one folder per page
	module string // stands in for the Sailfish.Bluetooth component
}

func newBtLists(t *testing.T) btLists {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh here")
	}
	root := t.TempDir()
	d := btLists{t: t, pages: filepath.Join(root, "pages"), module: filepath.Join(root, "module")}
	for _, dir := range []string{filepath.Join(d.pages, "some-page"), d.module} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func (d btLists) pageList() string   { return filepath.Join(d.pages, "some-page", "List.qml") }
func (d btLists) moduleList() string { return filepath.Join(d.module, "View.qml") }

func (d btLists) write(path, content string) {
	d.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		d.t.Fatal(err)
	}
}

func (d btLists) read(path string) string {
	d.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		d.t.Fatal(err)
	}
	return string(b)
}

func (d btLists) run(mode string) (string, bool) {
	d.t.Helper()
	cmd := exec.Command("sh", "sfpulse-bluetooth-page.sh", mode)
	// forward slashes: the shell reads the list of folders unquoted
	cmd.Env = append(os.Environ(), "SFPULSE_BT_DIRS="+filepath.ToSlash(d.pages)+" "+filepath.ToSlash(d.module)+" /nowhere")
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func (d btLists) must(mode string) {
	d.t.Helper()
	if out, ok := d.run(mode); !ok {
		d.t.Fatalf("%s failed: %s", mode, out)
	}
}

func TestBluetoothPageBlockGoesBesideTheConnectedLine(t *testing.T) {
	d := newBtLists(t)
	d.write(d.moduleList(), bluetoothList)
	if _, ok := d.run("check"); ok {
		t.Fatal("check finds a block in the original list")
	}
	d.must("apply")
	d.must("check")
	got := d.read(d.moduleList())
	i := strings.Index(got, "FadeAnimation {} }\n        }\n        // sfpulse begin")
	j := strings.Index(got, "        // sfpulse end\n\n        Icon { id: lock }")
	if i < 0 || j < i {
		t.Fatalf("the block is not right after the label:\n%s", got)
	}
	for _, want := range []string{
		`source: "file:///usr/share/sfpulse/qml/BluetoothLevel.qml"`,
		"active: !!model.Connected",
		"leftMargin: stateLine.contentWidth", // the label's own id, found in the file
	} {
		if !strings.Contains(got, want) {
			t.Errorf("block lacks %q:\n%s", want, got)
		}
	}
	if d := duplicateQMLProperties(got); len(d) != 0 {
		t.Errorf("%v", d)
	}
}

// Both versions of Settings > Bluetooth get it: App Support's own list and the
// shared component.
func TestBluetoothPageAppliesToEveryListAndRestoresExactly(t *testing.T) {
	for name, content := range realLists(t) {
		for variant, original := range map[string]string{
			"as is":           content,
			"no last newline": strings.TrimSuffix(content, "\n"),
		} {
			d := newBtLists(t)
			old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
			for _, f := range []string{d.pageList(), d.moduleList()} {
				d.write(f, original)
				if err := os.Chtimes(f, old, old); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.Stat(d.pageList())
			d.must("apply")
			first := d.read(d.pageList())
			for _, f := range []string{d.pageList(), d.moduleList()} {
				if !strings.Contains(d.read(f), "sfpulse begin") {
					t.Fatalf("%s, %s: no block in %s", name, variant, filepath.Base(f))
				}
			}
			d.must("apply")
			if d.read(d.pageList()) != first {
				t.Errorf("%s, %s: the second run changed the list", name, variant)
			}
			d.must("restore")
			d.must("restore") // nothing to do any more
			for _, f := range []string{d.pageList(), d.moduleList()} {
				if d.read(f) != original {
					t.Errorf("%s, %s: the original did not come back", name, variant)
				}
				after, _ := os.Stat(f)
				if after.Mode() != before.Mode() || !after.ModTime().Equal(old) {
					t.Errorf("%s, %s: mode or time changed", name, variant)
				}
				if left, _ := filepath.Glob(filepath.Join(filepath.Dir(f), "*")); len(left) != 1 {
					t.Errorf("%s, %s: files left behind: %v", name, variant, left)
				}
			}
		}
	}
}

// A system update puts a new original in place, a newer Pulse another block.
func TestBluetoothPageUpdates(t *testing.T) {
	d := newBtLists(t)
	d.write(d.moduleList(), bluetoothList)
	d.must("apply")
	good := d.read(d.moduleList())
	d.write(d.moduleList(), strings.Replace(good, "BluetoothLevel.qml", "Older.qml", 1))
	d.must("apply")
	if d.read(d.moduleList()) != good {
		t.Error("the old block was not replaced")
	}
	updated := strings.Replace(bluetoothList, "Icon { id: lock }", "Icon { id: other }", 1)
	d.write(d.moduleList(), updated)
	d.must("restore")
	if d.read(d.moduleList()) != updated {
		t.Error("restore changed a list without a block")
	}
	d.must("apply")
	d.must("restore")
	if d.read(d.moduleList()) != updated {
		t.Error("the updated original did not come back")
	}
}

func TestBluetoothPageUnknownLayoutIsLeftAlone(t *testing.T) {
	label := bluetoothList[strings.Index(bluetoothList, "        Label {\n            id: stateLine"):strings.Index(bluetoothList, "        Icon { id: lock }")]
	for name, content := range map[string]string{
		"no such text":     strings.Replace(bluetoothList, "la-connected", "la-other", 1),
		"text twice":       strings.Replace(bluetoothList, label, label+label, 1),
		"no id":            strings.Replace(bluetoothList, "            id: stateLine\n", "", 1),
		"another state":    strings.Replace(bluetoothList, "if (model.Connected)", "if (model.State)", 1),
		"in a column":      strings.Replace(bluetoothList, "delegate: ListItem {", "delegate: Column {", 1),
		"another row":      strings.Replace(bluetoothList, "delegate: ListItem {", "delegate: rowComponent\n    Item {", 1),
		"two delegates":    bluetoothList + "Item {\n    delegate: Item {}\n}\n",
		"other control":    strings.Replace(bluetoothList, "Label {\n            id: stateLine", "Text {\n            id: stateLine", 1),
		"windows lines":    strings.Replace(bluetoothList, "\n", "\r\n", -1),
		"cut off":          bluetoothList[:strings.Index(bluetoothList, "            Behavior on opacity")],
		"damaged block":    strings.Replace(bluetoothList, "        Icon { id: lock }", "        // sfpulse begin: Bluetooth battery (taken out when Pulse is removed)\n        Icon { id: lock }", 1),
		"not a list":       "Item {}\n",
		"text in a column": strings.Replace(bluetoothList, label, "        Column {\n"+regexp.MustCompile(`(?m)^( +)`).ReplaceAllString(label, "    $1")+"        }\n", 1),
	} {
		if content == bluetoothList {
			t.Fatalf("%s: the test text is the original", name)
		}
		d := newBtLists(t)
		d.write(d.moduleList(), content)
		if out, ok := d.run("apply"); ok {
			t.Errorf("%s: apply reports success: %s", name, out)
		}
		if d.read(d.moduleList()) != content {
			t.Errorf("%s: the list was changed", name)
		}
	}
}

// One list that is not known does not keep the other from getting the block.
func TestBluetoothPageOneUnknownList(t *testing.T) {
	d := newBtLists(t)
	odd := strings.Replace(bluetoothList, "            id: stateLine\n", "", 1)
	d.write(d.moduleList(), odd)
	d.write(d.pageList(), bluetoothList)
	d.must("apply")
	if d.read(d.moduleList()) != odd {
		t.Error("the unknown list was changed")
	}
	if !strings.Contains(d.read(d.pageList()), "sfpulse begin") {
		t.Error("the known list has no block")
	}
}

// Both run inside the system's pages, where nothing of Pulse's window exists,
// and the label must not depend on the import that only the other one needs.
func TestBluetoothPageLabelStandsAlone(t *testing.T) {
	for _, name := range []string{"BluetoothLevel.qml", "BluetoothParts.qml"} {
		b, err := os.ReadFile(filepath.Join("..", "app", "qml", name))
		if err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`\bapp\.\w+|\bpageStack\b`).FindString(string(b)); m != "" {
			t.Errorf("%s uses %q of Pulse's own window", name, m)
		}
		if name == "BluetoothLevel.qml" && strings.Contains(string(b), "Nemo.DBus") {
			t.Errorf("%s: the D-Bus import belongs into BluetoothParts.qml", name)
		}
	}
}
