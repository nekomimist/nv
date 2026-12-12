package viewer

import (
	"bytes"
	"image"
	"image/draw"
	"testing"
)

func samplePixels(kind string, rect image.Rectangle) (image.Image, []byte) {
	var im image.Image
	var pixels []byte
	switch kind {
	case "NRGBA", "Opaque":
		p := image.NewNRGBA(rect)
		im, pixels = p, p.Pix
	case "NRGBA64":
		p := image.NewNRGBA64(rect)
		im, pixels = p, p.Pix
	case "RGBA64":
		p := image.NewRGBA64(rect)
		im, pixels = p, p.Pix
	}
	for i := range pixels {
		pixels[i] = byte(31*i + 17*(i>>8) + (i >> 16))
	}
	if kind == "NRGBA" || kind == "Opaque" {
		// All 65,536 color/alpha combinations on a 256x256 image.
		for i := 0; i < len(pixels); i += 4 {
			pixels[i], pixels[i+3] = byte(i>>2), byte(i>>10)
			if kind == "Opaque" {
				pixels[i+3] = 255
			}
		}
	} else {
		for i := 0; i < len(pixels); i += 8 {
			pixels[i+6], pixels[i+7] = byte(i>>11), byte(i>>3)
		}
	}
	return im, pixels
}

func TestTakeImageMatchesDraw(t *testing.T) {
	rect := image.Rect(-13, 1, 243, 257)
	for _, kind := range []string{"Opaque", "NRGBA", "NRGBA64", "RGBA64"} {
		t.Run(kind, func(t *testing.T) {
			im, buf := samplePixels(kind, rect)
			want := image.NewRGBA(rect)
			draw.Draw(want, rect, im, rect.Min, draw.Src)
			f := Frame{Pixels: im}
			got := f.page()
			if f.Pixels != nil || got.Pixels.Bounds() != rect || got.Pixels.Stride != want.Stride ||
				&got.Pixels.Pix[0] != &buf[0] || got.bytes() != int64(cap(buf)) {
				t.Fatal("wrong ownership, allocation size or layout")
			}
			if !bytes.Equal(got.Pixels.Pix, want.Pix) {
				t.Fatal("differs from image/draw")
			}
		})
	}
}

func TestTakeImageOtherLayouts(t *testing.T) {
	rgba := image.NewRGBA(image.Rect(0, 0, 2, 3))
	owned := Frame{Pixels: rgba}
	if owned.TakeImage() != rgba || owned.Pixels != nil {
		t.Fatal("copied packed RGBA")
	}
	parent := image.NewNRGBA(image.Rect(0, 0, 8, 5))
	for i := range parent.Pix {
		parent.Pix[i] = 127
	}
	before := bytes.Clone(parent.Pix)
	view := parent.SubImage(image.Rect(2, 1, 7, 4))
	f := Frame{Pixels: view}
	got := f.page()
	if !bytes.Equal(before, parent.Pix) || got.Pixels.Bounds().Size() != image.Pt(5, 3) || got.Pixels.Stride != 20 {
		t.Fatal("modified parent or failed to pack strided view")
	}
}

func BenchmarkPreparePixels(b *testing.B) {
	rect := image.Rect(0, 0, 2048, 2048)
	for _, kind := range []string{"Opaque", "NRGBA", "NRGBA64", "RGBA64"} {
		b.Run(kind, func(b *testing.B) {
			im, buf := samplePixels(kind, rect)
			original := bytes.Clone(buf)
			for _, method := range []string{"draw", "take"} {
				b.Run(method, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						b.StopTimer()
						copy(buf, original)
						b.StartTimer()
						var pixel *image.RGBA
						if method == "draw" {
							pixel = image.NewRGBA(rect)
							draw.Draw(pixel, rect, im, rect.Min, draw.Src)
						} else {
							f := Frame{Pixels: im}
							pixel = f.page().Pixels
						}
						if pixel.Stride != rect.Dx()*4 {
							b.Fatal("unexpected stride")
						}
					}
				})
			}
		})
	}
}
