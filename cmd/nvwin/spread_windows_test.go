//go:build windows && cgo && native_decode

package main

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"nv/internal/viewer"
	"nv/testdata/testbook"
)

// Use the real default client size. Sizes on either side of a codec's
// scale boundary can have very different upload costs on the same screen.
func BenchmarkWindowSpread(b *testing.B) {
	for _, tc := range []struct {
		kind string
		side int
	}{{"JPEG", 2048}, {"JPEG", 2304}, {"PNG", 2304}} {
		b.Run(fmt.Sprintf("%s-%d", tc.kind, tc.side), func(b *testing.B) {
			paths, size := testbook.SquarePages(b, tc.kind, tc.side, 4)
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
			b.ReportMetric(float64(size)/(1<<20), "MiB/input")
			b.ReportMetric(float64(w.payload)/(1<<20)/float64(b.N), "MiB/spread")
			b.ReportMetric((w.upload+w.draw).Seconds()*1000/float64(b.N), "ms/upload+draw")
		})
	}
}
