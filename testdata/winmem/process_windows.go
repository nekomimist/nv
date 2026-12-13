// Package winmem reads process counters for Windows performance tests.
package winmem

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Counters matches PROCESS_MEMORY_COUNTERS_EX in psapi.h.
type Counters struct {
	Size, PageFaultCount               uint32
	PeakWorkingSetSize, WorkingSetSize uintptr
	PeakPagedPool, PagedPool           uintptr
	PeakNonPagedPool, NonPagedPool     uintptr
	PagefileUsage, PeakPagefileUsage   uintptr
	PrivateUsage                       uintptr
}

var query = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

func Process() (Counters, error) {
	var stats Counters
	stats.Size = uint32(unsafe.Sizeof(stats))
	ok, _, err := query.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&stats)), uintptr(stats.Size))
	if ok == 0 {
		return Counters{}, fmt.Errorf("K32GetProcessMemoryInfo: %w", err)
	}
	return stats, nil
}
