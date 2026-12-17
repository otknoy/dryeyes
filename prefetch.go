package main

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
