//go:build windows && cgo && native_decode

package imgdecode

import (
	"image"
	"runtime"
	"testing"

	"nv/testdata/winmem"
)

// Run in a fresh process for each sample. Keep four distinct outputs
// (30 MiB total) live while turning pages, including through the final GC.
// Peak process counters include setup. The timed section only decodes.
func BenchmarkPNGWorkingSet(b *testing.B) {
	data := filteredPNG(b, 3072, 2560, 6, 0)
	var pages [4]image.Image
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		img, info, err := DecodeBytesScaled(data, "page.png", Hint{MaxWidth: 1536})
		if err != nil || info.Width != 1536 || info.Height != 1280 {
			b.Fatalf("display decode: %+v, %v", info, err)
		}
		pages[i%len(pages)] = img
		i++
	}
	runtime.ReadMemStats(&after)
	b.ReportMetric(float64(after.NumGC-before.NumGC), "GCs")
	stats, err := winmem.Process()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(stats.PeakWorkingSetSize)/(1<<20), "peak-WS-MiB")
	b.ReportMetric(float64(stats.PeakPagefileUsage)/(1<<20), "peak-commit-MiB")
	runtime.GC()
	runtime.ReadMemStats(&after)
	b.ReportMetric((float64(after.HeapAlloc)-float64(before.HeapAlloc))/(1<<20), "live-Go-delta-MiB")
	runtime.KeepAlive(pages)
	runtime.KeepAlive(data)
}
