package main

import (
	"slices"
	"testing"
)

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

func TestPrefetchCandidates(t *testing.T) {
	images := []string{"a", "b", "c", "d", "e", "f"}
	tests := []struct {
		name             string
		index, direction int
		wantCPU          []int
		wantGPU          []string
	}{
		{"forward", 2, 1, []int{3, 1, 4, 0, 5}, []string{"visible", "d", "b", "e"}},
		{"reverse", 3, -1, []int{2, 4, 1, 5, 0}, []string{"visible", "c", "e", "b"}},
		{"start", 0, -1, []int{1, 2, 3, 4, 5}, []string{"visible", "b"}},
		{"end", 5, 1, []int{4, 3, 2, 1, 0}, []string{"visible", "e"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cpu, gpu := prefetchCandidates(images, tc.index, tc.direction, 5, 2, 1, nil, []string{"visible"})
			if !slices.Equal(cpu, tc.wantCPU) || !slices.Equal(gpu, tc.wantGPU) {
				t.Fatalf("CPU = %v, GPU = %v, want %v and %v", cpu, gpu, tc.wantCPU, tc.wantGPU)
			}
		})
	}
}
