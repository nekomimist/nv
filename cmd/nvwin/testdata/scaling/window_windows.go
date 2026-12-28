//go:build windows && cgo && native_decode

package scaling

/*
#cgo CXXFLAGS: -std=c++17
#cgo LDFLAGS: -ld2d1 -ldwrite -ld3d11 -luser32 -lshell32 -lgdi32 -lpsapi
#cgo amd64 LDFLAGS: -static-libgcc -static-libstdc++
#include <stdint.h>
void *measure_open(int warp);
size_t measure_peak();
void measure_close(void *);
int measure_info(void *, uint8_t *, int, int, int);
int measure_scale(void *, const uint8_t *, int decoded, int original, uint8_t *, int size);
int measure_region(void *, const uint8_t *, int, int, int, int, int, int, int, int,
                   float, float, float, int, int, int, int, int, uint8_t *, int, int, int, int);
*/
import "C"

import (
	"image"
	"runtime"
	"testing"
	"unsafe"

	"nv/internal/viewer"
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

func (s scene) region(t *testing.T, img *image.RGBA, r image.Rectangle, slot int, p viewer.Placement, rotation int, canvas, page, screen image.Point, fast bool) []byte {
	t.Helper()
	out := make([]byte, 4*screen.X*screen.Y)
	var mode C.int
	if fast {
		mode = 1
	}
	rc := C.measure_region(s.p, (*C.uint8_t)(&img.Pix[0]), C.int(img.Rect.Dx()), C.int(img.Rect.Dy()), C.int(img.Stride),
		C.int(r.Min.X), C.int(r.Min.Y), C.int(r.Max.X), C.int(r.Max.Y), C.int(slot),
		C.float(p.X), C.float(p.Y), C.float(p.Scale), C.int(rotation), C.int(canvas.X), C.int(canvas.Y),
		C.int(page.X), C.int(page.Y), (*C.uint8_t)(&out[0]), C.int(screen.X), C.int(screen.Y), mode, C.int(p.Flip))
	if rc != 0 {
		t.Fatal("Direct2D region readback failed")
	}
	return out
}

func (s scene) infoPixels(t *testing.T, w, h, dpi int) []byte {
	t.Helper()
	out := make([]byte, w*h*4)
	if C.measure_info(s.p, (*C.uint8_t)(&out[0]), C.int(w), C.int(h), C.int(dpi)) != 0 {
		t.Fatal("draw info")
	}
	return out
}
