package main

import "testing"

func TestOverlappingNavigationKeys(t *testing.T) {
	cases := []struct {
		name                         string
		previous, next               int
		previousPressed, nextPressed bool
		wantIndex                    int
	}{
		{name: "next tap before previous release", previous: 25, next: 1, wantIndex: 2},
		{name: "previous tap before next release", previous: 1, next: 25, wantIndex: 0},
		{name: "simultaneous taps", previous: 1, next: 1, wantIndex: 1},
		{name: "simultaneous repeats", previous: 25, next: 25, wantIndex: 1},
		{name: "next press and release in the same update", nextPressed: true, wantIndex: 2},
		{name: "previous press and release in the same update", previousPressed: true, wantIndex: 0},
		{name: "quick next tap overrides previous hold", previous: 25, nextPressed: true, wantIndex: 2},
		{name: "single previous hold repeats", previous: 25, wantIndex: 0},
		{name: "single next hold waits", next: 24, wantIndex: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := viewer{folder: folder{images: []string{"a", "b", "c"}}, index: 1, presented: 1}
			direction, heldTicks := navigationInput(tc.previous, tc.next, tc.previousPressed, tc.nextPressed)
			v.stepImage(direction, heldTicks)
			if v.index != tc.wantIndex {
				t.Fatalf("selected index = %d, want %d", v.index, tc.wantIndex)
			}
		})
	}
}

func TestRapidTapsWaitForEachDraw(t *testing.T) {
	images := make([]string, 12)
	v := viewer{folder: folder{images: images}, index: 0, presented: 0}
	for range 11 {
		v.stepImage(1, 1)
	}
	if v.index != 1 {
		t.Fatalf("selected index before drawing = %d, want 1", v.index)
	}

	for want := 2; want < len(images); want++ {
		v.stepImage(1, 25)
		if v.index != want-1 {
			t.Fatalf("advanced before drawing index %d", want-1)
		}
		v.presented = v.index
		v.stepImage(0, 0)
		if v.index != want {
			t.Fatalf("selected index = %d, want %d", v.index, want)
		}
	}

	v.presented = v.index
	v.stepImage(0, 0)
	if len(v.pendingImages) != 0 || v.index != 11 {
		t.Fatalf("finished at index %d with %d pending taps", v.index, len(v.pendingImages))
	}
}
