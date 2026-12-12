//go:build cgo && native_decode && (linux || windows)

package imgdecode

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// Use independent, filtered bytes for every row. The standard decoder
// reconstructs the expected samples and exercises all predictor types.
func filteredPNG(t *testing.T, width, height int, kind byte) []byte {
	t.Helper()
	channels, _ := pngFastPathChannels(kind)
	row := make([]byte, width*channels+1)
	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	for y := range height {
		row[0] = byte(y % 5)
		for x := 1; x < len(row); x++ {
			row[x] = byte(x*13 + y*17 + x*y*7)
		}
		if _, err := z.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	payload := compressed.Bytes()
	mid := len(payload) / 2
	data := buildTestPNG(uint32(width), uint32(height), 8, kind, 0, []pngChunkSpec{
		{"IDAT", payload[:mid]}, {"IDAT", payload[mid:]},
	})
	return data
}

func TestPNGFastPathRows(t *testing.T) {
	for _, kind := range []byte{0, 2, 4, 6} {
		for _, size := range []image.Point{{1, 1}, {1, 257}, {2, 15}, {3, 2}, {7, 13}, {16, 32}, {63, 65}, {128, 1}, {1025, 17}} {
			t.Run(fmt.Sprintf("type%d_%dx%d", kind, size.X, size.Y), func(t *testing.T) {
				data := filteredPNG(t, size.X, size.Y, kind)
				original := bytes.Clone(data)
				expected, err := png.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				img, _, ok := decodeNativePNGFastPath(data)
				if !ok || !bytes.Equal(data, original) {
					t.Fatal("fast path failed or modified encoded input")
				}
				got := img.(*image.RGBA)
				if got.Bounds() != expected.Bounds() || got.Stride != size.X*4 || len(got.Pix) != size.X*size.Y*4 {
					t.Fatal("output must be dense RGBA")
				}
				for y := range size.Y {
					for x := range size.X {
						c := color.NRGBAModel.Convert(expected.At(x, y)).(color.NRGBA)
						premul := func(v uint8) uint8 { return uint8((int(v)*int(c.A) + 127) / 255) }
						want := color.RGBA{R: premul(c.R), G: premul(c.G), B: premul(c.B), A: c.A}
						if have := got.RGBAAt(x, y); have != want {
							t.Fatalf("pixel (%d,%d) got %v, want %v", x, y, have, want)
						}
					}
				}
			})
		}
	}
}

func BenchmarkPNGFastPath(b *testing.B) {
	for _, kind := range []string{"Gray", "RGB", "RGBA"} {
		b.Run(kind, func(b *testing.B) {
			img := syntheticImage(2048, 2048)
			var src image.Image = img
			switch kind {
			case "Gray":
				gray := image.NewGray(img.Bounds())
				for i := range gray.Pix {
					gray.Pix[i] = img.Pix[i*4]
				}
				src = gray
			case "RGB":
				for i := 3; i < len(img.Pix); i += 4 {
					img.Pix[i] = 255
				}
			}
			var out bytes.Buffer
			if err := png.Encode(&out, src); err != nil {
				b.Fatal(err)
			}
			data := out.Bytes()
			b.ReportAllocs()
			for b.Loop() {
				img, _, ok := decodeNativePNGFastPath(data)
				if !ok || img.Bounds() != src.Bounds() {
					b.Fatal("fast path failed")
				}
			}
		})
	}
}

func TestPNGBufferSize(t *testing.T) {
	for _, tc := range []struct {
		w, h, channels, want int
	}{
		{1, 7, 1, 28}, {1, 7, 2, 28}, {1, 7, 3, 28}, {1, 7, 4, 35},
		{100, 200, 3, 80000}, {100, 200, 4, 80200},
		{0, 1, 1, 0}, {1, -1, 1, 0}, {1, 1, 5, 0}, {1, 1, 0, 0},
		{1<<31 - 1, 1<<31 - 1, 4, 0},
	} {
		if got, ok := pngBufferSize(tc.w, tc.h, tc.channels); got != tc.want || ok != (tc.want != 0) {
			t.Errorf("%+v: got %d, %v", tc, got, ok)
		}
	}
}
