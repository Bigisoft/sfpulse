package main

import (
	"reflect"
	"testing"
)

// Stop all takes each stoppable Android app once, but leaves microG's
// companion running: apps check purchases and licences through it.
func TestStopAllPackages(t *testing.T) {
	groups := []string{"a:com.facebook.katana", "a:com.android.vending", "s:jolla-camera",
		"a:com.facebook.katana", "a:org.sfbridge", "sys:android", "a:com.instagram.android"}
	stoppable := func(g string) bool { return g != "a:org.sfbridge" }
	got := stopAllPackages(groups, stoppable)
	want := []string{"com.facebook.katana", "com.instagram.android"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}
