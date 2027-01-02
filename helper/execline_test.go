package main

import (
	"reflect"
	"testing"
)

func TestSplitExec(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		{`/usr/bin/harbour-demo %U`, []string{"/usr/bin/harbour-demo"}},
		{`"/opt/My App/bin/my-app" --file=%f "a \"b\" \\$c"`, []string{"/opt/My App/bin/my-app", "--file=", `a "b" $c`}},
		{`sh -c 'exec /usr/bin/harbour-demo'`, []string{"sh", "-c", "exec /usr/bin/harbour-demo"}},
		{`demo 100%% %i %c %k`, []string{"demo", "100%"}},
		{`demo "not closed`, []string{"demo", "not closed"}},
		{`  `, nil},
	}
	for _, c := range cases {
		if got := splitExec(c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q, want %q", c.line, got, c.want)
		}
	}
}

func TestProgramOfExec(t *testing.T) {
	cases := []struct{ line, want string }{
		{`/usr/bin/invoker --type=silica-qt5 -s -n -d 5 /usr/bin/csd`, "csd"},
		{`sailfish-qml sfpulse`, "sailfish-qml:sfpulse"},
		{`sailfish-qml`, ""},
		{`/usr/bin/sailjail -p jolla-notes.desktop /usr/bin/jolla-notes`, "jolla-notes"},
		{`/usr/bin/sailjail -p  sailfish-weather.desktop /usr/bin/sailfish-weather`, "sailfish-weather"},
		{`/usr/bin/sailjail -- /usr/bin/jolla-messages`, "jolla-messages"},
		{`/usr/bin/invoker --type=browser,silica-qt5 -A -- /usr/bin/sailfish-browser %U`, "sailfish-browser"},
		{`/usr/bin/invoker --type=silica-qt5 --desktop-file=sailfish-share.desktop -s -n -d 5 /usr/libexec/sailfish-share`, "sailfish-share"},
		{`/usr/bin/invoker --type=generic --id demo -s sailfish-qml harbour-demo`, "sailfish-qml:harbour-demo"},
		{`invoker --type=silica-qt5 /usr/bin/store-client show`, "store-client"},
		{`env LANG=C /usr/bin/harbour-demo`, "harbour-demo"},
		{`"/home/user/.local/bin/demo" --handle-uri %u`, "demo"},
		{`"/opt/My App/bin/my-app" %f`, "my-app"},
		// an interpreter or a launcher of anything is nobody's program
		{`python3`, ""},
		{`/usr/bin/python3.11 -I /usr/share/harbour-demo/main.py --x`, "script:/usr/share/harbour-demo/main.py"},
		{`python3 -m demo`, ""},
		{`python3 main.py`, ""},
		{`sh -c "exec /usr/bin/harbour-demo --x"`, "harbour-demo"},
		{`sh -c "cd /opt/demo && ./run"`, ""},
		{`bash`, ""},
		{`env`, ""},
		{`/usr/bin/flatpak run --branch=stable org.example.App`, "flatpak:org.example.App"},
		{`flatpak`, ""},
		{`xdg-open https://example.org`, ""},
		{``, ""},
	}
	for _, c := range cases {
		if got := programOf(splitExec(c.line)).key; got != c.want {
			t.Errorf("%s: %q, want %q", c.line, got, c.want)
		}
	}
}
