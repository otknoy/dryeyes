package flash

import (
	"image"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
)

const cursorIdleDelay = 2 * time.Second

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
	folder         folder
	visibleEntries []entry
	listingVersion uint64
	images         []string
	showHidden     bool
	folderID       uint64
	attempted      map[string]bool
	scan           <-chan folder
	results        chan decodeResult
	jobs           []decodeJob
	prefetchSlots  int
	cache          previewCache
	textureLimit   int
	index          int
	direction      int
	browsing       bool
	fullscreen     bool
	cursor         fullscreenCursor
	row            int
	width, height  int
	zoom           float64
	visible        string
	presented      int
	pendingImages  []int
	texture        *texture
	textures       map[string]*texture
	full           *texture
	fullErr        error
	status         string
	font           *text.GoTextFaceSource
	uploadTarget   *ebiten.Image
	uploaded       bool
	lastFrame      frameState
	perf           bool
	sample         switchSample
	usageSamples   <-chan string
	usageLabel     string
}

func (v *viewer) toggleHidden() {
	var selectedImage string
	if v.index >= 0 {
		selectedImage = v.images[v.index]
	}
	var selectedEntry entry
	if v.row < len(v.visibleEntries) {
		selectedEntry = v.visibleEntries[v.row]
	}

	v.showHidden = !v.showHidden
	v.visibleEntries, v.images = v.folder.visibleEntries(v.showHidden)
	v.listingVersion++
	v.row = max(0, slices.Index(v.visibleEntries, selectedEntry))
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
			} else if img, ok := v.cache.get(path); ok && img.err == nil {
				cache = "decoded"
			}
			v.sample = switchSample{time.Now(), cache}
		}
	}
	v.index = index
	v.status = ""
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

func (v *viewer) applyFolder(f folder) {
	if f.err != nil {
		v.status = f.err.Error()
		return
	}

	v.folderID++
	v.cache.reset()
	clear(v.attempted)
	v.folder = f
	if f.selected != "" && strings.HasPrefix(filepath.Base(f.selected), ".") {
		v.showHidden = true
	}
	v.visibleEntries, v.images = f.visibleEntries(v.showHidden)
	v.listingVersion++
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
		return
	}
	if f.showViewer {
		v.browsing = false
	}
	v.selectImage(max(0, slices.Index(v.images, f.selected)))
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
		v.applyFolder(f)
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
			v.row = max(0, slices.IndexFunc(v.visibleEntries, func(e entry) bool { return !e.dir && e.name == name }))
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
		if len(v.visibleEntries) > 0 && repeat(heldTicks) {
			v.row = min(len(v.visibleEntries)-1, max(0, v.row+direction))
		}
		parent := inpututil.IsKeyJustPressed(ebiten.KeyH) || inpututil.IsKeyJustPressed(ebiten.KeyBackspace)
		enter := inpututil.IsKeyJustPressed(ebiten.KeyEnter)
		child := inpututil.IsKeyJustPressed(ebiten.KeyL)
		if parent && v.folder.path != "" {
			v.open(filepath.Dir(v.folder.path))
		} else if (enter || child) && v.row < len(v.visibleEntries) {
			e := v.visibleEntries[v.row]
			path := filepath.Join(v.folder.path, e.name)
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
