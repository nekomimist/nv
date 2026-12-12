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

// Reads and writes may overlap. Read ahead of the write cursor, including
// within a pixel when a 1-byte filter gap separates the two cursors.
static inline void nv_png_expand_row(const unsigned char *cur, unsigned char *out, size_t width, int channels) {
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

// Inflate at the END of the allocation and emit dense RGBA at the START.
// For 1-3 channels, each inflated row (including its filter byte) fits in
// the output stride. The source is farthest ahead on the first row. Even
// on the last row the gap is (4-channels)*width, enough to expand pixels
// from left to right. For RGBA, skipping each filter byte increases the
// gap by one byte per row. Neither layout overwrites a future row.
static int nv_png_fastpath_decode(
	const unsigned char *idat, size_t idat_len,
	unsigned char *dst, size_t capacity,
	int width, int height, int channels) {
	if (width <= 0 || height <= 0 || channels < 1 || channels > 4 ||
	    (size_t)width > (SIZE_MAX - 1) / 4)
		return 1;

	const size_t row_bytes = (size_t)width * channels;
	const size_t raw_stride = row_bytes + 1;
	const size_t dst_stride = (size_t)width * 4;
	if (capacity / (size_t)height < raw_stride || capacity / (size_t)height < dst_stride)
		return 2;
	const size_t raw_len = raw_stride * (size_t)height;
	unsigned char *raw = dst + (capacity - raw_len);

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

		switch (filter) {
		case 0: // None
			break;
		case 1: // Sub
			for (size_t x = 0; x < row_bytes; x++) {
				unsigned char a = (x >= (size_t)channels) ? cur[x - channels] : 0;
				cur[x] = (unsigned char)(cur[x] + a);
			}
			break;
		case 2: // Up
			for (size_t x = 0; x < row_bytes; x++) {
				unsigned char b = prev_row ? prev_row[x] : 0;
				cur[x] = (unsigned char)(cur[x] + b);
			}
			break;
		case 3: // Average, computed on the already-unfiltered a/b
			for (size_t x = 0; x < row_bytes; x++) {
				unsigned int a = (x >= (size_t)channels) ? cur[x - channels] : 0;
				unsigned int b = prev_row ? prev_row[x] : 0;
				cur[x] = (unsigned char)(cur[x] + (unsigned char)((a + b) / 2));
			}
			break;
		case 4: // Paeth
			for (size_t x = 0; x < row_bytes; x++) {
				int a = (x >= (size_t)channels) ? cur[x - channels] : 0;
				int b = prev_row ? prev_row[x] : 0;
				int c = (prev_row && x >= (size_t)channels) ? prev_row[x - channels] : 0;
				int p = a + b - c;
				int pa = p > a ? p - a : a - p;
				int pb = p > b ? p - b : b - p;
				int pc = p > c ? p - c : c - p;
				int pred = (pa <= pb && pa <= pc) ? a : (pb <= pc ? b : c);
				cur[x] = (unsigned char)(cur[x] + pred);
			}
			break;
		default:
			return 6;
		}

		// Unfilter needs the original color components from the previous
		// row. Expand and premultiply that row only after its last use.
		if (prev_row)
			nv_png_expand_row(prev_row, dst + (size_t)(y - 1) * dst_stride, width, channels);
		prev_row = cur;
	}
	nv_png_expand_row(prev_row, dst + (size_t)(height - 1) * dst_stride, width, channels);

	return 0;
}
*/
import "C"

import (
	"image"
	"math"
	"unsafe"
)

// The fast path supports non-interlaced 8-bit grayscale, RGB, grayscale
// with alpha and RGBA. Leave unsupported input or codec errors to the
// platform decoder. The returned image always has a tightly packed stride.
func decodeNativePNGFastPath(data []byte) (image.Image, Info, bool) {
	fp, ok := parsePNGFastPath(data)
	if !ok {
		return nil, Info{}, false
	}
	size, ok := pngBufferSize(fp.width, fp.height, fp.channels)
	if !ok {
		return nil, Info{}, false
	}
	buf := make([]byte, size)
	status := C.nv_png_fastpath_decode(
		(*C.uchar)(unsafe.Pointer(&fp.idat[0])), C.size_t(len(fp.idat)),
		(*C.uchar)(unsafe.Pointer(&buf[0])), C.size_t(len(buf)),
		C.int(fp.width), C.int(fp.height), C.int(fp.channels))
	if status != 0 {
		return nil, Info{}, false
	}
	img := imageFromRGBABuffer(buf[:fp.width*4*fp.height], fp.width, fp.height)
	return img, infoFromImage(img), true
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
