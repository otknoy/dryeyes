package main

import "testing"

func TestPrefetchLimits(t *testing.T) {
	tests := []struct {
		name                  string
		ahead, behind, slots  int
		wantAhead, wantBehind int
	}{
		{name: "both directions capped", ahead: 400, behind: 400, slots: 800, wantAhead: 256, wantBehind: 256},
		{name: "odd budget favors direction", ahead: 400, behind: 400, slots: 11, wantAhead: 6, wantBehind: 5},
		{name: "near start", ahead: 400, behind: 1, slots: 11, wantAhead: 10, wantBehind: 1},
		{name: "near end", ahead: 1, behind: 400, slots: 11, wantAhead: 1, wantBehind: 10},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ahead, behind := prefetchLimits(tc.ahead, tc.behind, tc.slots)
			if ahead != tc.wantAhead || behind != tc.wantBehind {
				t.Fatalf("limits = (%d, %d), want (%d, %d)", ahead, behind, tc.wantAhead, tc.wantBehind)
			}
		})
	}
}
