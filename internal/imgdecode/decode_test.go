package imgdecode

import (
	"bytes"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	jpegxl "github.com/gen2brain/jxl"

	"nv/testdata/testio"
)

func TestDecodeBytesPNGMatchesBounds(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 16, 12))
	src.SetNRGBA(3, 4, color.NRGBA{R: 10, G: 20, B: 30, A: 128})

	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatalf("png encode: %v", err)
	}

	img, err := DecodeBytes(buf.Bytes(), "test.png")
	if err != nil {
		t.Fatalf("DecodeBytes failed: %v", err)
	}
	if got, want := img.Bounds(), src.Bounds(); got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
}

func TestDecodeFileJPEG(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 20, 10))
	src.SetRGBA(7, 3, color.RGBA{R: 200, G: 100, B: 50, A: 255})

	path := filepath.Join(t.TempDir(), "sample.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create file: %v", err)
	}
	if err := jpeg.Encode(f, src, &jpeg.Options{Quality: 90}); err != nil {
		_ = f.Close()
		t.Fatalf("jpeg encode: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}

	img, err := DecodeFile(path)
	if err != nil {
		t.Fatalf("DecodeFile failed: %v", err)
	}
	if got, want := img.Bounds(), src.Bounds(); got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
}

func TestDecodeBytesJXLMatchesBoundsAndPixels(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 16, 12))
	wantPixel := color.NRGBA{R: 10, G: 20, B: 30, A: 128}
	src.SetNRGBA(3, 4, wantPixel)

	data := encodeTestJXL(t, src)
	img, err := DecodeBytes(data, "test.jxl")
	if err != nil {
		t.Fatalf("DecodeBytes failed: %v", err)
	}
	if got, want := img.Bounds(), src.Bounds(); got != want {
		t.Fatalf("bounds = %v, want %v", got, want)
	}
	if got := color.NRGBAModel.Convert(img.At(3, 4)).(color.NRGBA); got != wantPixel {
		t.Fatalf("pixel = %+v, want %+v", got, wantPixel)
	}
}

func TestJXLStopsAtFirstDisplayedFrame(t *testing.T) {
	// First frame of a two-frame 8x8 black animation generated with
	// gen2brain/jxl's layeredStream(t, 8, 2, true). The second frame
	// is absent. A still-image reader need not read it.
	data, err := hex.DecodeString("ff0a41040188090802010088003ba2b18661410000c410d7" +
		"10317808ab922cac06006447394407c490030000300100")
	if err != nil {
		t.Fatal(err)
	}
	img, info, err := DecodeBytesScaled(data, "page.jpg", Hint{MaxRGBABytes: 8 * 8 * 4})
	if err != nil {
		t.Fatal(err)
	}
	if info != (Info{Width: 8, Height: 8, SourceWidth: 8, SourceHeight: 8}) ||
		color.RGBAModel.Convert(img.At(4, 4)) != (color.RGBA{A: 255}) {
		t.Fatalf("unexpected first frame: %+v, pixel %v", info, img.At(4, 4))
	}
	if _, err := DecodeBytes(data[:len(data)-8], "short.jxl"); err == nil {
		t.Fatal("accepted incomplete first frame")
	}
}

func TestDecodeBytesInvalid(t *testing.T) {
	if _, err := DecodeBytes([]byte("not an image"), "bad.bin"); err == nil {
		t.Fatalf("expected invalid image error")
	}
}

// Small inputs and requests above the half-size grid stay full-size.
func TestDecodeBytesScaledFullResolution(t *testing.T) {
	pngSmall := encodeTestPNG(t, 24, 18)
	pngAtNativeGate := encodeTestPNG(t, 1024, 1024) // >= nativePNGMinPixels
	jxlSmall := encodeTestJXL(t, image.NewNRGBA(image.Rect(0, 0, 24, 18)))

	cases := []struct {
		name   string
		data   []byte
		origin string
		hint   Hint
		wantW  int
		wantH  int
	}{
		{"zero hint, small PNG", pngSmall, "zero.png", Hint{}, 24, 18},
		{"small hint, small PNG (below native PNG gate)", pngSmall, "small.png", Hint{MaxWidth: 4, MaxHeight: 4}, 24, 18},
		{"above half size, large PNG", pngAtNativeGate, "large.png", Hint{MaxWidth: 513}, 1024, 1024},
		{"small hint, JPEG XL", jxlSmall, "small.jxl", Hint{MaxWidth: 4, MaxHeight: 4}, 24, 18},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img, info, err := DecodeBytesScaled(tc.data, tc.origin, tc.hint)
			if err != nil {
				t.Fatalf("DecodeBytesScaled failed: %v", err)
			}
			if info.Reduced {
				t.Fatalf("Info.Reduced = true, want false")
			}
			want := Info{Width: tc.wantW, Height: tc.wantH, SourceWidth: tc.wantW, SourceHeight: tc.wantH}
			if info != want {
				t.Fatalf("Info = %+v, want %+v", info, want)
			}
			if got := img.Bounds(); got.Dx() != tc.wantW || got.Dy() != tc.wantH {
				t.Fatalf("bounds = %v, want %dx%d", got, tc.wantW, tc.wantH)
			}
		})
	}
}

