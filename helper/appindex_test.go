package main

import "testing"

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
