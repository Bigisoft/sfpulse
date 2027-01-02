package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The day since which apps are told apart is set anew when it cannot be right:
// the clock was ahead, or had not been set yet.
func TestDrainSinceThatCannotBe(t *testing.T) {
	now := time.Date(2027, 3, 5, 12, 0, 0, 0, time.Local)
	busy := []drainDay{}
	for i := 10; i > 0; i-- {
		busy = append(busy, drainDay{Day: now.AddDate(0, 0, -i).Format("2006-01-02"), Max: 0.01, Sum: 0.01, Runs: 1})
	}
	for _, c := range []struct {
		name, stored string
		now          time.Time
		want         string
		limit        float64
	}{
		{"none yet", "", now, "2027-03-05", appStart},
		{"from the start of time", "1970-01-01", now, "2027-03-05", appStart},
		{"before there was such a file", "2026-12-31", now, "2027-03-05", appStart},
		{"no day", "soon", now, "2027-03-05", appStart},
		{"ahead", "2031-01-01", now, "2027-03-05", appStart},
		{"right", "2027-02-01", now, "2027-02-01", appFloor},
		{"the clock is not set", "", time.Date(1970, 1, 2, 12, 0, 0, 0, time.Local), "", appStart},
		{"the clock is not set, known", "2027-02-01", time.Date(1970, 1, 2, 12, 0, 0, 0, time.Local), "2027-02-01", appFloor},
	} {
		dir := t.TempDir()
		file := filepath.Join(dir, "drain-since")
		if c.stored != "" {
			if err := os.WriteFile(file, []byte(c.stored+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		d := newDrainWatch(filepath.Join(dir, "drain.json"))
		d.minute(drainMinute{now: c.now.Unix(), dt: 60})
		if got := readTrim(file); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if got := d.limit("s:x", busy, "2027-03-05"); got != c.limit {
			t.Errorf("%s: limit %v, want %v", c.name, got, c.limit)
		}
	}
}
