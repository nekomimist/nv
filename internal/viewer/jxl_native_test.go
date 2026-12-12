//go:build cgo && native_decode && (windows || (linux && libjxl))

package viewer

import (
	"bytes"
	"encoding/hex"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/gen2brain/jxl"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

func jxlPage(t testing.TB, name string, w, h int) []byte {
	t.Helper()
	rect := image.Rect(0, 0, w, h)
	var src image.Image
	switch name {
	case "gray", "gray16":
		// The Go encoder expands grayscale to RGB. These are lossless
		// 5x3 single-channel samples encoded by libjxl 0.13, with
		// byte i = 29*i (mod 256) in big-endian sample order.
		raw := "ff0a1050101437020800010064004b188b15c209aa7790bd73344dd3298c994696dc852fbd3511"
		if name == "gray16" {
			raw = "ff0a1050fc00c58d08000100a0004b188b15420a701e90bb6a1a69e868e868e868e864f3fd48cec8bfdbee6eb4ba962bf638c09da666"
		}
		data, err := hex.DecodeString(raw)
		if err != nil {
			t.Fatal(err)
		}
		return data
	case "alpha", "lossy", "opaque":
		im := image.NewNRGBA(rect)
		for y := range h {
			for x := range w {
				a := uint8(y)
				if name == "opaque" {
					a = 255
				}
				im.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(x * y), B: 255, A: a})
			}
		}
		src = im
	case "deep", "opaque16":
		im := image.NewNRGBA64(rect)
		for y := range h {
			for x := range w {
				a := uint16(65535 - y*w - x)
				if name == "opaque16" {
					a = 65535
				}
				im.SetNRGBA64(x, y, color.NRGBA64{R: uint16(x*103 + y), G: uint16(47*y - x), B: 0xff03, A: a})
			}
		}
		src = im
	default:
		t.Fatal(name)
	}
	var buf bytes.Buffer
	if err := jxl.Encode(&buf, src, jxl.EncodeOptions{Lossless: name != "lossy", Quality: 85, Effort: 1, Threads: 1}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestJXLDisplayPixels(t *testing.T) {
	for _, name := range []string{"gray", "gray16", "opaque", "alpha", "lossy", "opaque16", "deep"} {
		t.Run(name, func(t *testing.T) {
			w, h := 257, 263
			if name == "gray" || name == "gray16" {
				w, h = 5, 3
			} else if name == "deep" {
				// Exercise parallel, partial scanlines.
				w, h = 1031, 521
			}
			data := jxlPage(t, name, w, h)
			path := filepath.Join(t.TempDir(), "page.jxl")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			src, info, err := imgdecode.DecodeBytesScaled(data, path, imgdecode.Hint{})
			if err != nil {
				t.Fatal(err)
			}
			full := Frame{Pixels: src, Info: info}
			want := full.page().Pixels
			cache := collection.NewArchiveCache()
			defer cache.CloseAll()
			got, err := Decode(cache, collection.ImagePath{Path: path}, imgdecode.Hint{}, func() bool { return true })
			if err != nil || got.Info != info {
				t.Fatalf("display metadata: %+v, %v, want %+v", got.Info, err, info)
			}
			out, ok := got.Pixels.(*image.RGBA)
			if !ok || out.Bounds() != want.Bounds() || out.Stride != 4*w || cap(out.Pix) != 4*w*h {
				t.Fatalf("expected a compact RGBA frame, got %T", got.Pixels)
			}
			for i, v := range want.Pix {
				if out.Pix[i] != v {
					t.Fatalf("byte %d: got %d, want %d", i, out.Pix[i], v)
				}
			}
		})
	}
}

// Include conversion and report the backing store charged to the LRU.
func BenchmarkJXLPage(b *testing.B) {
	for _, name := range []string{"opaque", "alpha", "deep"} {
		data := jxlPage(b, name, 2048, 1541)
		for _, mode := range []string{"convert", "direct"} {
			b.Run(name+"/"+mode, func(b *testing.B) {
				hint := imgdecode.Hint{DisplayRGBA: mode == "direct"}
				b.ReportAllocs()
				var size int64
				for b.Loop() {
					img, info, err := imgdecode.DecodeBytesScaled(data, "page.jxl", hint)
					if err != nil {
						b.Fatal(err)
					}
					f := Frame{Pixels: img, Info: info}
					size = f.page().bytes()
				}
				b.ReportMetric(float64(size)/(1<<20), "MiB/page")
			})
		}
	}
}
