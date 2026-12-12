//go:build cgo && native_decode && (linux || windows)

package imgdecode

/*
#cgo linux pkg-config: libdeflate
#cgo windows,amd64 CFLAGS: -I${SRCDIR}/../../third_party/mingw/include
#cgo windows,amd64 LDFLAGS: -L${SRCDIR}/../../third_party/mingw/lib -ldeflate
#cgo windows,arm64 CFLAGS: -I${SRCDIR}/../../third_party/zig-arm64/include
#cgo windows,arm64 LDFLAGS: -L${SRCDIR}/../../third_party/zig-arm64/lib -ldeflate

#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include <libdeflate.h>
#if defined(__aarch64__) && defined(__ARM_NEON)
#include "png_neon.h"
#endif
#include "png_unfilter.h"

// Reads and writes may overlap. Read ahead of the write cursor, including
// within a pixel when a 1-byte filter gap separates the two cursors.
static inline void nv_png_expand_row(const unsigned char *cur, unsigned char *out, size_t width, int channels) {
#if (defined(__aarch64__) && defined(__ARM_NEON)) || defined(__SSE2__)
	size_t done = nv_png_expand_simd(cur, out, width, channels);
	cur += done * channels;
	out += done * 4;
	width -= done;
#endif
	switch (channels) {
	case 1: // gray, always opaque
		for (size_t x = 0; x < width; x++) {
			unsigned char g = cur[x];
			unsigned char *px = out + x * 4;
			px[0] = g;
			px[1] = g;
			px[2] = g;
			px[3] = 255;
		}
		break;
	case 3: // RGB, always opaque
		for (size_t x = 0; x < width; x++) {
			const unsigned char *sp = cur + x * 3;
			unsigned char *px = out + x * 4;
			px[0] = sp[0];
			px[1] = sp[1];
			px[2] = sp[2];
			px[3] = 255;
		}
		break;
	case 2: // gray+alpha
		for (size_t x = 0; x < width; x++) {
			unsigned char g = cur[x * 2];
			unsigned char a = cur[x * 2 + 1];
			unsigned char *px = out + x * 4;
			unsigned char pg = (a == 255) ? g : (unsigned char)((g * a + 127) / 255);
			px[0] = pg;
			px[1] = pg;
			px[2] = pg;
			px[3] = a;
		}
		break;
	case 4: // RGBA
		for (size_t x = 0; x < width; x++) {
			const unsigned char *sp = cur + x * 4;
			unsigned char a = sp[3];
			unsigned char *px = out + x * 4;
			if (a == 255) {
				px[0] = sp[0];
				px[1] = sp[1];
				px[2] = sp[2];
			} else {
				px[0] = (unsigned char)((sp[0] * a + 127) / 255);
				px[1] = (unsigned char)((sp[1] * a + 127) / 255);
				px[2] = (unsigned char)((sp[2] * a + 127) / 255);
			}
			px[3] = a;
		}
		break;
	}
}

// Average the same premultiplied samples as the full-size path. All sums
// are bounded by 16 * 16 * 255. The raw input stays intact for the next
// row's predictor. Edge blocks use their actual sample count.
static inline __attribute__((always_inline)) void nv_png_box(
		const unsigned char *src, size_t stride, size_t cols,
		size_t rows, int channels, unsigned char *out) {
	unsigned r = 0, g = 0, b = 0, a = 0;
	for (size_t y = 0; y < rows; ++y) {
		const unsigned char *p = src + y * stride;
		switch (channels) {
		case 1:
			for (size_t i = 0; i < cols; ++i)
				r += p[i];
			break;
		case 2:
			for (size_t i = 0; i < cols; ++i, p += 2) {
				r += (p[0] * p[1] + 127) / 255;
				a += p[1];
			}
			break;
		case 3:
			for (size_t i = 0; i < cols; ++i, p += 3) {
				r += p[0];
				g += p[1];
				b += p[2];
			}
			break;
		case 4:
			for (size_t i = 0; i < cols; ++i, p += 4) {
				r += (p[0] * p[3] + 127) / 255;
				g += (p[1] * p[3] + 127) / 255;
				b += (p[2] * p[3] + 127) / 255;
				a += p[3];
			}
			break;
		}
	}
	const unsigned n = (unsigned)(rows * cols);
	out[0] = (r + n/2) / n;
	out[1] = channels <= 2 ? out[0] : (g + n/2) / n;
	out[2] = channels <= 2 ? out[0] : (b + n/2) / n;
	out[3] = channels & 1 ? 255 : (a + n/2) / n;
}

// Dispatch by channel count once per group of rows. Constant 2x2 and
// 4x4 blocks let the compiler unroll the sums and replace each divide.
static inline __attribute__((always_inline)) void nv_png_blocks(
		const unsigned char *restrict src, size_t stride, size_t width,
		int channels, size_t d, unsigned char *restrict out) {
	if (d == 2) {
		for (size_t x = 0; x < width; x += 2, out += 4)
			nv_png_box(src + x * channels, stride, 2, 2, channels, out);
	} else {
		for (size_t x = 0; x < width; x += 4, out += 4)
			nv_png_box(src + x * channels, stride, 4, 4, channels, out);
	}
}

static void nv_png_reduce_row(const unsigned char *src, size_t stride, size_t width,
		size_t rows, int channels, size_t d, unsigned char *out) {
	size_t x = 0;
	if ((d == 2 || d == 4) && rows == d) {
		x = width - width % d;
		switch (channels) {
		case 1: nv_png_blocks(src, stride, x, 1, d, out); break;
		case 2: nv_png_blocks(src, stride, x, 2, d, out); break;
#if defined(__aarch64__) && defined(__ARM_NEON)
		case 3:
		case 4:
			x = width - width % (8 * d);
			nv_png_color_blocks(src, stride, x, channels, d, out);
			break;
#else
		case 3: nv_png_blocks(src, stride, x, 3, d, out); break;
#if defined(__SSE2__)
		case 4:
			x = width - width % (4 * d);
			nv_png_rgba_blocks(src, stride, x, d, out);
			break;
#else
		case 4: nv_png_blocks(src, stride, x, 4, d, out); break;
#endif
#endif
		}
		out += (x / d) * 4;
	}
	for (; x < width; x += d, out += 4) {
		const size_t cols = width - x < d ? width - x : d;
		nv_png_box(src + x * channels, stride, cols, rows, channels, out);
	}
}

// At full size, inflate at the END of the allocation and emit dense RGBA at the START.
// For 1-3 channels, each inflated row (including its filter byte) fits in
// the output stride. The source is farthest ahead on the first row. Even
// on the last row the gap is (4-channels)*width, enough to expand pixels
// from left to right. For RGBA, skipping each filter byte increases the
// gap by one byte per row. Neither layout overwrites a future row.
static int nv_png_fastpath_decode(
	const unsigned char *idat, size_t idat_len,
	unsigned char *raw, size_t raw_capacity,
	unsigned char *dst, size_t dst_capacity,
	int width, int height, int channels, size_t divisor) {
	if (width <= 0 || height <= 0 || channels < 1 || channels > 4 ||
	    (size_t)width > (SIZE_MAX - 1) / 4 || divisor == 0 || divisor > 16)
		return 1;

	const size_t row_bytes = (size_t)width * channels;
	const size_t raw_stride = row_bytes + 1;
	const size_t dst_stride = (1 + ((size_t)width - 1) / divisor) * 4;
	const size_t dst_rows = 1 + ((size_t)height - 1) / divisor;
	if (raw_capacity / (size_t)height < raw_stride || dst_capacity / dst_rows < dst_stride)
		return 2;
	const size_t raw_len = raw_stride * (size_t)height;
	raw += raw_capacity - raw_len;

	struct libdeflate_decompressor *d = libdeflate_alloc_decompressor();
	if (d == NULL) {
		return 4;
	}

	size_t actual = 0;
	enum libdeflate_result result = libdeflate_zlib_decompress(d, idat, idat_len, raw, raw_len, &actual);
	libdeflate_free_decompressor(d);
	if (result != LIBDEFLATE_SUCCESS || actual != raw_len) {
		return 5;
	}

	unsigned char *prev_row = NULL; // unfiltered previous row; NULL before row 0
	for (int y = 0; y < height; y++) {
		unsigned char *filter_byte = raw + (size_t)y * raw_stride;
		unsigned char filter = filter_byte[0];
		unsigned char *cur = filter_byte + 1;

		if (nv_png_unfilter(cur, prev_row, row_bytes, channels, filter))
			return 6;

		// Unfilter needs the original color components from the previous
		// row. Expand and premultiply that row only after its last use.
		if (divisor > 1) {
			size_t row = (size_t)y / divisor;
			size_t first = row * divisor;
			size_t rows = (size_t)y + 1 - first;
			if (rows == divisor || y + 1 == height)
				nv_png_reduce_row(raw + first * raw_stride + 1, raw_stride, width,
				                  rows, channels, divisor, dst + row * dst_stride);
		} else if (prev_row) {
			nv_png_expand_row(prev_row, dst + (size_t)(y - 1) * dst_stride, width, channels);
		}
		prev_row = cur;
	}
	if (divisor == 1)
		nv_png_expand_row(prev_row, dst + (size_t)(height - 1) * dst_stride, width, channels);

	return 0;
}
*/
import "C"

