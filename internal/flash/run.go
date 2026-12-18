package flash

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"runtime"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/text/v2"
	"github.com/shirou/gopsutil/v4/mem"
	"golang.org/x/image/font/gofont/goregular"
)

const (
	minCacheLimit   = 256 << 20
	maxCacheLimit   = 3 << 30
	minTextureLimit = 128 << 20
	maxTextureLimit = 512 << 20
)

func memoryLimits() (int, int) {
	stats, err := mem.VirtualMemory()
	if err != nil {
		return minCacheLimit, minTextureLimit
	}
	// Cap the two budgets independently. Available system RAM is not VRAM.
	cpu := min(
		uint64(maxCacheLimit),
		uint64(^uint(0)>>1)/2,
		max(uint64(minCacheLimit), stats.Available/4),
	)
	gpu := min(uint64(maxTextureLimit), max(uint64(minTextureLimit), stats.Available/16))
	return int(cpu), int(gpu)
}

// Run opens the viewer using the command-line arguments after the executable name.
func Run(args []string) error {
	if len(args) > 1 {
		return errors.New("usage: flash [image-or-directory]")
	}

	path := "."
	if len(args) == 1 {
		path = args[0]
	} else if home, err := os.UserHomeDir(); err == nil {
		path = home
	}

	font, err := text.NewGoTextFaceSource(bytes.NewReader(goregular.TTF))
	if err != nil {
		return err
	}

	cacheLimit, textureLimit := memoryLimits()
	workers := min(
		6,
		max(1, runtime.GOMAXPROCS(0)-2),
		max(1, cacheLimit/(128<<20)),
	)

	ctx, stopUsage := context.WithCancel(context.Background())
	defer stopUsage()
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
		textureLimit:  textureLimit,
		presented:     -1,
		cache:         previewCache{limit: cacheLimit},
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
	ebiten.SetScreenClearedEveryFrame(false)
	return ebiten.RunGame(v)
}
