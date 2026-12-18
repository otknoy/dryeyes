package flash

import (
	"image"
	"log"
	"path/filepath"
	"slices"
	"time"
)

const (
	prefetchDistance = 256
	textureAhead     = 18
	textureBehind    = 6
)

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
		var selected string
		if v.index >= 0 {
			selected = v.images[v.index]
		}

		v.cache.store(result.decoded, selected)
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
		viewport = v.previewViewport()
	}

	v.jobs = append(v.jobs, job)
	go func() {
		v.results <- decodeResult{job, loadImage(path, viewport)}
	}()
	return true
}

func (v *viewer) previewViewport() image.Point {
	if v.width <= 0 || v.height <= 0 {
		return image.Pt(1920, 1080)
	}
	return image.Pt(min(3840, v.width), min(2160, v.contentHeight()))
}

// Give an odd slot to the current direction and reuse space at folder edges.
func prefetchLimits(ahead, behind, slots int) (int, int) {
	aheadLimit := min(prefetchDistance, ahead, (slots+1)/2)
	behindLimit := min(prefetchDistance, behind, slots-aheadLimit)
	return min(prefetchDistance, ahead, slots-behindLimit), behindLimit
}

func prefetchCandidates(
	images []string,
	index, direction, slots int,
	gpuAheadLimit, gpuBehindLimit int,
	candidates []int,
	keep []string,
) ([]int, []string) {
	ahead, behind := len(images)-1-index, index
	if direction < 0 {
		ahead, behind = behind, ahead
	}

	aheadLimit, behindLimit := prefetchLimits(ahead, behind, slots)
	for distance := 1; distance <= max(aheadLimit, behindLimit); distance++ {
		ahead := index + distance*direction
		if distance <= aheadLimit {
			candidates = append(candidates, ahead)
			if distance <= gpuAheadLimit {
				keep = append(keep, images[ahead])
			}
		}

		behind := index - distance*direction
		if distance <= behindLimit {
			candidates = append(candidates, behind)
			if distance <= gpuBehindLimit {
				keep = append(keep, images[behind])
			}
		}
	}
	return candidates, keep
}

func (v *viewer) prepare() {
	target := v.images[v.index]
	firstPreview := v.visible == ""
	switched := false
	if target != v.visible {
		if next := v.prepareTexture(target, false); next != nil {
			v.releaseOriginal()
			v.texture = next
			v.visible = target
			switched = true
			if _, ok := v.cache.get(target); ok {
				v.cache.touch(target)
			}
		}
	}
	// Give the first image the available CPU and memory bandwidth before
	// starting speculative work in a newly opened folder.
	if firstPreview {
		if switched {
			return
		}

		if _, cached := v.cache.get(target); !cached {
			v.startDecode(target, selectedPreview)
			return
		}
	}

	var neighbors [2 * prefetchDistance]int
	candidates := neighbors[:0]
	var retained [1 + textureAhead + textureBehind]string
	keep := append(retained[:0], v.visible)
	slots := 2 * prefetchDistance
	gpuAheadLimit, gpuBehindLimit := textureAhead, textureBehind
	if v.texture != nil {
		bounds := v.texture.Bounds()
		bytes := bounds.Dx() * bounds.Dy() * 4
		slots = max(0, v.cache.limit/bytes-1)
		gpuSlots := max(3, v.textureLimit/bytes)
		gpuAheadLimit = min(textureAhead, gpuSlots*3/4)
		gpuBehindLimit = min(textureBehind, max(1, gpuSlots/4-1))
	}

	candidates, keep = prefetchCandidates(
		v.images,
		v.index, v.direction, slots,
		gpuAheadLimit, gpuBehindLimit,
		candidates, keep,
	)

	for path, texture := range v.textures {
		if !slices.Contains(keep, path) {
			texture.Deallocate()
			delete(v.textures, path)
		}
	}

	if target != v.visible {
		if _, ok := v.cache.get(target); !ok {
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
		if _, ok := v.cache.get(path); ok || v.textures[path] != nil || v.attempted[path] {
			continue
		}

		if v.startDecode(path, prefetchPreview) {
			v.attempted[path] = true
			free--
		}
	}
}