import (
	"image"
	"math"
	"sync"
	"unsafe"
	"weak"
)

// Up to two simultaneous decodes can reuse scratch within a shared byte
// limit per kind. A GC between pages can reclaim all idle buffers.
// Single-IDAT images and full-size output skip their respective slots.
type pngBufferSlot struct {
	limit int
	mu    sync.Mutex
	free  [2]weak.Pointer[[]byte]
}

var (
	pngJoined = pngBufferSlot{limit: 8 << 20}
	pngRows   = pngBufferSlot{limit: maxPNGRowBytes}
)

// Remove the buffer before releasing the lock. Concurrent workers can
// decode independently. Callers must overwrite all n bytes before use.
func (s *pngBufferSlot) take(n int) *[]byte {
	if n <= s.limit {
		s.mu.Lock()
		var buf *[]byte
		best := 0
		for i, ref := range s.free {
			if p := ref.Value(); p != nil && cap(*p) >= n && (buf == nil || cap(*p) < cap(*buf)) {
				buf, best = p, i
			}
		}
		if buf != nil {
			s.free[best] = weak.Pointer[[]byte]{}
		}
		s.mu.Unlock()
		if buf != nil {
			*buf = (*buf)[:n]
			return buf
		}
	}
	buf := make([]byte, n)
	return &buf
}

