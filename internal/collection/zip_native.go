//go:build cgo && native_decode && (windows || linux)

package collection

/*
#cgo linux pkg-config: libdeflate
#cgo windows,amd64 CFLAGS: -I${SRCDIR}/../../third_party/mingw/include
#cgo windows,amd64 LDFLAGS: -L${SRCDIR}/../../third_party/mingw/lib -ldeflate
#cgo windows,arm64 CFLAGS: -I${SRCDIR}/../../third_party/zig-arm64/include
#cgo windows,arm64 LDFLAGS: -L${SRCDIR}/../../third_party/zig-arm64/lib -ldeflate
#include <libdeflate.h>

// Passing NULL for the result length requires an exact output size.
static int nv_zip_inflate(void *out, size_t size, void *in, size_t compressed) {
	struct libdeflate_decompressor *d = libdeflate_alloc_decompressor();
	if (!d) return -1;
	enum libdeflate_result result = libdeflate_deflate_decompress(d, in, compressed, out, size, NULL);
	libdeflate_free_decompressor(d);
	return (int)result;
}
*/
import "C"

import (
	"archive/zip"
	"encoding/binary"
	"io"
	"strings"
	"unsafe"
)

const (
	minNativeZIP  = 64 << 10
	zipDescriptor = 1 << 3
)

// readNativeZIP uses the same libdeflate as PNG for DEFLATE and IEEE CRC.
// The caller has checked the output limit. Return nil, nil for the standard
// reader when the entry needs unsupported features or a larger work area.
func (h *zipArchiveHandle) readNativeZIP(f *zip.File, dst []byte) ([]byte, error) {
	size, compressed := f.UncompressedSize64, f.CompressedSize64
	if size < minNativeZIP || size > maxBufferedInput || compressed == 0 || compressed > maxBufferedInput ||
		f.CRC32 == 0 || strings.HasSuffix(f.Name, "/") {
		return nil, nil
	}
	const allowed = zipDescriptor | 1<<11 // data descriptor and UTF-8 names
	space := size
	switch f.Method {
	case zip.Store:
		if f.Flags&^allowed != 0 || compressed != size {
			return nil, nil
		}
	case zip.Deflate:
		const level = 3 << 1
		space += compressed
		if f.Flags&^(allowed|level) != 0 || space > maxBufferedInput {
			return nil, nil
		}
	default:
		return nil, nil
	}

	// DataOffset validates the local header and includes any archive prefix.
	offset, err := f.DataOffset()
	if err != nil {
		return nil, err
	}
	if offset < 0 || offset > h.version.Size || int64(compressed) > h.version.Size-offset {
		return nil, io.ErrUnexpectedEOF
	}
	if f.Flags&zipDescriptor != 0 {
		if err := verifyZIPDescriptor(h.file, offset+int64(compressed), f.CRC32); err != nil {
			return nil, err
		}
	}
	if uint64(cap(dst)) < space {
		dst = make([]byte, space)
	}
	// Stored entries read into the final buffer. DEFLATE reads into a
	// disjoint tail of the same allocation, reusable on the next borrow.
	out := dst[:size]
	in := dst[space-compressed : space]
	if _, err := h.file.ReadAt(in, offset); err != nil {
		return nil, err
	}
	p := unsafe.Pointer(unsafe.SliceData(out))
	if f.Method == zip.Deflate {
		status := C.nv_zip_inflate(p, C.size_t(size), unsafe.Pointer(unsafe.SliceData(in)), C.size_t(compressed))
		if status < 0 {
			return nil, nil
		}
		if status != 0 {
			return nil, zip.ErrFormat
		}
	}
	if uint32(C.libdeflate_crc32(0, p, C.size_t(size))) != f.CRC32 {
		return nil, zip.ErrChecksum
	}
	return out, nil
}

// Like archive/zip, support descriptors with or without a signature and
// use the central directory for sizes, including ZIP64. Check both the
// descriptor's CRC and the actual payload's CRC against that directory.
func verifyZIPDescriptor(r io.ReaderAt, offset int64, want uint32) error {
	var buf [16]byte
	n, err := r.ReadAt(buf[:], offset)
	if err != nil && err != io.EOF {
		return err
	}
	start := 0
	if binary.LittleEndian.Uint32(buf[:]) == 0x08074b50 {
		start = 4
	}
	if n < start+12 {
		return io.ErrUnexpectedEOF
	}
	if binary.LittleEndian.Uint32(buf[start:]) != want {
		return zip.ErrChecksum
	}
	return nil
}
