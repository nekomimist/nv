//go:build windows && cgo && native_decode

package viewer

import (
	"testing"

	"nv/testdata/winmem"
)

// Run one sub-benchmark per process. Peak process counters include fixture
// setup, while the timing only includes loading and decoding the spread.
func BenchmarkSpreadWorkingSet(b *testing.B) {
	for _, kind := range []string{"JPEG", "PNG"} {
		b.Run(kind, func(b *testing.B) {
			benchmarkBookFit(b, kind)
			stats, err := winmem.Process()
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(stats.PeakWorkingSetSize)/(1<<20), "peak-WS-MiB")
			b.ReportMetric(float64(stats.PeakPagefileUsage)/(1<<20), "peak-commit-MiB")
		})
	}
}
