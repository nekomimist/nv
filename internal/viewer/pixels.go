package viewer

import (
	"encoding/binary"
	"image"
	"image/draw"
)

// TakeImage transfers ownership of a freshly decoded frame to the display
// path. Packed straight-alpha and 16-bit samples are converted in place.
// Callers must not share or reuse the source. Leave other layouts to the
// backend, which may be able to convert them one tile at a time.
func (f *Frame) TakeImage() image.Image {
	src := f.Pixels
	f.Pixels = nil
	var pixels []byte
	var rect image.Rectangle
	var stride, bpp int
	switch im := src.(type) {
	case *image.NRGBA:
		pixels, rect, stride, bpp = im.Pix, im.Rect, im.Stride, 4
	case *image.NRGBA64:
		pixels, rect, stride, bpp = im.Pix, im.Rect, im.Stride, 8
	case *image.RGBA64:
		pixels, rect, stride, bpp = im.Pix, im.Rect, im.Stride, 8
	default:
		return src
	}
	if rect.Empty() || stride != rect.Dx()*bpp || len(pixels) != rect.Dy()*stride {
		return src
	}
	if bpp == 4 {
		premultiply8(pixels)
	} else {
		_, straight := src.(*image.NRGBA64)
		pack16(pixels, straight)
		// Preserve capacity so the LRU charges the full backing allocation.
		pixels = pixels[:len(pixels)/2]
	}
	return &image.RGBA{Pix: pixels, Stride: rect.Dx() * 4, Rect: rect}
}

func premultiply8(buf []byte) {
	for len(buf) >= 4 {
		p := buf[:4:4]
		if p[3] != 255 {
			// Match image/draw.Src's 16-bit expansion and truncation.
			a := uint32(p[3]) * 0x101
			p[0] = uint8((uint32(p[0]) * a / 0xff) >> 8)
			p[1] = uint8((uint32(p[1]) * a / 0xff) >> 8)
			p[2] = uint8((uint32(p[2]) * a / 0xff) >> 8)
		}
		buf = buf[4:]
	}
}

// The write cursor advances half as fast as the read cursor. Read the
// entire first pixel before overwriting its high and low bytes.
func pack16(buf []byte, straight bool) {
	out := buf
	for len(buf) >= 8 {
		in := buf[:8:8]
		r, g, b, a := in[0], in[2], in[4], in[6]
		if straight && (a != 255 || in[7] != 255) {
			alpha := uint32(binary.BigEndian.Uint16(in[6:]))
			r = uint8((uint32(binary.BigEndian.Uint16(in[0:])) * alpha / 0xffff) >> 8)
			g = uint8((uint32(binary.BigEndian.Uint16(in[2:])) * alpha / 0xffff) >> 8)
			b = uint8((uint32(binary.BigEndian.Uint16(in[4:])) * alpha / 0xffff) >> 8)
		}
		out[0], out[1], out[2], out[3] = r, g, b, a
		out = out[4:]
		buf = buf[8:]
	}
}

func (f *Frame) page() Page {
	src := f.TakeImage()
	rgba, ok := src.(*image.RGBA)
	if !ok {
		b := src.Bounds()
		rgba = image.NewRGBA(image.Rectangle{Max: b.Size()})
		draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	}
	return Page{Pixels: rgba, Source: image.Pt(f.Info.SourceWidth, f.Info.SourceHeight)}
}
