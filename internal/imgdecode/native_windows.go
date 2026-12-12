//go:build windows && cgo && native_decode

package imgdecode

/*
#cgo CXXFLAGS: -std=c++17
// Static-link the x64 GCC runtimes. Without this the binary imports
// libgcc_s_seh-1.dll and libstdc++-6.dll, which no clean Windows install
// has, so it only starts on machines where some other MinGW-built
// application happens to have put them on PATH.
// ARM64 uses Zig's statically linked runtimes instead.
#cgo LDFLAGS: -lole32 -luuid -lwindowscodecs
#cgo amd64 LDFLAGS: -static-libgcc -static-libstdc++

#include <stdint.h>
#include <stdlib.h>

#include "wicdecode.h"
*/
import "C"

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"unsafe"
)

// BeginBatch keeps the COM multithreaded apartment alive between WIC
// calls. A decode still initializes COM on its own thread and works even
// when the optional lifetime extension fails. Call the returned function
// once after the last decode.
func BeginBatch() func() {
	cookie := C.nv_wic_begin_batch()
	return func() { C.nv_wic_end_batch(cookie) }
}

func decodeNative(data []byte, origin string, hint Hint) (image.Image, Info, error) {
	if len(data) == 0 {
		return nil, Info{}, errNativeUnavailable
	}

	switch lowerOrigin := strings.ToLower(origin); {
	case isPNGData(data) || strings.HasSuffix(lowerOrigin, ".png"):
		return decodeNativePNG(data)
	case isJPEGData(data) || strings.HasSuffix(lowerOrigin, ".jpg") || strings.HasSuffix(lowerOrigin, ".jpeg"):
		return decodeNativeJPEG(data, hint)
	case isWebPData(data) || strings.HasSuffix(lowerOrigin, ".webp"):
		// libwebp (native_webp.go), not WIC: measured substantially faster
		// (191ms vs 532ms on a 4784x6278 fixture) and, unlike the WIC WebP
		// codec, always present -- no dependency on an optional Windows
		// component. There is no WIC WebP fallback here; on any libwebp
		// failure DecodeBytesScaled's existing outer fallback to
		// golang.org/x/image/webp already provides the same graceful
		// degradation WIC would have, without the complexity of trying two
		// native paths.
		return decodeNativeWebP(data, hint)
	default:
		return nil, Info{}, errNativeUnavailable
	}
}

func nativeEnabled() bool {
	return true
}

// decodeNativePNG tries the libdeflate fast path first (native_png_fastpath.go,
// shared with Linux): it covers the common PNG shapes (see parsePNGFastPath)
// and needs no WIC round-trip at all. Any ineligibility or failure along
// that path falls through silently to decodeNativePNGWIC below, which
// remains the correctness safety net for everything else (16-bit, palette,
// interlaced, tRNS-bearing, or simply malformed PNGs) -- a bug in the fast
// path must never surface as a broken image, only as lost speed.
func decodeNativePNG(data []byte) (image.Image, Info, error) {
	if img, info, ok := decodeNativePNGFastPath(data); ok {
		return img, info, nil
	}
	return decodeNativePNGWIC(data)
}

func decodeNativePNGWIC(data []byte) (image.Image, Info, error) {
	return decodeNativeWIC(data, Hint{})
}

func decodeNativeJPEG(data []byte, hint Hint) (image.Image, Info, error) {
	return decodeNativeWIC(data, hint)
}

// Choose the smallest native JPEG scale that still covers the contain
// target. The decoder rounds an incomplete block up on each axis.
func wicJPEGSize(w, h int, hint Hint) (int, int) {
	minW, minH := ContainTarget(w, h, hint)
	for _, divisor := range [...]int{8, 4, 2} {
		dx, dy := 1+(w-1)/divisor, 1+(h-1)/divisor
		if dx >= minW && dy >= minH {
			return dx, dy
		}
	}
	return w, h
}

func decodeNativeWIC(data []byte, hint Hint) (image.Image, Info, error) {
	if len(data) == 0 {
		return nil, Info{}, errNativeUnavailable
	}
	if uint64(len(data)) > math.MaxUint32 {
		return nil, Info{}, fmt.Errorf("%w: WIC input exceeds 32 bits", errImageTooLarge)
	}

	// Keep COM initialization, use and teardown on one OS thread. The WIC
	// stream borrows the compressed Go bytes between calls. Close it before
	// unpinning them, including on errors during allocation or conversion.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var pin runtime.Pinner
	pin.Pin(&data[0])
	defer pin.Unpin()
	frame := C.nv_wic_open((*C.uchar)(unsafe.Pointer(&data[0])), C.size_t(len(data)))
	if frame.status != 0 {
		return nil, Info{}, fmt.Errorf("opening WIC frame: 0x%x", uint32(frame.status))
	}
	defer C.nv_wic_close(frame.source)

	sw, sh := int(frame.width), int(frame.height)
	w, h := sw, sh
	if frame.jpeg != 0 {
		w, h = wicJPEGSize(sw, sh, hint)
	}
	// CopyPixels takes a UINT for the entire output buffer.
	if uint64(w)*uint64(h) > math.MaxUint32/4 {
		return nil, Info{}, fmt.Errorf("%w: WIC output %dx%d", errImageTooLarge, w, h)
	}
	buf, _, err := newRGBABuffer(w, h)
	if err != nil {
		return nil, Info{}, err
	}
	status := C.nv_wic_copy(frame.source, C.int(w), C.int(h), (*C.uchar)(unsafe.Pointer(&buf[0])), C.size_t(len(buf)))
	if status != 0 {
		return nil, Info{}, fmt.Errorf("copying WIC pixels: 0x%x", uint32(status))
	}
	info := Info{Width: w, Height: h, SourceWidth: sw, SourceHeight: sh, Reduced: w < sw || h < sh}
	return imageFromRGBABuffer(buf, w, h), info, nil
}
