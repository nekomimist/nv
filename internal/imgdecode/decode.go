package imgdecode

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

var errNativeUnavailable = errors.New("native decoder unavailable")
var errImageTooLarge = errors.New("image exceeds decoder limits")

// Hint expresses the largest size the caller needs. A zero field means "no
// limit" -- decode at full resolution on that axis.
type Hint struct {
	MaxWidth  int
	MaxHeight int
	// MaxRGBABytes is a hard per-image limit on the pixel count expressed
	// as packed RGBA. It applies to the actual decode size, including a
	// registered decoder's full-size fallback. JPEG XL and PNG check the
	// full canvas even when reducing the output. Zero disables the limit.
	MaxRGBABytes int64
	// FastJPEG allows WIC to favor decoder speed over antialiasing on
	// reductions. It never changes the requested dimensions.
	FastJPEG bool
	// DisplayRGBA lets a decoder discard hidden colors and high bit depth
	// to write premultiplied, 8-bit RGBA directly for the viewer.
	DisplayRGBA bool
}

func (hint Hint) checkRGBA(w, h int) error {
	limit := hint.MaxRGBABytes
	if limit <= 0 {
		limit = math.MaxInt
	}
	if w <= 0 || h <= 0 || int64(h) > limit/4/int64(w) {
		return fmt.Errorf("%w: %dx%d RGBA (limit %d bytes)", errImageTooLarge, w, h, limit)
	}
	return nil
}

// Info describes what a scaled decode actually produced.
type Info struct {
	Width, Height             int  // dimensions actually produced
	SourceWidth, SourceHeight int  // full/native dimensions of the source
	Reduced                   bool // true when Width/Height < Source*
}

// ContainTarget resolves hint -- the box the decoded image will be
// displayed in -- to the smallest size a decoder must produce so that the
// image fits entirely inside that box on both axes ("contain"/fit-inside
// scaling), preserving the source's aspect ratio. This is deliberately not
// "cover" scaling: covering both axes of a box whose aspect ratio doesn't
// match the source's would over-decode the axis that isn't the visual
// bottleneck (e.g. a tall portrait image bound for a wide landscape box
// only needs to be decoded as wide as it will actually be drawn, not as
// wide as the box).
//
// A zero (or negative) Hint field means "unconstrained" on that axis --
// matching Hint's documented zero-value semantics -- so Hint{} always
// yields (srcW, srcH) unchanged, and a single populated field expresses
// fit-width ({MaxWidth: W}) or fit-height ({MaxHeight: H}) alone. The
// result never exceeds (srcW, srcH) on either axis (this function only
// ever asks a decoder to shrink, never to enlarge) and is never below 1 on
// either axis, even for extreme aspect ratios.
//
// Each backend is responsible for rounding this ideal target *up* to
// whatever concrete size its codec can actually produce (e.g. the nearest
// libjpeg-turbo DCT scaling factor, or the nearest WIC power-of-two
// division) -- ContainTarget only computes the shared "contain" math, not
// that codec-specific step.
//
// All arithmetic is integer cross-multiplication (no floating point), so
// results are exact regardless of image size; products are computed in
// int64 so a very large source (tens of thousands of pixels per side)
// cannot silently overflow.
func ContainTarget(srcW, srcH int, hint Hint) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return srcW, srcH
	}

	hasW := hint.MaxWidth > 0
	hasH := hint.MaxHeight > 0
	if !hasW && !hasH {
		return srcW, srcH
	}

	sw, sh := int64(srcW), int64(srcH)
	hw, hh := int64(hint.MaxWidth), int64(hint.MaxHeight)

	switch {
	case hasW && !hasH:
		if hw >= sw {
			return srcW, srcH
		}
		return int(hw), clampDim(ceilDiv(sh*hw, sw))
	case !hasW && hasH:
		if hh >= sh {
			return srcW, srcH
		}
		return clampDim(ceilDiv(sw*hh, sh)), int(hh)
	default: // hasW && hasH
		if hw >= sw && hh >= sh {
			return srcW, srcH
		}
		// Pick the binding (smaller-scale) axis without floating point:
		// scale_w = hw/sw, scale_h = hh/sh, and scale_w <= scale_h iff
		// hw*sh <= hh*sw (cross-multiplication; valid since sw, sh > 0).
		if hw*sh <= hh*sw {
			return int(hw), clampDim(ceilDiv(sh*hw, sw))
		}
		return clampDim(ceilDiv(sw*hh, sh)), int(hh)
	}
}

// ceilDiv returns ceil(a/b) for positive a and b, computed without
// floating point.
func ceilDiv(a, b int64) int64 {
	return (a + b - 1) / b
}

// clampDim converts v to int, clamping up to 1 so ContainTarget can never
// report a zero or negative dimension.
func clampDim(v int64) int {
	if v < 1 {
		return 1
	}
	return int(v)
}

// DecodeFile decodes an image from a filesystem path at full resolution.
func DecodeFile(path string) (image.Image, error) {
	img, _, err := DecodeFileScaled(path, Hint{})
	return img, err
}

// CanStreamFile reports whether DecodeFileScaled can pass an open file
// directly to a Go decoder. Byte-based callers can otherwise reuse an
// input buffer for the same work.
func (hint Hint) CanStreamFile() bool {
	return !nativeEnabled() && hint.MaxRGBABytes <= 0
}

