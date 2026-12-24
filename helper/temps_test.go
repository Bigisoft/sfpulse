package main

import (
	"path/filepath"
	"testing"
)

func TestUnreadableZonesAreLeftOut(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "thermal_zone0", "type"), "battery\n")
	writeFile(t, filepath.Join(root, "thermal_zone0", "temp"), "31500\n")
	writeFile(t, filepath.Join(root, "thermal_zone1", "type"), "vtskin-max\n") // no temp: "No data available"
	writeFile(t, filepath.Join(root, "thermal_zone2", "type"), "ap_ntc\n")
	writeFile(t, filepath.Join(root, "thermal_zone2", "temp"), "0\n")
	r := temperaturesFrom(filepath.Join(root, "thermal_zone*"))
	if len(r.Items) != 1 || r.Items[0].ID != "battery" || r.Items[0].TempC != 31.5 {
		t.Fatalf("items: %+v", r.Items)
	}
}
