package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

type fakeOldBlue struct {
	objs  oldObjects
	err   error
	fail  string
	calls []string
}

func (f *fakeOldBlue) objects() (oldObjects, error) { return f.objs, f.err }
func (f *fakeOldBlue) call(p dbus.ObjectPath, method string, args ...interface{}) error {
	s := string(p) + method[strings.LastIndex(method, "."):]
	for _, a := range args {
		s += " " + string(a.(dbus.ObjectPath))
	}
	f.calls = append(f.calls, s)
	if f.fail != "" && strings.HasSuffix(method, f.fail) {
		return errors.New("no")
	}
	return nil
}

func TestOldLinkIsRead(t *testing.T) {
	for in, want := range map[string]string{
		`{"visit":{"addr":"x","path":"/org/bluez/hci0/dev_side"},"devices":{}}`: "/org/bluez/hci0/dev_side",
		`{"visit":{"path":"/org/bluez/hci0"}}`:                                  "",
		`{"visit":{"path":"/other/dev_side"}}`:                                  "",
		`{"visit":null}`:                                                        "",
		`{"devices":{}}`:                                                        "",
		`broken`:                                                                "",
	} {
		file := filepath.Join(t.TempDir(), "b.json")
		if err := os.WriteFile(file, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := oldLink(file); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
	if oldLink(filepath.Join(t.TempDir(), "none")) != "" {
		t.Error("no file")
	}
}

func TestOldLinkIsEnded(t *testing.T) {
	side := "/org/bluez/hci0/dev_side"
	at := func(powered bool, p string, props map[string]dbus.Variant) oldObjects {
		o := oldObjects{"/org/bluez/hci1": {"org.bluez.Adapter1": {"Powered": dbus.MakeVariant(powered)}}}
		if p != "" {
			o[dbus.ObjectPath(p)] = map[string]map[string]dbus.Variant{bluezDevice: props}
		}
		return o
	}
	ended := "/org/bluez/hci1/dev_side.Disconnect, /org/bluez/hci1.RemoveDevice /org/bluez/hci1/dev_side"
	for what, c := range map[string]struct {
		f     fakeOldBlue
		done  bool
		calls string
	}{
		"there, other adapter": {fakeOldBlue{objs: at(true, "/org/bluez/hci1/dev_side", nil)}, true, ended},
		"not connected":        {fakeOldBlue{objs: at(true, "/org/bluez/hci1/dev_side", nil), fail: "Disconnect"}, true, ended},
		"not removed":          {fakeOldBlue{objs: at(true, "/org/bluez/hci1/dev_side", nil), fail: "RemoveDevice"}, false, ended},
		"paired by the user": {fakeOldBlue{objs: at(true, "/org/bluez/hci1/dev_side",
			map[string]dbus.Variant{"Paired": dbus.MakeVariant(true)})}, true, ""},
		"gone":                {fakeOldBlue{objs: at(true, "/org/bluez/hci1/dev_else", nil)}, true, ""},
		"Bluetooth is off":    {fakeOldBlue{objs: at(false, "", nil)}, false, ""},
		"BlueZ does not run":  {fakeOldBlue{err: errors.New("no")}, false, ""},
		"BlueZ just starting": {fakeOldBlue{objs: oldObjects{}}, false, ""},
	} {
		if done := endOldLink(&c.f, side); done != c.done || strings.Join(c.f.calls, ", ") != c.calls {
			t.Errorf("%s: %v %v", what, done, c.f.calls)
		}
	}
}
