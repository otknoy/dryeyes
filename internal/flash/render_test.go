package flash

import (
	"errors"
	"testing"
)

func TestFrameStateChangesWithVisibleContent(t *testing.T) {
	v := viewer{width: 1100, height: 760, index: -1}
	assertChange := func(label string, change func()) {
		t.Helper()
		before := v.frameState(nil)
		change()
		if v.frameState(nil) == before {
			t.Errorf("%s did not invalidate the rendered frame", label)
		}
	}

	assertChange("usage label", func() { v.usageLabel = "CPU 1%" })
	assertChange("status", func() { v.status = "Opening photos" })
	assertChange("resize", func() { v.height = 720 })
	assertChange("preview", func() { v.texture = &texture{} })
	assertChange("zoom", func() { v.zoom = 1 })
	assertChange("selected image", func() {
		v.status = ""
		v.images, v.index = []string{"photo.jpg"}, 0
	})
	assertChange("preview error", func() {
		v.cache.store(decoded{path: "photo.jpg", err: errors.New("decode failed")}, "photo.jpg")
	})
	assertChange("file browser", func() { v.browsing = true })
	assertChange("file browser row", func() { v.row = 1 })
	assertChange("file browser listing", func() { v.listingVersion++ })
	assertChange("fullscreen", func() { v.fullscreen = true })

	before := v.frameState(nil)
	v.usageLabel = "CPU 2%"
	if v.frameState(nil) != before {
		t.Error("fullscreen frame changed when the hidden usage label changed")
	}
}