func TestDecodeBytesScaledPNG(t *testing.T) {
	const width, height = 1024, 1024
	hint := Hint{MaxWidth: 4, MaxHeight: 4, MaxRGBABytes: width * height * 4}
	for _, tc := range []struct {
		name string
		img  image.Image
		fast bool
	}{
		{"gray", image.NewGray(image.Rect(0, 0, width, height)), true},
		{"alpha", image.NewNRGBA(image.Rect(0, 0, width, height)), true},
		{"palette", image.NewPaletted(image.Rect(0, 0, width, height), color.Palette{color.Black, color.White}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := png.Encode(&buf, tc.img); err != nil {
				t.Fatal(err)
			}
			want := Info{Width: width, Height: height, SourceWidth: width, SourceHeight: height}
			if tc.fast && nativeEnabled() {
				want.Width, want.Height, want.Reduced = width/16, height/16, true
			}
			img, info, err := DecodeBytesScaled(buf.Bytes(), "book.zip:page", hint)
			if err != nil || info != want || img.Bounds().Size() != image.Pt(want.Width, want.Height) {
				t.Fatalf("got %+v, %v, want %+v", info, err, want)
			}
		})
	}
}

func TestDecodeConfigLargeJXLFixture(t *testing.T) {
	path := filepath.Join("..", "..", "test_images", "jpegxltest.jxl")
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		t.Skipf("optional fixture is not present: %s", path)
	}
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer testio.Close(t, f)

	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		t.Fatalf("DecodeConfig failed: %v", err)
	}
	if format != "jxl" {
		t.Fatalf("format = %q, want jxl", format)
	}
	if cfg.Width <= 10_000 || cfg.Height <= 10_000 {
		t.Fatalf("fixture dimensions = %dx%d, want both axes above 10000", cfg.Width, cfg.Height)
	}
	t.Logf("large JPEG XL fixture dimensions: %dx%d", cfg.Width, cfg.Height)
}

// TestDecodeLargeJXLFixture exercises the full, memory-intensive decode of the
// optional local fixture. It stays out of the regular suite; run it explicitly
// with NV_TEST_LARGE_JXL=1 when validating large-image behavior.
func TestDecodeLargeJXLFixture(t *testing.T) {
	if os.Getenv("NV_TEST_LARGE_JXL") != "1" {
		t.Skip("set NV_TEST_LARGE_JXL=1 to run the large JPEG XL decode")
	}

	path := filepath.Join("..", "..", "test_images", "jpegxltest.jxl")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("stat fixture: %v", err)
	}

	img, info, err := DecodeFileScaled(path, Hint{})
	if err != nil {
		t.Fatalf("DecodeFileScaled failed: %v", err)
	}
	b := img.Bounds()
	if b.Dx() <= 10_000 || b.Dy() <= 10_000 {
		t.Fatalf("decoded dimensions = %dx%d, want both axes above 10000", b.Dx(), b.Dy())
	}
	wantInfo := Info{
		Width: b.Dx(), Height: b.Dy(),
		SourceWidth: b.Dx(), SourceHeight: b.Dy(),
	}
	if info != wantInfo {
		t.Fatalf("Info = %+v, want %+v", info, wantInfo)
	}
	t.Logf("decoded large JPEG XL fixture at full resolution: %dx%d (%T)", b.Dx(), b.Dy(), img)
}