// DecodeFileScaled decodes an image from a filesystem path, using hint to
// request a reduced-resolution decode where the underlying decoder supports
// it. Callers that do not need Info can use DecodeFile instead.
func DecodeFileScaled(path string, hint Hint) (image.Image, Info, error) {
	if hint.CanStreamFile() {
		f, err := os.Open(path)
		if err != nil {
			return nil, Info{}, err
		}
		defer func() { _ = f.Close() }() // Read-only, no writes to flush.

		img, _, err := image.Decode(f)
		if err != nil {
			return nil, Info{}, err
		}
		return img, infoFromImage(img), nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, Info{}, err
	}
	return DecodeBytesScaled(data, path, hint)
}

// DecodeBytes decodes an image from memory at full resolution.
func DecodeBytes(data []byte, origin string) (image.Image, error) {
	img, _, err := DecodeBytesScaled(data, origin, Hint{})
	return img, err
}

// DecodeBytesScaled decodes an image from memory. Native JPEG and WebP
// decoders can decode at reduced resolution. The libjxl and libdeflate PNG
// paths can reduce their output during row processing. Registered Go
// decoders produce full-size images.
func DecodeBytesScaled(data []byte, origin string, hint Hint) (image.Image, Info, error) {
	return DecodeBytesIf(data, origin, hint, nil)
}

// SourceFilter decides whether the original dimensions are useful to the
// caller. It must give the same answer if a fallback repeats the check.
type SourceFilter func(width, height int) bool

func (f SourceFilter) accepts(w, h int) bool {
	return f == nil || f(w, h)
}

func sourceOnly(w, h int) (image.Image, Info, error) {
	return nil, Info{SourceWidth: w, SourceHeight: h}, nil
}

// DecodeBytesIf checks accept as soon as the source dimensions are known.
// Rejection returns only those dimensions, with nil pixels and nil error.
// Native decoders stop before output allocation. A nil filter accepts
// every size.
func DecodeBytesIf(data []byte, origin string, hint Hint, accept SourceFilter) (image.Image, Info, error) {
	// The signature chooses the decoder. An archive member may have a
	// misleading extension, and normalizing a long path can allocate.
	if isJXLData(data) {
		// Pick one JPEG XL decoder per build. A failed large decode must
		// not cause another attempt with a second full-frame working set.
		return decodeJXL(data, hint, accept)
	}
	img, info, nativeErr := decodeNative(data, hint, accept)
	if nativeErr == nil {
		return img, info, nil
	}
	if errors.Is(nativeErr, errImageTooLarge) {
		return nil, Info{}, nativeErr
	}
	var checkFrame bool
	if hint.MaxRGBABytes > 0 || accept != nil {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, Info{}, fmt.Errorf("reading dimensions for %s: %w", origin, err)
		}
		// GIF's header describes the canvas. The first frame returned
		// by image.Decode can occupy only a subrectangle of that canvas.
		checkFrame = accept != nil && format == "gif"
		if !checkFrame && !accept.accepts(cfg.Width, cfg.Height) {
			return sourceOnly(cfg.Width, cfg.Height)
		}
		if err := hint.checkRGBA(cfg.Width, cfg.Height); err != nil {
			return nil, Info{}, err
		}
	}
	img, err := decodeRegistered(data)
	if err != nil {
		if nativeErr != errNativeUnavailable {
			return nil, Info{}, fmt.Errorf("native decode failed: %v; Go decode failed: %w", nativeErr, err)
		}
		return nil, Info{}, err
	}
	info = infoFromImage(img)
	if checkFrame && !accept(info.Width, info.Height) {
		return sourceOnly(info.Width, info.Height)
	}
	return img, info, nil
}

// infoFromImage builds the Info for a decode that ignored (or had no) scale
// hint: the produced image is always the full source resolution.
func infoFromImage(img image.Image) Info {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	return Info{Width: w, Height: h, SourceWidth: w, SourceHeight: h, Reduced: false}
}

func decodeRegistered(data []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return img, nil
}

func isPNGData(data []byte) bool {
	return len(data) >= 8 &&
		data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G' &&
		data[4] == '\r' && data[5] == '\n' && data[6] == 0x1a && data[7] == '\n'
}

func pngDimensions(data []byte) (int, int, bool) {
	if len(data) < 24 || !isPNGData(data) {
		return 0, 0, false
	}
	if string(data[12:16]) != "IHDR" {
		return 0, 0, false
	}
	width := binary.BigEndian.Uint32(data[16:20])
	height := binary.BigEndian.Uint32(data[20:24])
	maxInt := uint64(^uint(0) >> 1)
	if width == 0 || height == 0 || uint64(width) > maxInt || uint64(height) > maxInt {
		return 0, 0, false
	}
	return int(width), int(height), true
}

// HasJPEGSignature checks the start-of-image marker. It does not validate
// the frame header or guarantee that a decoder can read the entire image.
func HasJPEGSignature(data []byte) bool {
	return len(data) >= 2 && data[0] == 0xff && data[1] == 0xd8
}

func isJXLData(data []byte) bool {
	const container = "\x00\x00\x00\x0cJXL \x0d\x0a\x87\x0a"
	return len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a ||
		len(data) >= len(container) && string(data[:len(container)]) == container
}

// isWebPData reports whether data starts with a RIFF/WEBP container header:
// bytes 0-3 "RIFF", bytes 8-11 "WEBP" (bytes 4-7 are the RIFF chunk size,
// which this check does not need to validate).
func isWebPData(data []byte) bool {
	return len(data) >= 12 &&
		data[0] == 'R' && data[1] == 'I' && data[2] == 'F' && data[3] == 'F' &&
		data[8] == 'W' && data[9] == 'E' && data[10] == 'B' && data[11] == 'P'
}
