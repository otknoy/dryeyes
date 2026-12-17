package main

import (
	"fmt"
	"image"
	"image/color"
	"log"
	"math"
	"path/filepath"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

const statusBarHeight = 30

type texture struct {
	*ebiten.Image
	original    image.Point
	orientation int
}

func (v *viewer) releaseOriginal() {
	if v.full != nil {
		v.full.Deallocate()
		v.full = nil
	}
	v.fullErr = nil
}

func newTexture(img decoded) (*texture, error) {
	bounds := img.img.Bounds()
	limit := ebiten.MaxImageSize()
	if limit > 0 && (bounds.Dx() > limit || bounds.Dy() > limit) {
		return nil, fmt.Errorf("image exceeds GPU texture limit (%d px)", limit)
	}
	gpu := ebiten.NewImageWithOptions(bounds, &ebiten.NewImageOptions{Unmanaged: true})
	gpu.WritePixels(img.img.Pix)
	return &texture{gpu, img.original, img.orientation}, nil
}

func (v *viewer) prepareTexture(path string, speculative bool) *texture {
	if ready := v.textures[path]; ready != nil {
		return ready
	}
	img, ok := v.cache.get(path)
	if !ok || img.err != nil {
		return nil
	}
	if speculative {
		size := img.bytes()
		if v.full != nil {
			b := v.full.Bounds()
			size += b.Dx() * b.Dy() * 4
		}
		for _, texture := range v.textures {
			b := texture.Bounds()
			size += b.Dx() * b.Dy() * 4
		}
		if size > v.textureLimit {
			return nil
		}
	}
	ready, err := newTexture(img)
	if err != nil {
		v.cache.setError(path, err)
		return nil
	}
	v.textures[path] = ready
	if speculative {
		if v.uploadTarget == nil {
			v.uploadTarget = ebiten.NewImage(1, 1)
		}
		// A draw referencing the texture queues Ebitengine's buffered pixel write.
		v.uploadTarget.DrawImage(ready.Image, nil)
	}
	return ready
}

func (v *viewer) needsOriginal() bool {
	size := v.texture.Bounds().Size()
	original := v.texture.original
	if size == original {
		return false
	}
	density := min(float64(size.X)/float64(original.X), float64(size.Y)/float64(original.Y))
	return v.zoom >= 1 || v.scale() > density*1.01
}

func exifTransform(orientation int) ebiten.GeoM {
	var matrix ebiten.GeoM
	switch orientation {
	case 2: // Flip horizontally.
		matrix.Scale(-1, 1)
		matrix.Translate(1, 0)
	case 3: // Rotate 180 degrees.
		matrix.Scale(-1, -1)
		matrix.Translate(1, 1)
	case 4: // Flip vertically.
		matrix.Scale(1, -1)
		matrix.Translate(0, 1)
	case 5: // Transpose.
		matrix.Scale(1, -1)
		matrix.Rotate(math.Pi / 2)
	case 6: // Rotate 90 degrees clockwise.
		matrix.Rotate(math.Pi / 2)
		matrix.Translate(1, 0)
	case 7: // Transpose across the opposite diagonal.
		matrix.Scale(-1, 1)
		matrix.Rotate(math.Pi / 2)
		matrix.Translate(1, 1)
	case 8: // Rotate 90 degrees counterclockwise.
		matrix.Rotate(-math.Pi / 2)
		matrix.Translate(0, 1)
	}
	return matrix
}

func (v *viewer) contentHeight() int {
	if v.fullscreen {
		return v.height
	}
	return max(1, v.height-statusBarHeight)
}

func (v *viewer) scale() float64 {
	if v.zoom > 0 {
		return v.zoom
	}
	if v.texture == nil {
		return 1
	}
	b := orientedSize(v.texture.original, v.texture.orientation)
	return min(float64(v.width)/float64(b.X), float64(v.contentHeight())/float64(b.Y))
}

func (v *viewer) label(screen *ebiten.Image, value string, x, y int, shade color.Color) {
	opts := &text.DrawOptions{}
	opts.GeoM.Translate(float64(x), float64(y))
	opts.ColorScale.ScaleWithColor(shade)
	text.Draw(screen, value, &text.GoTextFace{Source: v.font, Size: 15}, opts)
}

func (v *viewer) Draw(screen *ebiten.Image) {
	v.uploaded = false
	screen.Fill(color.RGBA{19, 20, 23, 255})
	white := color.RGBA{237, 239, 244, 255}
	status := v.status
	if v.browsing {
		v.label(screen, v.folder.path, 12, 8, white)
		rows := max(1, (v.contentHeight()-34)/24)
		start := max(0, v.row-rows+1)
		for i := start; i < min(start+rows, len(v.visibleEntries)); i++ {
			e := v.visibleEntries[i]
			name := e.name
			if e.dir {
				name += "/"
			}
			if i == v.row {
				name = ">  " + name
			} else {
				name = "    " + name
			}
			v.label(screen, name, 12, 32+(i-start)*24, white)
		}
		if status == "" {
			status = "j/k  Select    h/l  Parent/Child    Enter  Open    a  Hidden    Tab  Viewer"
		}
	} else {
		if v.texture != nil {
			shown := v.texture
			if v.full != nil && v.needsOriginal() {
				shown = v.full
			}
			b := shown.Bounds()
			s := v.scale()
			size := orientedSize(shown.original, shown.orientation)
			w, h := s*float64(size.X), s*float64(size.Y)
			opts := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
			opts.GeoM.Scale(1/float64(b.Dx()), 1/float64(b.Dy()))
			opts.GeoM.Concat(exifTransform(shown.orientation))
			opts.GeoM.Scale(w, h)
			opts.GeoM.Translate((float64(v.width)-w)/2, (float64(v.contentHeight())-h)/2)
			screen.DrawImage(shown.Image, opts)
		}
		if !v.fullscreen && status == "" && v.index >= 0 {
			path := v.images[v.index]
			status = fmt.Sprintf("%d / %d    %s", v.index+1, len(v.images), filepath.Base(path))
			if img, ok := v.cache.get(path); ok && img.err != nil {
				status += "    " + img.err.Error()
			} else if path == v.visible && v.fullErr != nil && v.needsOriginal() {
				status += "    " + v.fullErr.Error()
			}
			status += "    |    Tab  Browse"
		}
	}
	if !v.fullscreen {
		bar := screen.SubImage(image.Rect(0, max(0, v.height-statusBarHeight), v.width, v.height)).(*ebiten.Image)
		bar.Fill(color.RGBA{29, 31, 36, 255})
		y := max(0, v.height-25)
		face := &text.GoTextFace{Source: v.font, Size: 15}
		width, _ := text.Measure(v.usageLabel, face, 0)
		x := max(0, v.width-12-int(math.Ceil(width)))
		statusEnd := max(0, x-16)
		v.label(bar, v.usageLabel, x, y, white)
		statusArea := bar.SubImage(image.Rect(0, bar.Bounds().Min.Y, statusEnd, v.height)).(*ebiten.Image)
		v.label(statusArea, status, 12, y, white)
	}
	if !v.browsing && v.index >= 0 {
		target := v.images[v.index]
		shown := v.visible == target
		preview, _ := v.cache.get(target)
		if shown || preview.err != nil {
			v.presented = v.index
		}
		if shown && !v.sample.start.IsZero() {
			log.Printf("switch cache=%s draw_ms=%.2f image=%q", v.sample.cache,
				float64(time.Since(v.sample.start))/float64(time.Millisecond), filepath.Base(v.visible))
			v.sample = switchSample{}
		}
	}
}

func (v *viewer) Layout(width, height int) (int, int) {
	scale := ebiten.Monitor().DeviceScaleFactor()
	w := max(1, int(math.Round(float64(width)*scale)))
	h := max(1, int(math.Round(float64(height)*scale)))
	if w != v.width || h != v.height {
		v.fullscreen = ebiten.IsFullscreen()
	}
	v.width, v.height = w, h
	return v.width, v.height
}
