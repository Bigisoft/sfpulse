package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// QML refuses to load a file in which one object sets the same property
// twice ("Property value set multiple times"), and the app then shows
// "Could not load page". There is no Qt in CI, so this scans the pages:
// for every block opened by a QML object type, property names set directly
// in it must be unique. JavaScript blocks are skipped.
var (
	qmlObjectOpen = regexp.MustCompile(`^\s*(?:[A-Za-z_][\w.]*\s*:\s*)?[A-Z][\w.]*\s*\{`)
	qmlProperty   = regexp.MustCompile(`^\s*([a-z][\w.]*)\s*:`)
)

type qmlBlock struct {
	object bool
	props  map[string]int
}

func duplicateQMLProperties(src string) []string {
	var out []string
	stack := []qmlBlock{}
	for n, line := range strings.Split(src, "\n") {
		code := line
		if i := strings.Index(code, "//"); i >= 0 {
			code = code[:i]
		}
		trimmed := strings.TrimSpace(code)
		if len(stack) > 0 && stack[len(stack)-1].object && !qmlObjectOpen.MatchString(code) {
			if m := qmlProperty.FindStringSubmatch(code); m != nil && !strings.HasPrefix(trimmed, "property ") {
				top := stack[len(stack)-1]
				if first, ok := top.props[m[1]]; ok {
					out = append(out, m[1]+" set on lines "+itoa(first)+" and "+itoa(n+1))
				} else {
					top.props[m[1]] = n + 1
				}
			}
		}
		opens := strings.Count(code, "{")
		closes := strings.Count(code, "}")
		isObject := qmlObjectOpen.MatchString(code)
		for i := 0; i < opens; i++ {
			stack = append(stack, qmlBlock{object: isObject && i == 0, props: map[string]int{}})
		}
		for i := 0; i < closes && len(stack) > 0; i++ {
			stack = stack[:len(stack)-1]
		}
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestDuplicateQMLPropertiesFound(t *testing.T) {
	src := "Item {\n    Label {\n        width: 1\n        text: \"a\"\n        width: 2\n    }\n}\n"
	if got := duplicateQMLProperties(src); len(got) != 1 || !strings.HasPrefix(got[0], "width") {
		t.Fatalf("a property set twice is found: %v", got)
	}
	ok := "Item {\n    width: 1\n    Label { width: 2 }\n    onClicked: {\n        var o = { width: 3 }\n        width = 4\n    }\n}\n"
	if got := duplicateQMLProperties(ok); len(got) != 0 {
		t.Fatalf("nested objects and JavaScript are not duplicates: %v", got)
	}
}

func TestQMLPagesSetEachPropertyOnce(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "app", "qml", "*.qml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no QML files found: %v", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range duplicateQMLProperties(string(b)) {
			t.Errorf("%s: %s", filepath.Base(f), d)
		}
	}
}

// BackgroundUse.qml also runs inside the system Settings app, where nothing of
// Pulse's own window exists.
func TestBackgroundUseStandsAlone(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "app", "qml", "BackgroundUse.qml"))
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`\bapp\.\w+|\bpageStack\b`).FindString(string(b)); m != "" {
		t.Errorf("uses %q of Pulse's own window", m)
	}
}
