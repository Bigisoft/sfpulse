package main

import "testing"

func TestWearChangedNeedsTwoDays(t *testing.T) {
	if wearChanged([]healthDay{{Day: "2026-12-22", FullMah: 3700}}, 3760) {
		t.Fatal("one day is no curve")
	}
	if wearChanged(nil, 3760) {
		t.Fatal("no days is no curve")
	}
}

func TestWearChangedFlatFactoryFigure(t *testing.T) {
	h := []healthDay{{Day: "2026-12-22", FullMah: 3760}, {Day: "2026-12-23", FullMah: 3760}}
	if wearChanged(h, 3760) {
		t.Fatal("the design capacity every day draws nothing but the top line")
	}
}

func TestWearChangedLearnedCapacity(t *testing.T) {
	h := []healthDay{{Day: "2026-12-22", FullMah: 3760}, {Day: "2026-12-23", FullMah: 3712}}
	if !wearChanged(h, 3760) {
		t.Fatal("a day below the design capacity is a curve")
	}
	flatBelow := []healthDay{{Day: "2026-12-22", FullMah: 3650}, {Day: "2026-12-23", FullMah: 3650}}
	if !wearChanged(flatBelow, 3760) {
		t.Fatal("a flat line below the original still shows the wear")
	}
}
