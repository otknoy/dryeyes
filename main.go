package main

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gen2brain/jpegn"
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/shirou/gopsutil/v4/mem"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font/gofont/goregular"
	_ "golang.org/x/image/webp"
)

const (
	minCacheLimit    = 256 << 20
	maxCacheLimit    = 3 << 30
	minTextureLimit  = 128 << 20
	maxTextureLimit  = 512 << 20
	prefetchDistance = 256
	textureAhead     = 18
	textureBehind    = 6
	statusBarHeight  = 30
	cursorIdleDelay  = 2 * time.Second
)

type entry struct {
	name string
	dir  bool
}

type folder struct {
	path, selected string
	entries        []entry
	err            error
	showViewer     bool
}

func readFolder(path string) folder {
	f := folder{}
	path, f.err = filepath.Abs(path)
	if f.err != nil {
		return f
	}
	info, err := os.Stat(path)
	if err != nil {
		f.err = err
		return f
	}
	if !info.IsDir() {
		f.selected = path
		path = filepath.Dir(path)
	}
	f.path = path
	items, err := os.ReadDir(path)
	if err != nil {
		f.err = err
		return f
	}
	for _, item := range items {
		mode := item.Type()
		if mode&os.ModeSymlink != 0 {
			target, err := os.Stat(filepath.Join(path, item.Name()))
			if err != nil {
				continue
			}
			mode = target.Mode()
		}
		switch {
		case mode.IsDir():
			f.entries = append(f.entries, entry{item.Name(), true})
		case mode.IsRegular() && supported(item.Name()):
			f.entries = append(f.entries, entry{item.Name(), false})
		}
	}
	slices.SortFunc(f.entries, func(a, b entry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)), cmp.Compare(a.name, b.name))
	})
	if f.selected != "" && !slices.Contains(f.entries, entry{name: filepath.Base(f.selected)}) {
		f.err = fmt.Errorf("unsupported image: %s", filepath.Base(f.selected))
	}
	return f
}

func (f folder) visibleEntries(showHidden bool) (entries []entry, images []string) {
	for _, e := range f.entries {
		if !showHidden && strings.HasPrefix(e.name, ".") {
			continue
		}
		entries = append(entries, e)
		if !e.dir {
			images = append(images, filepath.Join(f.path, e.name))
		}
	}
	return entries, images
}

