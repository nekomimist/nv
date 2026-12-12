package imgdecode

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Peak counters include all native memory and cover the entire process.
// Run one sub-benchmark per fresh process with -benchtime=1x.
func BenchmarkJXLWorkingSet(b *testing.B) {
	if os.Getenv("NV_TEST_LARGE_JXL") != "1" {
		b.Skip("set NV_TEST_LARGE_JXL=1 to measure the local JPEG XL fixture")
	}
	path := filepath.Join("..", "..", "test_images", "jpegxltest.jxl")
	for _, tc := range []struct {
		name string
		hint Hint
	}{
		{"full", Hint{}},
		{"fit", Hint{MaxWidth: 1000, MaxHeight: 1000}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			var decoded Info
			for b.Loop() {
				img, info, err := DecodeFileScaled(path, tc.hint)
				if err != nil {
					b.Fatal(err)
				}
				if img.Bounds().Dx() != info.Width || img.Bounds().Dy() != info.Height {
					b.Fatalf("unexpected output %v for %+v", img.Bounds(), info)
				}
				decoded = info
			}
			b.ReportMetric(float64(decoded.Width), "width-px")
			b.ReportMetric(float64(decoded.Height), "height-px")
			// PROCESS_MEMORY_COUNTERS from psapi.h, with pointer-sized SIZE_T.
			var stats struct {
				Size, PageFaultCount               uint32
				PeakWorkingSetSize, WorkingSetSize uintptr
				PeakPagedPool, PagedPool           uintptr
				PeakNonPagedPool, NonPagedPool     uintptr
				PagefileUsage, PeakPagefileUsage   uintptr
			}
			stats.Size = uint32(unsafe.Sizeof(stats))
			query := windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
			ok, _, err := query.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&stats)), uintptr(stats.Size))
			if ok == 0 {
				b.Fatalf("K32GetProcessMemoryInfo: %v", err)
			}
			b.ReportMetric(float64(stats.PeakWorkingSetSize)/(1<<20), "peak-WS-MiB")
			b.ReportMetric(float64(stats.PeakPagefileUsage)/(1<<20), "peak-commit-MiB")
		})
	}
}