func (s *pngBufferSlot) put(buf *[]byte) {
	if cap(*buf) > s.limit {
		return
	}
	free := [2]weak.Pointer[[]byte]{weak.Make(buf)}
	s.mu.Lock()
	for _, ref := range s.free {
		if other := ref.Value(); other != nil && cap(*other) <= s.limit-cap(*buf) {
			free[1] = ref
			break
		}
	}
	s.free = free
	s.mu.Unlock()
}

// The fast path supports non-interlaced 8-bit grayscale, RGB, grayscale
// with alpha and RGBA. Leave unsupported input or codec errors to the
// platform decoder. The returned image always has a tightly packed stride.
func decodeNativePNGFastPath(data []byte, hint Hint) (image.Image, Info, bool) {
	var joined *[]byte
	fp, ok := parsePNGFastPathInto(data, func(n int) []byte {
		joined = pngJoined.take(n)
		return *joined
	})
	if joined != nil {
		defer pngJoined.put(joined)
	}
	if !ok {
		return nil, Info{}, false
	}
	size, ok := pngBufferSize(fp.width, fp.height, fp.channels)
	if !ok {
		return nil, Info{}, false
	}
	d := displayDivisor(fp.width, fp.height, hint, 16)
	w, h := 1+(fp.width-1)/d, 1+(fp.height-1)/d
	var raw, buf []byte
	if d == 1 {
		raw = make([]byte, size)
		buf = raw[:w*h*4]
	} else {
		// libdeflate needs all filtered rows. Keep the smaller output
		// separate so it does not retain that workspace in the cache.
		rows := pngRows.take((fp.width*fp.channels + 1) * fp.height)
		defer pngRows.put(rows)
		raw = *rows
		buf = make([]byte, w*h*4)
	}
	status := C.nv_png_fastpath_decode(
		(*C.uchar)(unsafe.Pointer(&fp.idat[0])), C.size_t(len(fp.idat)),
		(*C.uchar)(unsafe.Pointer(&raw[0])), C.size_t(len(raw)),
		(*C.uchar)(unsafe.Pointer(&buf[0])), C.size_t(len(buf)),
		C.int(fp.width), C.int(fp.height), C.int(fp.channels), C.size_t(d))
	if status != 0 {
		return nil, Info{}, false
	}
	img := imageFromRGBABuffer(buf, w, h)
	return img, Info{Width: w, Height: h, SourceWidth: fp.width, SourceHeight: fp.height, Reduced: d != 1}, true
}

func pngBufferSize(w, h, channels int) (int, bool) {
	if w <= 0 || h <= 0 || w > math.MaxInt32 || h > math.MaxInt32 ||
		channels < 1 || channels > 4 || w > (math.MaxInt-1)/4 {
		return 0, false
	}
	stride := max(4*w, channels*w+1)
	if h > math.MaxInt/stride {
		return 0, false
	}
	return h * stride, true
}
