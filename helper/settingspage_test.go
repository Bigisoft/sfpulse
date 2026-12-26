package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// settingsPage is a made-up page with only what sfpulse-settings-page.sh
// looks for. The real page belongs to Jolla and is not copied here.
const settingsPage = `import QtQuick 2.0
import Sailfish.Silica 1.0

Page {
    id: appPage

    property string packageName
    property bool starts

    Column {
        width: parent.width

        TextSwitch {
            text: "First"
        }

        TextSwitch {
            text: "Example"
            onClicked: {
                bus.typedCall("setAppStartOnBootup", [{"type": "b", "value": !appPage.starts}])
            }
        }

        Label { text: "After" }
    }
}
`

type pageDir struct {
	t    *testing.T
	root string
	page string
}

func newPageDir(t *testing.T, content string) pageDir {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh here")
	}
	d := pageDir{t: t, root: t.TempDir()}
	d.page = filepath.Join(d.root, "some-dir", "somePage.qml")
	if err := os.MkdirAll(filepath.Dir(d.page), 0755); err != nil {
		t.Fatal(err)
	}
	d.write(d.page, content)
	d.write(filepath.Join(d.root, "Other.qml"), "Item {}\n")
	return d
}

func (d pageDir) write(path, content string) {
	d.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		d.t.Fatal(err)
	}
}

func (d pageDir) read() string {
	d.t.Helper()
	b, err := os.ReadFile(d.page)
	if err != nil {
		d.t.Fatal(err)
	}
	return string(b)
}

func (d pageDir) run(mode string) (string, bool) {
	d.t.Helper()
	cmd := exec.Command("sh", "sfpulse-settings-page.sh", mode)
	cmd.Env = append(os.Environ(), "SFPULSE_PAGES="+d.root)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

func (d pageDir) must(mode string) {
	d.t.Helper()
	if out, ok := d.run(mode); !ok {
		d.t.Fatalf("%s failed: %s", mode, out)
	}
}

func TestSettingsPageBlockGoesUnderTheSwitch(t *testing.T) {
	d := newPageDir(t, settingsPage)
	if _, ok := d.run("check"); ok {
		t.Fatal("check finds a block in the original page")
	}
	d.must("apply")
	d.must("check")
	got := d.read()
	i := strings.Index(got, "            }\n        }\n        // sfpulse begin")
	j := strings.Index(got, "        // sfpulse end\n\n        Label { text: \"After\" }")
	if i < 0 || j < i {
		t.Fatalf("the block is not right under the start switch:\n%s", got)
	}
	for _, want := range []string{
		`source: "file:///usr/share/sfpulse/qml/BackgroundUse.qml"`,
		"return appPage.packageName", // the page's own id, found in the file
	} {
		if !strings.Contains(got, want) {
			t.Errorf("block lacks %q:\n%s", want, got)
		}
	}
	if d := duplicateQMLProperties(got); len(d) != 0 {
		t.Errorf("%v", d)
	}
}

func TestSettingsPageApplyTwiceChangesNothing(t *testing.T) {
	d := newPageDir(t, settingsPage)
	d.must("apply")
	first := d.read()
	d.must("apply")
	if d.read() != first {
		t.Fatal("the second run changed the page")
	}
}

func TestSettingsPageRestoreIsExact(t *testing.T) {
	for name, content := range map[string]string{
		"plain":           settingsPage,
		"no last newline": strings.TrimSuffix(settingsPage, "\n"),
		"odd white space": strings.Replace(settingsPage, "Label {", "Label { \t", 1) + "\n\n",
	} {
		d := newPageDir(t, content)
		old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
		if err := os.Chtimes(d.page, old, old); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d.page, 0640); err != nil {
			t.Fatal(err)
		}
		before, _ := os.Stat(d.page)
		d.must("apply")
		if d.read() == content {
			t.Fatalf("%s: nothing was inserted", name)
		}
		d.must("restore")
		if d.read() != content {
			t.Errorf("%s: the original did not come back", name)
		}
		after, _ := os.Stat(d.page)
		if after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
			t.Errorf("%s: mode or time changed: %v %v", name, after.Mode(), after.ModTime())
		}
		d.must("restore") // nothing to do any more
		left, _ := filepath.Glob(filepath.Join(filepath.Dir(d.page), "*"))
		if len(left) != 1 {
			t.Errorf("%s: files left behind: %v", name, left)
		}
	}
}

// An OS update puts a new original in place while the block was in the old one.
func TestSettingsPageUpdatedOriginal(t *testing.T) {
	d := newPageDir(t, settingsPage)
	d.must("apply")
	updated := strings.Replace(settingsPage, "Label { text: \"After\" }", "Label { text: \"New\" }", 1)
	d.write(d.page, updated)
	d.must("restore")
	if d.read() != updated {
		t.Fatal("restore changed a page that has no block")
	}
	d.must("apply")
	d.must("check")
	d.must("restore")
	if d.read() != updated {
		t.Fatal("the updated original did not come back")
	}
}

// A newer Pulse with another block replaces the old one.
func TestSettingsPageReplacesOldBlock(t *testing.T) {
	d := newPageDir(t, settingsPage)
	d.must("apply")
	good := d.read()
	d.write(d.page, strings.Replace(good, "BackgroundUse.qml", "Older.qml", 1))
	d.must("apply")
	if d.read() != good {
		t.Fatalf("old block not replaced:\n%s", d.read())
	}
}

func TestSettingsPageUnknownLayoutIsLeftAlone(t *testing.T) {
	sw := "        TextSwitch {\n            onClicked: bus.typedCall(\"setAppStartOnBootup\", [])\n        }\n"
	for name, content := range map[string]string{
		"no switch":      strings.Replace(settingsPage, "setAppStartOnBootup", "other", 1),
		"two switches":   strings.Replace(settingsPage, "        Label {", sw+"        Label {", 1),
		"no packageName": strings.Replace(settingsPage, "string packageName", "string pkg", 1),
		"no page id":     strings.Replace(settingsPage, "    id: appPage\n", "", 1),
		"in a row":       strings.Replace(settingsPage, "    Column {", "    Row {", 1),
		"other control":  strings.Replace(settingsPage, "TextSwitch {", "IconSwitch {", -1),
		"windows lines":  strings.Replace(settingsPage, "\n", "\r\n", -1),
		"cut off":        settingsPage[:strings.Index(settingsPage, "        Label {")-12],
		"damaged block":  strings.Replace(settingsPage, "        Label {", "        // sfpulse begin: Background use (taken out when Pulse is removed)\n        Label {", 1),
	} {
		d := newPageDir(t, content)
		if out, ok := d.run("apply"); ok {
			t.Errorf("%s: apply reports success: %s", name, out)
		}
		if d.read() != content {
			t.Errorf("%s: the page was changed", name)
		}
	}
}

func TestSettingsPageAmbiguousOrLinkedIsLeftAlone(t *testing.T) {
	d := newPageDir(t, settingsPage)
	d.write(filepath.Join(d.root, "Second.qml"), settingsPage)
	if _, ok := d.run("apply"); ok || d.read() != settingsPage {
		t.Error("changed a page although two fit")
	}
	d = newPageDir(t, "Item {}\n")
	target := filepath.Join(t.TempDir(), "real.qml")
	d.write(target, settingsPage)
	if err := os.Symlink(target, filepath.Join(d.root, "Link.qml")); err != nil {
		t.Skip(err)
	}
	if _, ok := d.run("apply"); ok {
		t.Error("followed a link")
	}
}
