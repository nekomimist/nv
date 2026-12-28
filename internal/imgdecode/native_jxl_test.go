//go:build cgo && native_decode && (windows || (linux && libjxl))

package imgdecode

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"testing"

	jpegxl "github.com/gen2brain/jxl"
)

func TestJXLDivisor(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		hint Hint
		want int
	}{
		{1000, 1000, Hint{}, 1},
		{999, 1000, Hint{MaxWidth: 20}, 1},
		{1000, 1000, Hint{MaxWidth: 501}, 1},
		{1000, 1000, Hint{MaxHeight: 500}, 2},
		{1200, 3000, Hint{MaxWidth: 1000, MaxHeight: 750}, 4},
		{10944, 10944, Hint{MaxWidth: 1000, MaxHeight: 1000}, 8},
		{130000, 8, Hint{MaxWidth: 400}, 16},
	} {
		if got := jxlDivisor(tc.w, tc.h, tc.hint); got != tc.want {
			t.Errorf("divisor for %dx%d, %+v = %d, want %d", tc.w, tc.h, tc.hint, got, tc.want)
		}
	}
}

func TestJXLReduction(t *testing.T) {
	const w, h = 1031, 1027
	src := syntheticImage(w, h)
	// Exercise the maximum sum in each 16-bit lane, then an edge
	// between fully transparent red and opaque blue.
	for y := range 32 {
		for x := range 64 {
			c := color.NRGBA{255, 255, 255, 255}
			if x >= 32 {
				c = color.NRGBA{255, 0, 0, 0}
				if y%2 != 0 {
					c = color.NRGBA{0, 0, 255, 255}
				}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	data := encodeTestJXL(t, src)
	if _, _, err := DecodeBytesScaled(data, "limit.jxl", Hint{MaxWidth: 64, MaxRGBABytes: w*h*4 - 1}); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("small output bypassed the source limit: %v", err)
	}
	for _, d := range []int{2, 4, 8, 16} {
		t.Run(fmt.Sprint(d), func(t *testing.T) {
			width, height := (w+d-1)/d, (h+d-1)/d
			hint := Hint{MaxWidth: width, MaxRGBABytes: w * h * 4}
			got, info, err := DecodeBytesScaled(data, "page.jxl", hint)
			want := Info{Width: width, Height: height, SourceWidth: w, SourceHeight: h, Reduced: true}
			if err != nil || info != want {
				t.Fatalf("got %+v, %v, want %+v", info, err, want)
			}
			im, ok := got.(*image.RGBA)
			if !ok || im.Bounds().Size() != image.Pt(width, height) || cap(im.Pix) != width*height*4 {
				t.Fatalf("output should be a compact RGBA, got %T", got)
			}
			checkJXLBlocks(t, src, im, d)
		})
	}
	// A truncated input can leave partially filled accumulators.
	if _, _, err := DecodeBytesScaled(data[:len(data)*3/4], "short.jxl", Hint{MaxWidth: 1}); err == nil {
		t.Fatal("returned a partial image")
	}
}

func TestJXLLossyReduction(t *testing.T) {
	// VarDCT reconstructs different samples from the input. Compare against
	// libjxl's full decoded frame, including a split container and alpha.
	var buf bytes.Buffer
	src := syntheticImage(1229, 821)
	if err := jpegxl.Encode(&buf, src, jpegxl.EncodeOptions{Quality: 85, Effort: 1, Threads: 1}); err != nil {
		t.Fatal(err)
	}
	data := wrapJXL(buf.Bytes(), true)
	img, err := DecodeBytes(data, "page.jxl")
	if err != nil {
		t.Fatal(err)
	}
	full, ok := img.(*image.NRGBA)
	if !ok || full.Bounds() != src.Bounds() {
		t.Fatalf("unexpected full frame %T at %v", img, img.Bounds())
	}
	img, info, err := DecodeBytesScaled(data, "page.jxl", Hint{MaxHeight: 100})
	if err != nil {
		t.Fatal(err)
	}
	reduced, ok := img.(*image.RGBA)
	if !ok || !info.Reduced || reduced.Bounds().Size() != image.Pt(154, 103) {
		t.Fatalf("unexpected reduced frame %T, %+v", img, info)
	}
	checkJXLBlocks(t, full, reduced, 8)
}

func checkJXLBlocks(t *testing.T, src *image.NRGBA, im *image.RGBA, d int) {
	t.Helper()
	for y := range im.Bounds().Dy() {
		for x := range im.Bounds().Dx() {
			block := image.Rect(x*d, y*d, (x+1)*d, (y+1)*d).Intersect(src.Bounds())
			if c, expected := im.RGBAAt(x, y), jxlAverage(src, block); c != expected {
				t.Fatalf("block %v: got %v, want %v", block, c, expected)
			}
		}
	}
}

func jxlAverage(img *image.NRGBA, r image.Rectangle) color.RGBA {
	var red, green, blue, alpha int
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := img.NRGBAAt(x, y)
			a := int(p.A)
			red += (int(p.R)*a + 127) / 255
			green += (int(p.G)*a + 127) / 255
			blue += (int(p.B)*a + 127) / 255
			alpha += a
		}
	}
	n := r.Dx() * r.Dy()
	mean := func(v int) uint8 { return uint8((v + n/2) / n) }
	return color.RGBA{mean(red), mean(green), mean(blue), mean(alpha)}
}

func BenchmarkJXLDisplay(b *testing.B) {
	data := encodeTestJXL(b, syntheticImage(2048, 1541))
	for _, tc := range []struct {
		name string
		hint Hint
	}{
		{"full", Hint{}},
		{"fit", Hint{MaxWidth: 512, MaxHeight: 512}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := DecodeBytesScaled(data, "page.jxl", tc.hint); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
