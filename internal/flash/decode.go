package flash

import (
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"time"

	"github.com/gen2brain/jpegn"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

type decoded struct {
	path                    string
	img                     *image.RGBA
	original                image.Point
	orientation             int
	decodeTime, prepareTime time.Duration
	err                     error
}

func (d decoded) bytes() int {
	if d.img == nil {
		return 0
	}
	return len(d.img.Pix)
}

func previewSize(original, viewport image.Point) image.Point {
	scale := min(1, float64(viewport.X)/float64(original.X), float64(viewport.Y)/float64(original.Y))
	return image.Pt(max(1, int(math.Round(float64(original.X)*scale))), max(1, int(math.Round(float64(original.Y)*scale))))
}

func loadImage(path string, viewport image.Point) (out decoded) {
	out.path = path
	info, err := os.Stat(path)
	if err != nil {
		out.err = err
		return
	}
	if !info.Mode().IsRegular() {
		out.err = fmt.Errorf("expected a regular file")
		return
	}
	file, err := os.Open(path)
	if err != nil {
		out.err = err
		return
	}
	defer func() { _ = file.Close() }()
	cfg, format, err := image.DecodeConfig(file)
	if err != nil {
		out.err = err
		return
	}
	// Leave space for the decoder and an 8-bit RGBA upload.
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 ||
		int64(cfg.Width)*int64(cfg.Height) > 32<<20 {
		out.err = fmt.Errorf("image dimensions exceed the prototype limit")
		return
	}
	if _, out.err = file.Seek(0, io.SeekStart); out.err != nil {
		return
	}
	out.original = image.Pt(cfg.Width, cfg.Height)
	if format == "jpeg" {
		exif, err := jpegn.DecodeExif(io.NewSectionReader(file, 0, info.Size()))
		if err == nil && exif.Orientation >= 2 && exif.Orientation <= 8 {
			out.orientation = exif.Orientation
		}
	}
	size := out.original
	if viewport != (image.Point{}) {
		size = previewSize(out.original, orientedSize(viewport, out.orientation))
	}

	start := time.Now()
	var source image.Image
	if format == "jpeg" {
		source, err = decodeJPEG(file, out.original, size)
	} else {
		source, _, err = image.Decode(file)
	}
	out.decodeTime = time.Since(start)
	if err != nil {
		out.err = err
		return
	}

	start = time.Now()
	rect := image.Rectangle{Max: size}
	if format == "jpeg" && viewport != (image.Point{}) {
		// Let the GPU handle the final resize when the scaled JPEG already
		// fits within the pixel budget of the standard preview.
		budget := previewSize(out.original, orientedSize(image.Pt(max(1920, viewport.X), max(1080, viewport.Y)), out.orientation))
		scaled := source.Bounds().Size()
		if scaled.X <= budget.X && scaled.Y <= budget.Y {
			rect.Max = scaled
			size = scaled
		}
	}
	if rgba, ok := source.(*image.RGBA); ok && rgba.Bounds() == rect && rgba.Stride == size.X*4 {
		out.img = rgba
	} else {
		out.img = image.NewRGBA(rect)
		if size == source.Bounds().Size() {
			draw.Draw(out.img, rect, source, source.Bounds().Min, draw.Src)
		} else {
			xdraw.ApproxBiLinear.Scale(out.img, rect, source, source.Bounds(), draw.Src, nil)
		}
	}
	out.prepareTime = time.Since(start)
	return
}

func decodeJPEG(file io.ReadSeeker, original, target image.Point) (image.Image, error) {
	denom := 1
	for _, candidate := range []int{8, 4, 2} {
		if (original.X+candidate-1)/candidate >= target.X && (original.Y+candidate-1)/candidate >= target.Y {
			denom = candidate
			break
		}
	}
	source, err := jpegn.Decode(file, &jpegn.Options{ScaleDenom: denom, ToRGBA: true})
	if err == nil && source.Bounds().Dx() >= target.X && source.Bounds().Dy() >= target.Y {
		return source, nil
	}
	// Keep the standard decoder available for files the fast decoder rejects.
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return jpeg.Decode(file)
}

func orientedSize(size image.Point, orientation int) image.Point {
	if orientation >= 5 && orientation <= 8 {
		return image.Pt(size.Y, size.X)
	}
	return size
}

// exifTransform maps normalized source coordinates into normalized display coordinates.
