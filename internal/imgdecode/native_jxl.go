//go:build cgo && native_decode && (windows || (linux && libjxl))

package imgdecode

/*
#cgo linux CXXFLAGS: -std=c++17
#cgo linux pkg-config: libjxl libjxl_threads
#cgo windows,amd64 CXXFLAGS: -I${SRCDIR}/../../third_party/mingw/include
#cgo windows,arm64 CXXFLAGS: -I${SRCDIR}/../../third_party/zig-arm64/include
#cgo windows,amd64 LDFLAGS: -L${SRCDIR}/../../third_party/mingw/lib
#cgo windows,arm64 LDFLAGS: -L${SRCDIR}/../../third_party/zig-arm64/lib
#cgo windows LDFLAGS: -ljxl_dec -ljxl_threads -lhwy
#include "jxldecode.h"
*/
import "C"

import (
	"fmt"
	"image"
	"runtime"
)

// JPEG XL reconstructs the original samples even when NV discards the
// full-size output. Keep the input canvas limit in effect at all scales.
func jxlDivisor(w, h int, hint Hint) int {
	if w*h < 1_000_000 {
		return 1
	}
	minW, minH := ContainTarget(w, h, hint)
	for _, d := range [...]int{16, 8, 4, 2} {
		if (w+d-1)/d >= minW && (h+d-1)/d >= minH {
			return d
		}
	}
	return 1
}

func decodeJXL(data []byte, hint Hint, accept SourceFilter) (image.Image, Info, error) {
	var pin runtime.Pinner
	pin.Pin(&data[0])
	defer pin.Unpin()
	frame := C.nv_jxl_open((*C.uint8_t)(&data[0]), C.size_t(len(data)))
	if frame.source == nil {
		return nil, Info{}, fmt.Errorf("reading JPEG XL header")
	}
	defer C.nv_jxl_close(frame.source)
	w, h := int(frame.width), int(frame.height)
	if !accept.accepts(w, h) {
		return sourceOnly(w, h)
	}
	// Preserve the level 5 canvas bounds of the Go decoder.
	if w > 1<<18 || h > 1<<18 || int64(w)*int64(h) > 1<<28 {
		return nil, Info{}, fmt.Errorf("%w: JPEG XL canvas %dx%d", errImageTooLarge, w, h)
	}
	if err := hint.checkRGBA(w, h); err != nil {
		return nil, Info{}, err
	}

	divisor := jxlDivisor(w, h, hint)
	rect := image.Rect(0, 0, (w+divisor-1)/divisor, (h+divisor-1)/divisor)
	var img image.Image
	var pixels []byte
	switch {
	case divisor > 1:
		// The row callback averages premultiplied colors for display.
		im := image.NewRGBA(rect)
		img, pixels = im, im.Pix
	case frame.gray != 0 && frame.deep != 0:
		im := image.NewGray16(rect)
		img, pixels = im, im.Pix
	case frame.gray != 0:
		im := image.NewGray(rect)
		img, pixels = im, im.Pix
	case frame.deep != 0:
		im := image.NewNRGBA64(rect)
		img, pixels = im, im.Pix
	case frame.alpha != 0:
		im := image.NewNRGBA(rect)
		img, pixels = im, im.Pix
	default:
		// Alpha is 255, so the buffer is ready for display.
		im := image.NewRGBA(rect)
		img, pixels = im, im.Pix
	}
	pin.Pin(&pixels[0])
	threads := min(16, runtime.GOMAXPROCS(0), max(1, w*h/(512*512)))
	if C.nv_jxl_copy(frame.source, C.size_t(threads), C.size_t(divisor), (*C.uint8_t)(&pixels[0]), C.size_t(len(pixels))) == 0 {
		return nil, Info{}, fmt.Errorf("decoding JPEG XL frame %dx%d", w, h)
	}
	return img, Info{
		Width: rect.Dx(), Height: rect.Dy(), SourceWidth: w, SourceHeight: h,
		Reduced: divisor > 1,
	}, nil
}
