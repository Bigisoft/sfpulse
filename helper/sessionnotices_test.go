package main

import (
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"
)

func v(x interface{}) dbus.Variant { return dbus.MakeVariant(x) }

func TestOwnNotices(t *testing.T) {
	entry := func(id uint32, hints map[string]dbus.Variant) []interface{} {
		return []interface{}{"Pulse", id, "icon", "summary", "body", []string{}, hints, int32(-1)}
	}
	var list []listedNotice
	if err := dbus.Store([]interface{}{[][]interface{}{
		entry(1, map[string]dbus.Variant{}),
		entry(2, map[string]dbus.Variant{"x-nemo-owner": v(remindOwner)}),
		entry(3, map[string]dbus.Variant{"x-nemo-owner": v("other")}),
	}}, &list); err != nil {
		t.Fatal(err)
	}
	if got := ownNotices(list, remindOwner); !reflect.DeepEqual(got, []uint32{2}) {
		t.Errorf("%v", got)
	}
	// the shape of the home screen's reply on the phone (its introspection
	// data leaves out the body)
	if got := dbus.SignatureOf(list).String(); got != "a(susssasa{sv}i)" {
		t.Error(got)
	}
}