// TestContainTarget covers ContainTarget's "contain" (fit-inside) math in
// isolation, without cgo: the smallest size that fits entirely inside
// hint's box while preserving the source's aspect ratio, never upscaled
// past the source, and never below 1 on either axis.
func TestContainTarget(t *testing.T) {
	cases := []struct {
		name         string
		srcW, srcH   int
		hint         Hint
		wantW, wantH int
	}{
		{
			name: "landscape source in landscape box",
			srcW: 1920, srcH: 1080,
			hint:  Hint{MaxWidth: 800, MaxHeight: 600},
			wantW: 800, wantH: 450,
		},
		{
			// The bug this task fixes: a portrait source must not be
			// decoded at the full landscape box height ("cover"); it only
			// needs to be as tall as it will actually be drawn once its
			// width is fit to the box.
			name: "portrait source in landscape box",
			srcW: 1080, srcH: 1920,
			hint:  Hint{MaxWidth: 800, MaxHeight: 600},
			wantW: 338, wantH: 600,
		},
		{
			name: "landscape source in portrait box (reverse of above)",
			srcW: 1920, srcH: 1080,
			hint:  Hint{MaxWidth: 600, MaxHeight: 800},
			wantW: 600, wantH: 338,
		},
		{
			name: "hint larger than source on every axis: no reduction",
			srcW: 800, srcH: 600,
			hint:  Hint{MaxWidth: 2000, MaxHeight: 1500},
			wantW: 800, wantH: 600,
		},
		{
			name: "one axis zero: fit-width",
			srcW: 1920, srcH: 1080,
			hint:  Hint{MaxWidth: 800},
			wantW: 800, wantH: 450,
		},
		{
			name: "one axis zero: fit-height",
			srcW: 1920, srcH: 1080,
			hint:  Hint{MaxHeight: 600},
			wantW: 1067, wantH: 600,
		},
		{
			name: "both axes zero: no constraint",
			srcW: 4000, srcH: 3000,
			hint:  Hint{},
			wantW: 4000, wantH: 3000,
		},
		{
			name: "square source",
			srcW: 1000, srcH: 1000,
			hint:  Hint{MaxWidth: 300, MaxHeight: 500},
			wantW: 300, wantH: 300,
		},
		{
			name: "1x1 source, hint larger: no reduction",
			srcW: 1, srcH: 1,
			hint:  Hint{MaxWidth: 800, MaxHeight: 600},
			wantW: 1, wantH: 1,
		},
		{
			// Without ceiling division (and a floor-to-1 clamp), the
			// non-binding axis here would compute as 1*1/10000 == 0.
			name: "extreme aspect ratio would round to 0 without ceil+clamp",
			srcW: 1, srcH: 10000,
			hint:  Hint{MaxWidth: 1, MaxHeight: 1},
			wantW: 1, wantH: 1,
		},
		{
			// Same pitfall via the single-axis (fit-height) path: floor(5*3/1000) == 0.
			name: "fit-height extreme ratio would round to 0 without ceil+clamp",
			srcW: 5, srcH: 1000,
			hint:  Hint{MaxHeight: 3},
			wantW: 1, wantH: 3,
		},
		{
			// Large enough that a naive int32 product (srcW*hint or
			// srcH*hint) could overflow; ContainTarget must compute this
			// with int64 products and still land on the exact answer.
			name: "very large source: no overflow",
			srcW: 30000, srcH: 30000,
			hint:  Hint{MaxWidth: 15000, MaxHeight: 10000},
			wantW: 10000, wantH: 10000,
		},
		{
			// The real-world case from the bug report (4784x6278 portrait
			// WebP fit into a 2560x1440 landscape box): height is the
			// binding axis, width should land far below the 2560 hint.
			name: "real fixture aspect ratio: portrait WebP in landscape box",
			srcW: 4784, srcH: 6278,
			hint:  Hint{MaxWidth: 2560, MaxHeight: 1440},
			wantW: 1098, wantH: 1440,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotW, gotH := ContainTarget(tc.srcW, tc.srcH, tc.hint)
			if gotW != tc.wantW || gotH != tc.wantH {
				t.Fatalf("ContainTarget(%d, %d, %+v) = (%d, %d), want (%d, %d)",
					tc.srcW, tc.srcH, tc.hint, gotW, gotH, tc.wantW, tc.wantH)
			}
			if gotW > tc.srcW || gotH > tc.srcH {
				t.Fatalf("ContainTarget produced %dx%d, larger than source %dx%d", gotW, gotH, tc.srcW, tc.srcH)
			}
			if gotW < 1 || gotH < 1 {
				t.Fatalf("ContainTarget produced %dx%d, want both dimensions >= 1", gotW, gotH)
			}
		})
	}
}

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

