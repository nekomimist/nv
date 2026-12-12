//go:build windows && cgo && native_decode

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"nv/internal/collection"
	"nv/internal/viewer"
)

// Use the real default client size. Sizes on either side of a codec's
// scale boundary can have very different upload costs on the same screen.
func BenchmarkWindowSpread(b *testing.B) {
	for _, tc := range []struct {
		ext  string
		side int
	}{{"jpg", 2048}, {"jpg", 2304}, {"png", 2304}} {
		b.Run(fmt.Sprintf("%s-%d", tc.ext, tc.side), func(b *testing.B) {
			paths := spreadFiles(b, tc.ext, tc.side)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			raw, err := openWindow(true)
			if err != nil {
				b.Fatal(err)
			}
			defer raw.close()
			w := &timedWindow{window: raw}
			// Force two cache misses on every turn. Stop at EndDraw on the
			// hidden window, excluding completion by the desktop compositor.
			s := viewer.NewSessionWithOptions(w, paths, 0, viewer.Options{})
			defer s.Close()
			wait := func(want int) {
				for strings.HasPrefix(w.title, "Loading") {
					if !w.dispatch(s) {
						b.Fatal("window closed")
					}
				}
				page, total := s.PageNumbers()
				if page != want || total != 4 || w.uploads != 2 || !strings.HasPrefix(w.title, "NV  [") {
					b.Fatalf("expected spread at %d, got %q with %d uploads", want, w.title, w.uploads)
				}
				w.uploads = 0
			}
			s.ToggleBook()
			wait(1)
			s.Move(1)
			wait(3)
			w.upload, w.draw, w.payload = 0, 0, 0
			step := -1
			b.ReportAllocs()
			for b.Loop() {
				s.Move(step)
				wait(2 + step)
				step = -step
			}
			client := w.Size()
			b.ReportMetric(float64(client.X), "client-width")
			b.ReportMetric(float64(client.Y), "client-height")
			b.ReportMetric(float64(w.payload)/(1<<20)/float64(b.N), "MiB/spread")
			b.ReportMetric((w.upload+w.draw).Seconds()*1000/float64(b.N), "ms/upload+draw")
		})
	}
}

func spreadFiles(b *testing.B, ext string, side int) []collection.ImagePath {
	b.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(31*x + 7*y), G: uint8(3*x + 19*y), B: uint8(11*x + 13*y), A: 255})
		}
	}
	var data bytes.Buffer
	var err error
	if ext == "jpg" {
		err = jpeg.Encode(&data, img, &jpeg.Options{Quality: 90})
	} else {
		err = png.Encode(&data, img)
	}
	if err != nil {
		b.Fatal(err)
	}
	dir := b.TempDir()
	paths := make([]collection.ImagePath, 4)
	for i := range paths {
		paths[i].Path = filepath.Join(dir, fmt.Sprintf("%d.%s", i, ext))
		if err := os.WriteFile(paths[i].Path, data.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
	}
	return paths
}
