package main

// Temperatures: every thermal sensor that reports a value, under a name a
// non-technical user understands. Sensors of the same part (for example the
// eight performance-core sensors) are merged into one row showing the
// hottest of them. Zones that read 0 or nothing (idle chargers, cameras
// that are off, the phone-surface estimate this phone does not provide) are
// left out, so a row only appears with a real reading.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type tempRule struct {
	re          *regexp.Regexp
	id, name    string
	desc, group string
	warm, hot   float64
}

var tempRules = []tempRule{
	{regexp.MustCompile(`^battery$`), "battery", "Battery", "The battery itself. Above 45 °C charging slows down to protect it.", "battery", 40, 45},
	{regexp.MustCompile(`^mtk-master-charger$`), "charger", "Charging chip", "Controls how the battery is charged.", "battery", 55, 70},
	{regexp.MustCompile(`^primary_dvchg$|^mtk-mst-.*div-chg$|^mtk-slv-.*div-chg$|^mtk-slave-charger$`), "fastcharge", "Fast charging chips", "Do the heavy lifting during fast charging; warm while charging.", "battery", 55, 70},
	{regexp.MustCompile(`^soc_max$`), "chip", "Main chip, hottest spot", "The hottest point of the main chip that runs everything.", "chip", 70, 90},
	{regexp.MustCompile(`^cpu-big-core`), "bigcores", "Processor, fast cores", "The powerful cores, used for heavy work like games and loading pages.", "chip", 70, 90},
	{regexp.MustCompile(`^cpu-little-core`), "littlecores", "Processor, power-saving cores", "The efficient cores that handle light, everyday work.", "chip", 70, 90},
	{regexp.MustCompile(`^cpu-dsu`), "dsu", "Processor, shared cache", "Fast memory the processor cores share.", "chip", 70, 90},
	{regexp.MustCompile(`^gpu$`), "gpu", "Graphics processor", "Draws the screen, games and videos.", "chip", 70, 90},
	{regexp.MustCompile(`^soc-top`), "soctop", "Main chip, upper side", "Sensors on the top half of the main chip.", "chip", 70, 90},
	{regexp.MustCompile(`^soc-bot`), "socbot", "Main chip, lower side", "Sensors on the bottom half of the main chip.", "chip", 70, 90},
	{regexp.MustCompile(`^ltepa_ntc$`), "lte", "4G signal amplifier", "Boosts the mobile signal; warms up with weak signal or heavy data use.", "radio", 55, 70},
	{regexp.MustCompile(`^nrpa_ntc$`), "nr", "5G signal amplifier", "Boosts the 5G signal; warms up with weak signal or heavy data use.", "radio", 55, 70},
	{regexp.MustCompile(`^consys$`), "connectivity", "Wi-Fi, Bluetooth and GPS chip", "Handles Wi-Fi, Bluetooth and location.", "radio", 60, 75},
	{regexp.MustCompile(`^vtskin-max$`), "skin", "Phone surface", "Estimated temperature of the outside of the phone, what you feel in your hand.", "body", 40, 45},
	{regexp.MustCompile(`^ap_ntc$`), "board", "Main circuit board", "The board inside the phone, next to the main chip.", "body", 50, 65},
	{regexp.MustCompile(`^camera-main$`), "cammain", "Main camera", "The main rear camera, while it is in use.", "body", 55, 70},
	{regexp.MustCompile(`^camera-main-two$`), "cammain2", "Second rear camera", "The second rear camera, while it is in use.", "body", 55, 70},
	{regexp.MustCompile(`^camera-sub$`), "camsub", "Front camera", "The selfie camera, while it is in use.", "body", 55, 70},
	{regexp.MustCompile(`^pmic`), "pmic", "Power supply chips", "Feed power to every part of the phone.", "body", 60, 80},
}

var tempGroups = []struct{ id, name string }{
	{"body", "Phone"},
	{"battery", "Battery and charging"},
	{"chip", "Processor and graphics"},
	{"radio", "Wireless"},
}

type tempItem struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Desc    string  `json:"desc"`
	Group   string  `json:"group"`
	TempC   float64 `json:"tempC"`
	Level   string  `json:"level"` // normal, warm, hot
	Sensors int     `json:"sensors"`
	order   int
}

type tempsJSON struct {
	OK      bool       `json:"ok"`
	Hottest tempItem   `json:"hottest"`
	Groups  []string   `json:"groups"`     // group ids in display order
	Names   []string   `json:"groupNames"` // matching display names
	Items   []tempItem `json:"items"`
}

func temperaturesReply() tempsJSON {
	return temperaturesFrom("/sys/class/thermal/thermal_zone*")
}

// temperaturesFrom reads the zones matching a glob. A zone that cannot be
// read (the phone-surface and camera zones answer "No data available" on the
// Jolla Phone 2026) or reads 0 gets no row.
func temperaturesFrom(glob string) tempsJSON {
	zones, _ := filepath.Glob(glob)
	byID := map[string]*tempItem{}
	for _, z := range zones {
		typ := readTrim(z + "/type")
		b, err := os.ReadFile(z + "/temp")
		if err != nil {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || v <= 0 {
			continue
		}
		c := float64(v) / 1000
		if c < 1 || c > 150 {
			continue
		}
		for i, r := range tempRules {
			if !r.re.MatchString(typ) {
				continue
			}
			it := byID[r.id]
			if it == nil {
				it = &tempItem{ID: r.id, Name: r.name, Desc: r.desc, Group: r.group, order: i}
				byID[r.id] = it
			}
			it.Sensors++
			if c > it.TempC {
				it.TempC = c
			}
			lvl := "normal"
			if it.TempC >= r.hot {
				lvl = "hot"
			} else if it.TempC >= r.warm {
				lvl = "warm"
			}
			it.Level = lvl
			break
		}
	}
	r := tempsJSON{OK: len(byID) > 0, Items: []tempItem{}}
	for _, g := range tempGroups {
		r.Groups = append(r.Groups, g.id)
		r.Names = append(r.Names, g.name)
	}
	gi := map[string]int{}
	for i, g := range tempGroups {
		gi[g.id] = i
	}
	for _, it := range byID {
		it.TempC = round1(it.TempC)
		r.Items = append(r.Items, *it)
	}
	sort.Slice(r.Items, func(i, j int) bool {
		a, b := r.Items[i], r.Items[j]
		if gi[a.Group] != gi[b.Group] {
			return gi[a.Group] < gi[b.Group]
		}
		return a.order < b.order
	})
	// While everything is normal the headline is simply the warmest part.
	// Once any part is warm or hot it is the part closest to its own limit
	// instead, so a 43 °C battery (hot at 45) outranks a 50 °C processor
	// (hot at 90).
	alarm := false
	for _, it := range r.Items {
		alarm = alarm || it.Level != "normal"
	}
	best := -1e9
	for i, it := range r.Items {
		s := it.TempC
		if alarm {
			if it.Level == "normal" {
				continue
			}
			s = it.TempC / tempRules[it.order].hot
		}
		if s > best {
			best, r.Hottest = s, r.Items[i]
		}
	}
	return r
}
