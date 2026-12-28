package winmem

/*
#cgo LDFLAGS: -ldxgi
#include <stdint.h>
int nv_gpu_usage(uint64_t *local, uint64_t *nonlocal);
*/
import "C"

// GPU sums this process's local and nonlocal bytes on node zero across
// DXGI adapters. Drivers may defer reclaiming resources between samples.
func GPU() (local, nonlocal uint64, ok bool) {
	var a, b C.uint64_t
	n := C.nv_gpu_usage(&a, &b)
	return uint64(a), uint64(b), n != 0
}