func encodeTestJXL(t testing.TB, src image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpegxl.Encode(&buf, src, jpegxl.EncodeOptions{Lossless: true, Effort: 1, Threads: 1}); err != nil {
		t.Fatalf("JPEG XL encode: %v", err)
	}
	return buf.Bytes()
}

func TestPixelLimit(t *testing.T) {
	const n = 32
	limit := int64(n * n * 4)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"small.png", encodeTestPNG(t, n, n)},
		{"small.jxl", encodeTestJXL(t, image.NewNRGBA(image.Rect(0, 0, n, n)))},
		{"small.jpg", mustEncodeJPEG(t, "small", n, n).data},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := DecodeBytesScaled(tc.data, tc.name, Hint{MaxRGBABytes: limit - 1}); !errors.Is(err, errImageTooLarge) {
				t.Fatalf("unexpected error: %v", err)
			}
			if _, _, err := DecodeBytesScaled(tc.data, tc.name, Hint{MaxRGBABytes: limit}); err != nil {
				t.Fatal(err)
			}
		})
	}
	if _, _, err := DecodeBytesScaled(encodeTestPNG(t, 1024, 1024), "huge.jpg", Hint{MaxWidth: 1, MaxHeight: 1, MaxRGBABytes: limit}); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("PNG ignored the limit: %v", err)
	}
	for _, size := range []image.Point{{0, 1}, {1, -1}, {math.MaxInt, math.MaxInt}} {
		if err := (Hint{MaxRGBABytes: limit}).checkRGBA(size.X, size.Y); !errors.Is(err, errImageTooLarge) {
			t.Fatal(size, err)
		}
	}
}

func TestDecodeBytesIf(t *testing.T) {
	const w, h = 79, 51
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"png", encodeTestPNG(t, w, h)},
		{"jpeg", mustEncodeJPEG(t, "test", w, h).data},
		{"jxl", wrapJXL(encodeTestJXL(t, syntheticImage(w, h)), true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkSourceFilter(t, tc.data, w, h)
		})
	}
}

func checkSourceFilter(t *testing.T, data []byte, w, h int) {
	t.Helper()
	hint := Hint{MaxWidth: 5, MaxHeight: 6, MaxRGBABytes: 1}
	// A rejected page never reaches the output size check or fallback.
	want := Info{SourceWidth: w, SourceHeight: h}
	got, info, err := DecodeBytesIf(data, "mislabeled.gif", hint, func(int, int) bool { return false })
	if got != nil || info != want || err != nil {
		t.Fatalf("rejected: %T, %+v, %v", got, info, err)
	}
	accept := func(width, height int) bool { return width == w && height == h }
	if _, _, err := DecodeBytesIf(data, "page", hint, accept); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("missing pixel limit after acceptance: %v", err)
	}
	hint.MaxRGBABytes = 0
	got, info, err = DecodeBytesIf(data, "page", hint, accept)
	if err != nil || got == nil || info.SourceWidth != w || info.SourceHeight != h {
		t.Fatalf("accepted: %T, %+v, %v", got, info, err)
	}
}

func TestSourceFilterUsesFirstGIFFrame(t *testing.T) {
	palette := color.Palette{color.Black, color.White}
	first := image.NewPaletted(image.Rect(3, 2, 13, 22), palette)
	var buf bytes.Buffer
	err := gif.EncodeAll(&buf, &gif.GIF{
		Image: []*image.Paletted{first}, Delay: []int{0},
		Config: image.Config{ColorModel: palette, Width: 30, Height: 30},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, accept := range []bool{true, false} {
		im, info, err := DecodeBytesIf(buf.Bytes(), "page.gif", Hint{}, func(w, h int) bool {
			if w != 10 || h != 20 {
				t.Fatalf("filter saw canvas %dx%d", w, h)
			}
			return accept
		})
		if err != nil || (im != nil) != accept || info.SourceWidth != 10 || info.SourceHeight != 20 {
			t.Fatalf("accept %t: %T, %+v, %v", accept, im, info, err)
		}
	}
}
