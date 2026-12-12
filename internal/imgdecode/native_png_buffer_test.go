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
func filteredPNG(t testing.TB, width, height int, kind byte, first int) []byte {
	t.Helper()
	channels, _ := pngFastPathChannels(kind)
	row := make([]byte, width*channels+1)
	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	for y := range height {
		row[0] = byte((first + y) % 5)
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
		// Exercise all five predictors with no previous row as well as
		// both sides of the vector boundaries for each color type.
		for i, size := range []image.Point{
			{1, 1}, {1, 257}, {2, 15}, {3, 2}, {7, 13}, {15, 8}, {16, 32},
			{17, 9}, {31, 15}, {32, 6}, {33, 17}, {63, 65}, {128, 1}, {1025, 17},
		} {
			t.Run(fmt.Sprintf("type%d_%dx%d", kind, size.X, size.Y), func(t *testing.T) {
				data := filteredPNG(t, size.X, size.Y, kind, i%5)
				original := bytes.Clone(data)
				expected, err := png.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				img, _, ok := decodeNativePNGFastPath(data, Hint{})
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

func TestPNGInvalidRowFilter(t *testing.T) {
	var buf bytes.Buffer
	z := zlib.NewWriter(&buf)
	// Two gray pixels on each row. Only the second row has an invalid filter.
	if _, err := z.Write([]byte{0, 1, 2, 5, 3, 4}); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	data := buildTestPNG(2, 2, 8, 0, 0, []pngChunkSpec{{"IDAT", buf.Bytes()}})
	for _, hint := range []Hint{{}, {MaxWidth: 1}} {
		if _, _, ok := decodeNativePNGFastPath(data, hint); ok {
			t.Fatalf("accepted invalid filter for %+v", hint)
		}
	}
}

func TestPNGReducedRows(t *testing.T) {
	for _, kind := range []byte{0, 2, 4, 6} {
		for _, size := range []image.Point{{1, 73}, {75, 1}, {127, 97}, {128, 160}, {257, 259}} {
			t.Run(fmt.Sprintf("type%d_%dx%d", kind, size.X, size.Y), func(t *testing.T) {
				data := filteredPNG(t, size.X, size.Y, kind, 0)
				original := bytes.Clone(data)
				full, _, ok := decodeNativePNGFastPath(data, Hint{})
				if !ok {
					t.Fatal("full decode failed")
				}
				for _, d := range []int{2, 4, 8, 16} {
					w, h := (size.X+d-1)/d, (size.Y+d-1)/d
					preview, info, ok := decodeNativePNGFastPath(data, Hint{MaxWidth: w, MaxHeight: h})
					wantInfo := Info{Width: w, Height: h, SourceWidth: size.X, SourceHeight: size.Y, Reduced: true}
					if !ok || info != wantInfo || !bytes.Equal(original, data) {
						t.Fatalf("1/%d: got %+v, want %+v, ok=%v", d, info, wantInfo, ok)
					}
					got := preview.(*image.RGBA)
					if got.Stride != w*4 || cap(got.Pix) != w*h*4 {
						t.Fatalf("1/%d retained the workspace", d)
					}
					checkPNGReduction(t, got, full.(*image.RGBA), d)
				}
			})
		}
	}
}

func TestPNGPremultipliedAlpha(t *testing.T) {
	// Every 4x4 block has one color and opacity. All 65,536 combinations
	// must match scalar premultiplication, including at SIMD boundaries.
	src := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for y := range 1024 {
		for x := range 1024 {
			v := uint8(x / 4)
			src.SetNRGBA(x, y, color.NRGBA{R: v, G: 255 - v, B: v ^ 85, A: uint8(y / 4)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	for _, d := range []int{1, 2, 4} {
		img, info, err := DecodeBytesScaled(buf.Bytes(), "alpha.png", Hint{MaxWidth: 1024 / d})
		if err != nil || info.Reduced != (d > 1) || info.Width != 1024/d || info.Height != 1024/d {
			t.Fatalf("1/%d: %+v, %v", d, info, err)
		}
		for y := range info.Height {
			for x := range info.Width {
				c := src.NRGBAAt(x*d, y*d)
				pm := func(v uint8) uint8 { return uint8((int(v)*int(c.A) + 127) / 255) }
				want := color.RGBA{R: pm(c.R), G: pm(c.G), B: pm(c.B), A: c.A}
				if got := img.(*image.RGBA).RGBAAt(x, y); got != want {
					t.Fatalf("1/%d from %v: got %v, want %v", d, c, got, want)
				}
			}
		}
	}
}

func checkPNGReduction(t *testing.T, got, full *image.RGBA, d int) {
	t.Helper()
	for y := range got.Rect.Dy() {
		for x := range got.Rect.Dx() {
			block := image.Rect(x*d, y*d, (x+1)*d, (y+1)*d).Intersect(full.Rect)
			n := block.Dx() * block.Dy()
			var sum [4]int
			for j := block.Min.Y; j < block.Max.Y; j++ {
				for i := block.Min.X; i < block.Max.X; i++ {
					p := full.PixOffset(i, j)
					for k := range sum {
						sum[k] += int(full.Pix[p+k])
					}
				}
			}
			for k, total := range sum {
				if have, want := got.Pix[got.PixOffset(x, y)+k], byte((total+n/2)/n); have != want {
					t.Fatalf("1/%d pixel (%d,%d) channel %d: %d, want %d", d, x, y, k, have, want)
				}
			}
		}
	}
}

func BenchmarkPNGDisplay(b *testing.B) {
	const w, h = 3072, 2560
	for _, tc := range []struct {
		name string
		kind byte
	}{{"Gray", 0}, {"GrayAlpha", 4}, {"RGB", 2}, {"RGBA", 6}} {
		b.Run(tc.name, func(b *testing.B) {
			data := filteredPNG(b, w, h, tc.kind, 0)
			for _, d := range []int{1, 2, 4} {
				b.Run(fmt.Sprintf("1-%d", d), func(b *testing.B) {
					hint := Hint{MaxWidth: w / d}
					var capacity int
					b.ReportAllocs()
					for b.Loop() {
						img, info, err := DecodeBytesScaled(data, "page.png", hint)
						if err != nil || info.SourceWidth != w || info.SourceHeight != h ||
							info.Width < w/d || info.Height < h/d {
							b.Fatalf("display decode: %+v, %v", info, err)
						}
						capacity = cap(img.(*image.RGBA).Pix)
					}
					b.ReportMetric(float64(capacity)/(1<<20), "MiB/retained")
				})
			}
		})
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
				img, _, ok := decodeNativePNGFastPath(data, Hint{})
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