func supported(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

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

type decodeKind int

const (
	selectedPreview decodeKind = iota
	prefetchPreview
	originalImage
)

type decodeJob struct {
	path     string
	folderID uint64
	kind     decodeKind
}

type decodeResult struct {
	job decodeJob
	decoded
}

type texture struct {
	*ebiten.Image
	original    image.Point
	orientation int
}

type switchSample struct {
	start time.Time
	cache string
}

type fullscreenCursor struct {
	position   image.Point
	lastActive time.Time
	hidden     bool
}

func (c *fullscreenCursor) update(fullscreen bool, position image.Point, now time.Time) {
	if !fullscreen {
		c.lastActive = time.Time{}
		c.hidden = false
		return
	}
	if c.lastActive.IsZero() || c.position != position {
		c.position = position
		c.lastActive = now
	}
	c.hidden = now.Sub(c.lastActive) >= cursorIdleDelay
}

type viewer struct {
	folder
	entries       []entry
	images        []string
	showHidden    bool
	folderID      uint64
	attempted     map[string]bool
	scan          <-chan folder
	results       chan decodeResult
	jobs          []decodeJob
	prefetchSlots int
	cache         map[string]decoded
	cacheSize     int
	cacheLimit    int
	textureLimit  int
	order         []string
	index         int
	direction     int
	browsing      bool
	fullscreen    bool
	cursor        fullscreenCursor
	row           int
	width, height int
	zoom          float64
	visible       string
	presented     int
	pendingImages []int
	texture       *texture
	textures      map[string]*texture
	full          *texture
	fullErr       error
	status        string
	font          *text.GoTextFaceSource
	uploadTarget  *ebiten.Image
	uploaded      bool
	perf          bool
	sample        switchSample
	usageSamples  <-chan string
	usageLabel    string
}

func (v *viewer) toggleHidden() {
	var selectedImage string
	if v.index >= 0 {
		selectedImage = v.images[v.index]
	}
	var selectedEntry entry
	if v.row < len(v.entries) {
		selectedEntry = v.entries[v.row]
	}

	v.showHidden = !v.showHidden
	v.entries, v.images = v.folder.visibleEntries(v.showHidden)
	v.row = max(0, slices.Index(v.entries, selectedEntry))
	v.index = slices.Index(v.images, selectedImage)
	v.pendingImages = nil
	v.presented = -1
	v.status = ""
	if !slices.Contains(v.images, v.visible) {
		v.visible = ""
		v.texture = nil
		v.releaseOriginal()
	}
	if v.index < 0 {
		v.zoom = 0
		v.selectImage(0)
	}
	if len(v.images) == 0 {
		v.browsing = true
		v.status = "No supported images in this folder"
	}
}

func (v *viewer) open(path string) {
	done := make(chan folder, 1)
	v.scan = done
	v.status = "Opening " + path
	go func() { done <- readFolder(path) }()
}

func (v *viewer) selectImage(index int) {
	if index < 0 || index >= len(v.images) {
		return
	}
	if v.index != index {
		if index < v.index {
			v.direction = -1
		} else {
			v.direction = 1
		}
		v.zoom = 0
		v.presented = -1
		clear(v.attempted)
		if v.perf {
			path := v.images[index]
			cache := "miss"
			if v.textures[path] != nil || v.visible == path {
				cache = "texture"
			} else if img, ok := v.cache[path]; ok && img.err == nil {
				cache = "decoded"
			}
			v.sample = switchSample{time.Now(), cache}
		}
	}
	v.index = index
	v.status = ""
}

func (v *viewer) touch(path string) {
	if i := slices.Index(v.order, path); i >= 0 {
		v.order = slices.Delete(v.order, i, i+1)
	}
	v.order = append(v.order, path)
}

func (v *viewer) store(img decoded) {
	for len(v.order) >= 1+2*prefetchDistance+16 || v.cacheSize+img.bytes() > v.cacheLimit {
		evict := 0
		if v.index >= 0 && v.order[0] == v.images[v.index] && len(v.order) > 1 {
			evict = 1
		}
		oldest := v.order[evict]
		v.order = slices.Delete(v.order, evict, evict+1)
		v.cacheSize -= v.cache[oldest].bytes()
		delete(v.cache, oldest)
	}
	v.cache[img.path] = img
	v.cacheSize += img.bytes()
	v.touch(img.path)
}

func repeat(ticks int) bool {
	return ticks == 1 || (ticks >= 20 && (ticks-20)%3 == 0)
}

func navigationInput(previous, next int, previousPressed, nextPressed bool) (direction, heldTicks int) {
	// A press and release can both reach Ebitengine in one update. In that
	// case KeyPressDuration returns zero even though the press was delivered.
	if previousPressed {
		previous = 1
	}
	if nextPressed {
		next = 1
	}
	// A shorter hold is a newer press. Equal durations give no ordering.
	switch {
	case previous > 0 && (next == 0 || previous < next):
		return -1, previous
	case next > 0 && (previous == 0 || next < previous):
		return 1, next
	default:
		return 0, 0
	}
}

func (v *viewer) stepImage(direction, heldTicks int) {
	const (
		repeatDelayTicks = 25 // 400 ms after the first step at 60 updates/s.
		repeatEveryTicks = 2
	)
	if heldTicks == 1 && direction != 0 {
		from := v.index
		if n := len(v.pendingImages); n != 0 {
			from = v.pendingImages[n-1]
		}
		if next := from + direction; next >= 0 && next < len(v.images) {
			v.pendingImages = append(v.pendingImages, next)
		}
	}
	// Updates can run several times before a draw. Keep taps in order and
	// only repeat a held key once the selected image has been drawn.
	if v.presented != v.index {
		return
	}
	if len(v.pendingImages) > 0 {
		next := v.pendingImages[0]
		v.pendingImages = slices.Delete(v.pendingImages, 0, 1)
		v.selectImage(next)
	} else if heldTicks >= repeatDelayTicks && (heldTicks-repeatDelayTicks)%repeatEveryTicks == 0 && v.index >= 0 {
		v.selectImage(v.index + direction)
	}
}

func (v *viewer) Update() error {
	if files := ebiten.DroppedFiles(); files != nil {
		done := make(chan folder, 1)
		v.scan = done
		v.status = "Opening dropped item"
		go func() { done <- readDrop(files) }()
	}
	select {
	case f := <-v.scan:
		v.scan = nil
		if f.err != nil {
			v.status = f.err.Error()
		} else {
			v.folderID++
			clear(v.cache)
			clear(v.attempted)
			v.order, v.cacheSize = nil, 0
			v.folder = f
			if f.selected != "" && strings.HasPrefix(filepath.Base(f.selected), ".") {
				v.showHidden = true
			}
			v.entries, v.images = f.visibleEntries(v.showHidden)
			v.pendingImages = nil
			v.row, v.index, v.direction, v.zoom = 0, -1, 1, 0
			v.status = ""
			v.visible = ""
			v.texture = nil
			v.releaseOriginal()
			for _, texture := range v.textures {
				texture.Deallocate()
			}
			clear(v.textures)
			if len(v.images) == 0 {
				v.status = "No supported images in this folder"
				v.browsing = true
			} else {
				if f.showViewer {
					v.browsing = false
				}
				v.selectImage(max(0, slices.Index(v.images, f.selected)))
			}
		}
	default:
	}

	if inpututil.IsKeyJustPressed(ebiten.KeyQ) {
		return ebiten.Termination
	}
	select {
	case label := <-v.usageSamples:
		v.usageLabel = label
	default:
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyF) {
		v.fullscreen = !ebiten.IsFullscreen()
		ebiten.SetFullscreen(v.fullscreen)
	}
	v.updateCursor()
	if inpututil.IsKeyJustPressed(ebiten.KeyTab) {
		v.browsing = !v.browsing
		v.pendingImages = nil
		if v.browsing && v.index >= 0 {
			name := filepath.Base(v.images[v.index])
			v.row = max(0, slices.IndexFunc(v.entries, func(e entry) bool { return !e.dir && e.name == name }))
		}
	}
	if v.scan == nil {
		if inpututil.IsKeyJustPressed(ebiten.KeyA) {
			v.toggleHidden()
		}
		v.handleNavigation()
	}

	for len(v.results) > 0 {
		v.finishDecode(<-v.results)
	}

	if v.scan == nil && v.index >= 0 {
		v.prepare()
	}
	return nil
}

func (v *viewer) updateCursor() {
	if !v.fullscreen && v.cursor.lastActive.IsZero() {
		return
	}
	wasHidden := v.cursor.hidden
	x, y := ebiten.CursorPosition()
	v.cursor.update(v.fullscreen, image.Pt(x, y), time.Now())
	if v.cursor.hidden != wasHidden {
		mode := ebiten.CursorModeVisible
		if v.cursor.hidden {
			mode = ebiten.CursorModeHidden
		}
		ebiten.SetCursorMode(mode)
	}
}

func (v *viewer) handleNavigation() {
	direction, heldTicks := navigationInput(
		inpututil.KeyPressDuration(ebiten.KeyK),
		inpututil.KeyPressDuration(ebiten.KeyJ),
		inpututil.IsKeyJustPressed(ebiten.KeyK),
		inpututil.IsKeyJustPressed(ebiten.KeyJ),
	)
	if v.browsing {
		if len(v.entries) > 0 && repeat(heldTicks) {
			v.row = min(len(v.entries)-1, max(0, v.row+direction))
		}
		parent := inpututil.IsKeyJustPressed(ebiten.KeyH) || inpututil.IsKeyJustPressed(ebiten.KeyBackspace)
		enter := inpututil.IsKeyJustPressed(ebiten.KeyEnter)
		child := inpututil.IsKeyJustPressed(ebiten.KeyL)
		if parent && v.path != "" {
			v.open(filepath.Dir(v.path))
		} else if (enter || child) && v.row < len(v.entries) {
			e := v.entries[v.row]
			path := filepath.Join(v.path, e.name)
			if e.dir {
				v.open(path)
			} else if enter {
				v.selectImage(slices.Index(v.images, path))
				v.browsing = false
			}
		}
		return
	}
	v.stepImage(direction, heldTicks)
	if inpututil.IsKeyJustPressed(ebiten.Key0) {
		v.zoom = 0
	}
	if inpututil.IsKeyJustPressed(ebiten.Key1) {
		v.zoom = 1
	}
	if repeat(inpututil.KeyPressDuration(ebiten.KeyEqual)) {
		v.zoom = min(8, v.scale()*1.2)
	}
	if repeat(inpututil.KeyPressDuration(ebiten.KeyMinus)) {
		v.zoom = max(0.01, v.scale()/1.2)
	}
}

func (v *viewer) releaseOriginal() {
	if v.full != nil {
		v.full.Deallocate()
		v.full = nil
	}
	v.fullErr = nil
}

func (v *viewer) finishDecode(result decodeResult) {
	i := slices.Index(v.jobs, result.job)
	v.jobs = slices.Delete(v.jobs, i, i+1)
	if result.job.folderID != v.folderID {
		return
	}
	if v.perf {
		log.Printf("decode mode=%d decode_ms=%.2f prepare_ms=%.2f image=%q",
			result.job.kind, float64(result.decodeTime)/float64(time.Millisecond),
			float64(result.prepareTime)/float64(time.Millisecond), filepath.Base(result.path))
	}
	if result.job.kind != originalImage {
		v.store(result.decoded)
		return
	}
	if v.index < 0 || result.path != v.images[v.index] || result.path != v.visible || !v.needsOriginal() {
		return
	}
	v.fullErr = result.err
	if v.fullErr == nil {
		v.full, v.fullErr = newTexture(result.decoded)
	}
}

func (v *viewer) startDecode(path string, kind decodeKind) bool {
	count := 0
	for _, job := range v.jobs {
		if job.kind == kind {
			count++
		}
		if job.path == path && job.folderID == v.folderID && (job.kind == originalImage) == (kind == originalImage) {
			return false
		}
	}
	limit := 1
	if kind == prefetchPreview {
		limit = v.prefetchSlots
	}
	if count >= limit {
		return false
	}

	job := decodeJob{path, v.folderID, kind}
	viewport := image.Point{}
	if kind != originalImage {
		viewport = image.Pt(min(3840, max(1920, v.width)), min(2160, max(1080, v.contentHeight())))
	}
	v.jobs = append(v.jobs, job)
	go func() { v.results <- decodeResult{job, loadImage(path, viewport)} }()
	return true
}

// Give an odd slot to the current direction and reuse space at folder edges.
func prefetchLimits(ahead, behind, slots int) (int, int) {
	aheadLimit := min(prefetchDistance, ahead, (slots+1)/2)
	behindLimit := min(prefetchDistance, behind, slots-aheadLimit)
	return min(prefetchDistance, ahead, slots-behindLimit), behindLimit
}

func (v *viewer) prepare() {
	target := v.images[v.index]
	switched := false
	if target != v.visible {
		if next := v.prepareTexture(target, false); next != nil {
			v.releaseOriginal()
			v.texture = next
			v.visible = target
			switched = true
			if _, ok := v.cache[target]; ok {
				v.touch(target)
			}
		}
	}

	var neighbors [2 * prefetchDistance]int
	candidates := neighbors[:0]
	var retained [1 + textureAhead + textureBehind]string
	keep := append(retained[:0], v.visible)
	ahead, behind := len(v.images)-1-v.index, v.index
	if v.direction < 0 {
		ahead, behind = behind, ahead
	}
	slots := 2 * prefetchDistance
	gpuAheadLimit, gpuBehindLimit := textureAhead, textureBehind
	if v.texture != nil {
		bounds := v.texture.Bounds()
		bytes := bounds.Dx() * bounds.Dy() * 4
		slots = max(0, v.cacheLimit/bytes-1)
		gpuSlots := max(3, v.textureLimit/bytes)
		gpuAheadLimit, gpuBehindLimit = min(textureAhead, gpuSlots*3/4), min(textureBehind, max(1, gpuSlots/4-1))
	}
	aheadLimit, behindLimit := prefetchLimits(ahead, behind, slots)
	for distance := 1; distance <= max(aheadLimit, behindLimit); distance++ {
		ahead := v.index + distance*v.direction
		if distance <= aheadLimit {
			candidates = append(candidates, ahead)
			if distance <= gpuAheadLimit {
				keep = append(keep, v.images[ahead])
			}
		}
		behind := v.index - distance*v.direction
		if distance <= behindLimit {
			candidates = append(candidates, behind)
			if distance <= gpuBehindLimit {
				keep = append(keep, v.images[behind])
			}
		}
	}
	for path, texture := range v.textures {
		if !slices.Contains(keep, path) {
			texture.Deallocate()
			delete(v.textures, path)
		}
	}
	if target != v.visible {
		if _, ok := v.cache[target]; !ok {
			v.startDecode(target, selectedPreview)
		}
	} else {
		if v.full == nil && v.fullErr == nil && v.needsOriginal() {
			v.startDecode(target, originalImage)
		}
		// Keep speculative uploads away from the frame that changes the image.
		if !switched && !v.uploaded {
			for _, path := range keep[1:] {
				if v.textures[path] == nil && v.prepareTexture(path, true) != nil {
					v.uploaded = true
					break
				}
			}
		}
	}
	free := v.prefetchSlots
	for _, job := range v.jobs {
		if job.kind == prefetchPreview {
			free--
		}
	}
	for _, i := range candidates {
		if free == 0 {
			break
		}
		path := v.images[i]
		if _, ok := v.cache[path]; ok || v.textures[path] != nil || v.attempted[path] {
			continue
		}
		if v.startDecode(path, prefetchPreview) {
			v.attempted[path] = true
			free--
		}
	}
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
	img, ok := v.cache[path]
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
		img.err = err
		v.cache[path] = img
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

func orientedSize(size image.Point, orientation int) image.Point {
	if orientation >= 5 && orientation <= 8 {
		return image.Pt(size.Y, size.X)
	}
	return size
}

// exifTransform maps normalized source coordinates into normalized display coordinates.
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
		v.label(screen, v.path, 12, 8, white)
		rows := max(1, (v.contentHeight()-34)/24)
		start := max(0, v.row-rows+1)
		for i := start; i < min(start+rows, len(v.entries)); i++ {
			e := v.entries[i]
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
			if img, ok := v.cache[path]; ok && img.err != nil {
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
		if shown || v.cache[target].err != nil {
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

func memoryLimits() (int, int) {
	stats, err := mem.VirtualMemory()
	if err != nil {
		return minCacheLimit, minTextureLimit
	}
	// Cap the two budgets independently. Available system RAM is not VRAM.
	cpu := min(uint64(maxCacheLimit), uint64(^uint(0)>>1)/2, max(uint64(minCacheLimit), stats.Available/4))
	gpu := min(uint64(maxTextureLimit), max(uint64(minTextureLimit), stats.Available/16))
	return int(cpu), int(gpu)
}

func main() {
	if len(os.Args) > 2 {
		log.Fatal("usage: flash [image-or-directory]")
	}
	path := "."
	if len(os.Args) == 2 {
		path = os.Args[1]
	} else if home, err := os.UserHomeDir(); err == nil {
		path = home
	}
	font, err := text.NewGoTextFaceSource(bytes.NewReader(goregular.TTF))
	if err != nil {
		log.Fatal(err)
	}
	cacheLimit, textureLimit := memoryLimits()
	workers := min(6, max(1, runtime.GOMAXPROCS(0)-2), max(1, cacheLimit/(128<<20)))
	ctx, stopUsage := context.WithCancel(context.Background())
	samples := make(chan string, 1)
	perf, set := os.LookupEnv("FLASH_PERF")
	if !set {
		perf = os.Getenv("DRYEYES_PERF")
	}
	v := &viewer{
		usageSamples:  samples,
		usageLabel:    "CPU …   RSS …",
		results:       make(chan decodeResult, workers+2),
		prefetchSlots: workers,
		cacheLimit:    cacheLimit,
		textureLimit:  textureLimit,
		presented:     -1,
		cache:         make(map[string]decoded),
		textures:      make(map[string]*texture),
		attempted:     make(map[string]bool),
		index:         -1,
		direction:     1,
		font:          font,
		perf:          perf == "true",
	}
	if v.perf {
		log.Printf("cache_cpu_mib=%d cache_gpu_mib=%d prefetch_workers=%d", cacheLimit>>20, textureLimit>>20, workers)
	}
	v.open(path)
	go sampleUsage(ctx, samples)
	ebiten.SetWindowTitle("Flash")
	ebiten.SetWindowSize(1100, 760)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	err = ebiten.RunGame(v)
	stopUsage()
	if err != nil {
		log.Fatal(err)
	}
}
