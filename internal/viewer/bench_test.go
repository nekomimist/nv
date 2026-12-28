package viewer

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"nv/internal/collection"
	"nv/internal/imgdecode"
	"nv/testdata/testbook"
)

// The optional neighbor is a 2048-square image. Match and reject use the
// same compressed neighbor and differ only in the required page's aspect.
// Disable caching to measure the cost of a first encounter on every turn.
func BenchmarkSpreadCandidate(b *testing.B) {
	for _, kind := range []string{"JPEG", "PNG"} {
		paths, _ := testbook.SquarePages(b, kind, 2048, 2)
		for _, tc := range []struct {
			name string
			w    int
			pair bool
		}{
			{"match", 192, true},
			{"reject", 128, false},
		} {
			b.Run(kind+"/"+tc.name, func(b *testing.B) {
				var buf bytes.Buffer
				if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, tc.w, 256))); err != nil {
					b.Fatal(err)
				}
				paths[0].Path = filepath.Join(b.TempDir(), "first.png")
				if err := os.WriteFile(paths[0].Path, buf.Bytes(), 0600); err != nil {
					b.Fatal(err)
				}
				ready := make(chan struct{}, 1)
				opts := DefaultOptions()
				opts.CacheBytes = 0
				loader := NewLoader(paths, func() { ready <- struct{}{} }, opts)
				defer loader.Close()
				req := Request{Book: true, Hint: imgdecode.Hint{MaxWidth: 1280, MaxHeight: 960}}
				b.ReportAllocs()
				for b.Loop() {
					loader.Request(req)
					<-ready
					r := loader.Take()
					if r == nil || r.Err != nil || r.SecondErr != nil || r.First.Pixels == nil || (r.Second.Pixels != nil) != tc.pair {
						b.Fatalf("unexpected view: %+v", r)
					}
				}
			})
		}
	}
}

// Each 2560x3072 grayscale PNG takes 30 MiB as full-resolution RGBA
// or 1.875 MiB at quarter size when fitted to half of this window.
// Read two adjacent spreads repeatedly in both directions. With preloading
// off, the cost of re-decoding pages falls entirely inside the timing.
func BenchmarkSpreadCache(b *testing.B) {
	dir := b.TempDir()
	img := image.NewGray(image.Rect(0, 0, 2560, 3072))
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		b.Fatal(err)
	}
	paths := make([]collection.ImagePath, 4)
	for i := range paths {
		paths[i].Path = filepath.Join(dir, strconv.Itoa(i)+".png")
		if err := os.WriteFile(paths[i].Path, data.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
	}
	for _, mib := range []int64{8, 16, 32, 64, 96, 128} {
		b.Run(strconv.FormatInt(mib, 10)+"MiB", func(b *testing.B) {
			ready := make(chan struct{}, 1)
			options := DefaultOptions()
			options.Preload = false
			options.CacheBytes = mib << 20
			l := NewLoader(paths, func() { ready <- struct{}{} }, options)
			defer l.Close()
			turn := func(i int) {
				req := Request{Index: i, Book: true, Hint: imgdecode.Hint{MaxWidth: 1280, MaxHeight: 960}}
				if i == 1 {
					req.pair = pairBackward
				}
				l.Request(req)
				<-ready
				r := l.Take()
				if r == nil || r.Err != nil || r.SecondErr != nil || r.First.Pixels == nil || r.Second.Pixels == nil {
					b.Fatalf("spread at %d: %+v", i, r)
				}
			}
			turn(0)
			turn(2)
			i := 1
			b.ReportAllocs()
			for b.Loop() {
				turn(i)
				i = 3 - i
			}
		})
	}
}

// Report both buffers that cross the upload boundary on a first encounter.
// A 2048-square page alone needs a 1024-square JPEG/PNG decode in this
// window. With a partner of the same size, 512-square pixels per page fit.
func BenchmarkBookFit(b *testing.B) {
	for _, kind := range []string{"JPEG", "PNG", "ZIP_JPEG"} {
		b.Run(kind, func(b *testing.B) {
			benchmarkBookFit(b, kind, 2048)
		})
	}
}

func benchmarkBookFit(b *testing.B, kind string, side int) {
	paths, size := testbook.SquarePages(b, kind, side, 2)
	ready := make(chan struct{}, 1)
	loader := NewLoader(paths, func() { ready <- struct{}{} }, Options{})
	defer loader.Close()
	req := Request{Book: true, Hint: imgdecode.Hint{MaxWidth: 1024, MaxHeight: 768}}
	var bytes int64
	b.ReportAllocs()
	for b.Loop() {
		loader.Request(req)
		<-ready
		r := loader.Take()
		if r == nil || r.Err != nil || r.SecondErr != nil || r.First.Pixels == nil || r.Second.Pixels == nil {
			b.Fatalf("invalid pair: %+v", r)
		}
		bytes = r.First.bytes() + r.Second.bytes()
	}
	b.ReportMetric(float64(size)/(1<<20), "MiB/input")
	b.ReportMetric(float64(bytes)/(1<<20), "MiB/spread")
}

// BenchmarkRevisit measures a warm back-and-forth turn. Include file or
// archive I/O and worker handoff but exclude the window and GPU upload.
func BenchmarkRevisit(b *testing.B) {
	for _, kind := range []string{"JPEG", "PNG", "ZIP_JPEG"} {
		b.Run(kind, func(b *testing.B) {
			paths, _ := testbook.SquarePages(b, kind, 2048, 2)
			ready := make(chan struct{}, 1)
			loader := NewLoader(paths, func() { ready <- struct{}{} }, DefaultOptions())
			defer loader.Close()
			turn := func(i int) {
				loader.Request(Request{Index: i, Hint: imgdecode.Hint{MaxWidth: 1280, MaxHeight: 960}})
				<-ready
				result := loader.Take()
				if result == nil || result.Err != nil || result.Index != i || result.First.Pixels == nil {
					b.Fatalf("page %d: %+v", i, result)
				}
			}
			turn(0)
			turn(1)
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				turn(i)
				i = 1 - i
			}
		})
	}
}
