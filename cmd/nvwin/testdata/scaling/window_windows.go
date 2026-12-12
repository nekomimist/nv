//go:build windows && cgo && native_decode

package scaling

/*
#cgo CXXFLAGS: -std=c++17
#cgo LDFLAGS: -ld2d1 -ld3d11 -luser32 -lshell32 -lpsapi
#cgo amd64 LDFLAGS: -static-libgcc -static-libstdc++
#include <stdint.h>
void *measure_open(int warp);
size_t measure_peak();
void measure_close(void *);
int measure_scale(void *, const uint8_t *, int decoded, int original, uint8_t *, int size);
*/
import "C"

import (
	"image"
	"runtime"
	"testing"
	"unsafe"
)

type scene struct{ p unsafe.Pointer }

func open(t *testing.T, warp bool) scene {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	var mode C.int
	if warp {
		mode = 1
	}
	s := scene{C.measure_open(mode)}
	if s.p == nil {
		t.Fatal("initializing Direct2D")
	}
	t.Cleanup(func() { C.measure_close(s.p) })
	return s
}

func (s scene) draw(t *testing.T, img *image.RGBA, original, size int) []byte {
	t.Helper()
	if img.Rect.Dx() != img.Rect.Dy() || img.Stride != img.Rect.Dx()*4 {
		t.Fatal("expected a square, tightly packed image")
	}
	out := make([]byte, size*size)
	if C.measure_scale(s.p, (*C.uint8_t)(&img.Pix[0]), C.int(img.Rect.Dx()), C.int(original), (*C.uint8_t)(&out[0]), C.int(size)) != 0 {
		t.Fatal("Direct2D readback failed")
	}
	return out
}

func peakMiB() float64 { return float64(C.measure_peak()) / (1 << 20) }
