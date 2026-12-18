package flash

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/shirou/gopsutil/v4/process"
)

func sampleUsage(ctx context.Context, samples chan<- string) {
	proc, err := process.NewProcessWithContext(ctx, int32(os.Getpid()))
	if err != nil {
		samples <- "CPU —   RSS —"
		return
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	haveBaseline := false
	for {
		cpu, cpuErr := proc.PercentWithContext(ctx, 0)
		mem, memErr := proc.MemoryInfoWithContext(ctx)

		cpuLabel, memLabel := "—", "—"
		if cpuErr == nil {
			cpuLabel = "…"
			if haveBaseline {
				cpuLabel = fmt.Sprintf("%.1f%%", cpu)
			}
		}
		haveBaseline = cpuErr == nil

		if memErr == nil {
			memLabel = fmt.Sprintf("%.1f MiB", float64(mem.RSS)/(1<<20))
		}

		select {
		case samples <- fmt.Sprintf("CPU %s   RSS %s", cpuLabel, memLabel):
		default:
		}

		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}
