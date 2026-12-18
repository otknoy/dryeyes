package flash

import (
	"errors"
	"image"
	"slices"
	"testing"
)

func TestPreviewCache(t *testing.T) {
	c := previewCache{limit: 12}
	preview := func(path string, width int) decoded {
		return decoded{path: path, img: image.NewRGBA(image.Rect(0, 0, width, 1))}
	}

	c.store(preview("selected", 1), "selected")
	c.store(preview("older", 1), "selected")
	c.store(preview("newer", 1), "selected")
	c.store(preview("next", 1), "selected")
	if _, ok := c.get("older"); ok || c.size != 12 ||
		!slices.Equal(c.order, []string{"selected", "newer", "next"}) {
		t.Fatalf("unexpected eviction: order = %v, size = %d", c.order, c.size)
	}

	c.touch("newer")
	if !slices.Equal(c.order, []string{"selected", "next", "newer"}) {
		t.Fatalf("unexpected recency after touch: %v", c.order)
	}

	c.store(preview("next", 2), "selected")
	if _, ok := c.get("newer"); ok || c.size != 12 ||
		!slices.Equal(c.order, []string{"selected", "next"}) {
		t.Fatalf("unexpected replacement: order = %v, size = %d", c.order, c.size)
	}

	wantErr := errors.New("texture upload failed")
	c.setError("next", wantErr)
	c.store(preview("oversized", 4), "")
	if img, ok := c.get("next"); !ok || img.err != wantErr || c.size != 12 ||
		!slices.Equal(c.order, []string{"selected", "next"}) {
		t.Fatalf("unexpected cache contents: image = %v, order = %v, size = %d", img.err, c.order, c.size)
	}

	c.reset()
	if len(c.items) != 0 || len(c.order) != 0 || c.size != 0 || c.limit != 12 {
		t.Fatalf("unexpected reset state: %+v", c)
	}
}
