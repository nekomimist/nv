//go:build windows && cgo

package winmem

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Sample groups independent counters, which can overlap. In particular,
// do not add the working set to the process commit or the DXGI segments.
type Sample struct {
	Counters
	Heap, Local, Nonlocal uint64
	Handles, GDI, USER    uint32
	Goroutines            int
}

var (
	processHandles = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")
	guiResources   = windows.NewLazySystemDLL("user32.dll").NewProc("GetGuiResources")
)

// Read samples the running process without inducing a garbage collection.
func Read() (Sample, error) {
	var s Sample
	var err error
	s.Counters, err = Process()
	if err != nil {
		return s, err
	}
	process := uintptr(windows.CurrentProcess())
	if ok, _, e := processHandles.Call(process, uintptr(unsafe.Pointer(&s.Handles))); ok == 0 {
		return s, fmt.Errorf("GetProcessHandleCount: %w", e)
	}
	gdi, _, _ := guiResources.Call(process, 0)
	user, _, _ := guiResources.Call(process, 1)
	s.GDI, s.USER = uint32(gdi), uint32(user)
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s.Heap = m.HeapAlloc
	s.Goroutines = runtime.NumGoroutine()
	var ok bool
	s.Local, s.Nonlocal, ok = GPU()
	if !ok {
		return s, fmt.Errorf("DXGI counters unavailable")
	}
	return s, nil
}

func (s Sample) String() string {
	const mib = 1 << 20
	return fmt.Sprintf("heap=%.2f ws=%.2f private=%.2f peakWS=%.2f peakCommit=%.2f local=%.2f nonlocal=%.2f MiB handles=%d gdi=%d user=%d goroutines=%d",
		float64(s.Heap)/mib, float64(s.WorkingSetSize)/mib, float64(s.PrivateUsage)/mib, float64(s.PeakWorkingSetSize)/mib, float64(s.PeakPagefileUsage)/mib, float64(s.Local)/mib, float64(s.Nonlocal)/mib, s.Handles, s.GDI, s.USER, s.Goroutines)
}
