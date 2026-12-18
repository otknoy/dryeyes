package flash

import (
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestJPEGPreviewKeepsScaledDecode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "photo.jpg")
	original := image.Pt(120, 80)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	err = jpeg.Encode(file, image.NewRGBA(image.Rectangle{Max: original}), nil)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("writing JPEG: encode = %v, close = %v", err, closeErr)
	}

	for _, tc := range []struct {
		viewport, want image.Point
	}{
		{image.Pt(30, 18), image.Pt(30, 20)},
		{image.Point{}, original},
	} {
		img := loadImage(path, tc.viewport)
		if img.err != nil {
			t.Fatal(img.err)
		}

		if got := img.img.Bounds().Size(); got != tc.want || img.original != original {
			t.Fatalf("viewport %v: decoded = %v, original = %v, want %v and %v",
				tc.viewport, got, img.original, tc.want, original)
		}
	}
}
