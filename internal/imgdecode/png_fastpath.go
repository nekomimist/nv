package imgdecode

import (
	"encoding/binary"
	"hash/crc32"
	"math"
)

// pngFastPathInfo is what the libdeflate-backed PNG fast path
// (native_png_fastpath.go, build-tagged cgo && native_decode && (linux ||
// windows)) needs to decode an eligible PNG: dimensions, the channel count
// implied by its color type, and the IDAT payload ready to hand to
// libdeflate's whole-buffer zlib decompressor.
type pngFastPathInfo struct {
	width, height int
	colorType     int    // 0 (gray), 2 (RGB), 4 (gray+alpha), or 6 (RGBA)
	channels      int    // 1, 3, 2, or 4, matching colorType above
	idat          []byte // concatenated IDAT payload; aliases data with no
	// copy when there was exactly one IDAT chunk
}

const maxPNGRowBytes = 32 << 20

func pngFastPathHeader(data []byte) (pngFastPathInfo, int, bool) {
	if !isPNGData(data) {
		return pngFastPathInfo{}, 0, false
	}

	_, typ, ihdr, next, ok := readPNGChunk(data, 8)
	if !ok || typ != pngChunkIHDR || len(ihdr) != 13 {
		return pngFastPathInfo{}, 0, false
	}

	// Validate the dimensions' checksum before using them for allocation.
	if crc32.ChecksumIEEE(data[12:next-4]) != binary.BigEndian.Uint32(data[next-4:next]) {
		return pngFastPathInfo{}, 0, false
	}
	width := binary.BigEndian.Uint32(ihdr[0:4])
	height := binary.BigEndian.Uint32(ihdr[4:8])
	bitDepth := ihdr[8]
	colorType := ihdr[9]
	interlace := ihdr[12]

	channels, okColor := pngFastPathChannels(colorType)
	if bitDepth != 8 || !okColor || ihdr[10] != 0 || ihdr[11] != 0 || interlace != 0 {
		return pngFastPathInfo{}, 0, false
	}
	if width == 0 || height == 0 || width > math.MaxInt32 || height > math.MaxInt32 {
		return pngFastPathInfo{}, 0, false
	}

	return pngFastPathInfo{
		width: int(width), height: int(height),
		colorType: int(colorType), channels: channels,
	}, next, true
}

// FitsPairedPNGRows checks the shared scratch budget for two staged inputs.
// Only PNG uses this space. Count every filter byte as well as the samples.
// The full decoder still validates the chunks after IHDR.
func FitsPairedPNGRows(first, second []byte) bool {
	left := int64(maxPNGRowBytes)
	for _, data := range [...][]byte{first, second} {
		if !isPNGData(data) {
			continue
		}
		h, _, ok := pngFastPathHeader(data)
		if !ok {
			return false
		}
		stride := int64(h.width)*int64(h.channels) + 1
		if stride > left/int64(h.height) {
			return false
		}
		left -= stride * int64(h.height)
	}
	return true
}

// parsePNGFastPathInto walks data's PNG chunk stream in pure Go -- no cgo, no
// decompression, just byte parsing -- and reports whether the libdeflate
// fast path can handle it. It accepts only the common case the fast path
// implements: 8-bit depth, color type 0/2/4/6, no interlacing, no tRNS
// chunk (colour-key transparency needs extra handling that types 4/6 can't
// even carry), and at least one IDAT chunk. Anything else -- including any
// malformed or truncated chunk stream -- reports ok == false so the caller
// falls back to the libpng path; this function never panics and never
// reads outside data's bounds.
// The IDAT payload borrows either data or space from alloc until decoding finishes.
func parsePNGFastPathInto(data []byte, alloc func(int) []byte) (info pngFastPathInfo, ok bool) {
	info, start, ok := pngFastPathHeader(data)
	if !ok {
		return pngFastPathInfo{}, false
	}

	// Count bytes without allocating an unbounded list of slice headers.
	// Multiple IDATs need one contiguous input for libdeflate. Revisit
	// just the chunk headers to copy each nonempty payload once.
	var idat []byte
	total := 0
	for off := start; ; {
		_, typ, part, next, ok := readPNGChunk(data, off)
		if !ok {
			return pngFastPathInfo{}, false
		}
		switch typ {
		case pngChunkIDAT:
			if total == 0 {
				idat = part
			}
			total += len(part)
		case pngChunkTRNS:
			return pngFastPathInfo{}, false
		case pngChunkIEND:
			if total == 0 || len(part) != 0 {
				return pngFastPathInfo{}, false
			}
			if total != len(idat) {
				idat = alloc(total)[:0]
				for pos := start; pos < off; {
					_, kind, chunk, end, ok := readPNGChunk(data, pos)
					if !ok {
						return pngFastPathInfo{}, false
					}
					if kind == pngChunkIDAT {
						idat = append(idat, chunk...)
					}
					pos = end
				}
			}
			info.idat = idat
			return info, true
		}
		off = next
	}
}

// pngFastPathChannels maps a PNG color type to the fast path's bytes-per-
// pixel-at-8-bit channel count, reporting ok == false for any color type
// the fast path does not handle (3 == palette, or any reserved value).
func pngFastPathChannels(colorType byte) (channels int, ok bool) {
	switch colorType {
	case 0: // gray
		return 1, true
	case 2: // RGB
		return 3, true
	case 4: // gray+alpha
		return 2, true
	case 6: // RGBA
		return 4, true
	default:
		return 0, false
	}
}

// pngChunkType is a PNG chunk's 4-byte type name, kept as a fixed-size,
// directly comparable array rather than a string: readPNGChunk is called
// once per chunk, and some real PNGs split their image data across well
// over a hundred IDAT chunks (schrenshot.png, one of this package's own
// test fixtures, has 124), so converting the type field to a string on
// every call would be a per-chunk heap allocation for no benefit here --
// nothing needs a string, every use is a comparison against a known type.
type pngChunkType [4]byte

var (
	pngChunkIHDR = pngChunkType{'I', 'H', 'D', 'R'}
	pngChunkIDAT = pngChunkType{'I', 'D', 'A', 'T'}
	pngChunkIEND = pngChunkType{'I', 'E', 'N', 'D'}
	pngChunkTRNS = pngChunkType{'t', 'R', 'N', 'S'}
)

// readPNGChunk reads one PNG chunk starting at off (the offset of its
// 4-byte length field) within data. It returns the chunk's declared
// length, its 4-byte type, its data slice (referencing data directly, no
// copy), the offset of the following chunk, and ok == false for anything
// that would require reading outside data's bounds -- a truncated length
// field, a declared length longer than the remaining bytes, or a
// missing/truncated CRC. It never reads or returns a slice past len(data).
func readPNGChunk(data []byte, off int) (length uint32, typ pngChunkType, chunkData []byte, next int, ok bool) {
	if off < 0 || off > len(data)-12 {
		return 0, pngChunkType{}, nil, 0, false
	}
	length = binary.BigEndian.Uint32(data[off : off+4])
	typ = pngChunkType(data[off+4 : off+8])
	dataStart := off + 8
	if uint64(length) > uint64(len(data)-dataStart-4) {
		return 0, pngChunkType{}, nil, 0, false
	}
	dataEnd := dataStart + int(length)
	return length, typ, data[dataStart:dataEnd], dataEnd + 4, true
}
