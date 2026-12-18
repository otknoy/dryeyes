package flash

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestReadFolderFollowsSymlinks(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "photos")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(target, "photo.png"), nil, 0644); err != nil {
		t.Fatal(err)
	}

	for _, link := range []struct{ target, name string }{
		{target, "album.png"},
		{filepath.Join("photos", "photo.png"), "copy.png"},
		{"missing", "broken.png"},
	} {
		if err := os.Symlink(link.target, filepath.Join(root, link.name)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("cannot create symlink: %v", err)
			}

			t.Fatal(err)
		}
	}

	f := readFolder(root)
	want := []entry{{"album.png", true}, {"photos", true}, {"copy.png", false}}
	if f.err != nil || !slices.Equal(f.entries, want) {
		t.Fatalf("readFolder: entries = %v, err = %v, want %v", f.entries, f.err, want)
	}

	album := readFolder(filepath.Join(root, "album.png"))
	if album.err != nil || !slices.Equal(album.entries, []entry{{name: "photo.png"}}) {
		t.Fatalf("open directory symlink: entries = %v, err = %v", album.entries, album.err)
	}
}

func TestToggleHidden(t *testing.T) {
	v := viewer{
		folder: folder{
			entries: []entry{
				{".folder", true},
				{".hidden.png", false},
				{"visible.png", false},
			},
		},
		index: 0,
	}

	v.visibleEntries, v.images = v.folder.visibleEntries(v.showHidden)
	if len(v.visibleEntries) != 1 || !slices.Equal(v.images, []string{"visible.png"}) {
		t.Fatalf("default entries = %v, images = %v", v.visibleEntries, v.images)
	}

	v.toggleHidden()
	if len(v.visibleEntries) != 3 || !slices.Equal(v.images, []string{".hidden.png", "visible.png"}) ||
		v.row != 2 || v.index != 1 {
		t.Fatalf("shown entries = %v, images = %v, row = %d, index = %d", v.visibleEntries, v.images, v.row, v.index)
	}

	v.selectImage(0)
	v.visible = ".hidden.png"
	v.toggleHidden()
	if len(v.visibleEntries) != 1 || !slices.Equal(v.images, []string{"visible.png"}) ||
		v.row != 0 || v.index != 0 || v.visible != "" {
		t.Fatalf("hidden entries = %v, images = %v, row = %d, index = %d, visible = %q",
			v.visibleEntries, v.images, v.row, v.index, v.visible)
	}
}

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
			v := viewer{images: []string{"a", "b", "c"}, index: 1, presented: 1}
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
	v := viewer{images: images, index: 0, presented: 0}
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
