//go:build windows && cgo && native_decode

package main

import (
	"flag"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nv/internal/viewer"
	"nv/testdata/testbook"
	"nv/testdata/winmem"
)

var partialUpload = flag.Bool("partial-upload", true, "use viewport uploads in TestLargeWindow")

// Include synchronous work on the UI thread, but not the time the GPU
// needs to finish executing the submitted commands.
type timedWindow struct {
	*window
	upload, draw   time.Duration
	decoded        image.Point
	uploads, draws int
	payload        int64
}

func (w *timedWindow) Upload(slot int, page viewer.Page) error {
	w.decoded = page.Pixels.Rect.Size()
	w.uploads++
	w.payload += int64(w.decoded.X) * int64(w.decoded.Y) * 4
	start := time.Now()
	err := w.window.Upload(slot, page)
	w.upload += time.Since(start)
	return err
}

func (w *timedWindow) Draw(p viewer.Placement, angle int, canvas, left, right image.Point) error {
	w.draws++
	start := time.Now()
	err := w.window.Draw(p, angle, canvas, left, right)
	w.draw += time.Since(start)
	return err
}

// Start at a settled view. Compare dragging against a boundary with
// alternating motion that must still draw on every input event.
func BenchmarkWindowDrag(b *testing.B) {
	paths, _ := testbook.SquarePages(b, "PNG", 2048, 1)
	for _, mode := range []string{"fit", "edge", "pan"} {
		b.Run(mode, func(b *testing.B) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			raw, err := openWindow(true)
			if err != nil {
				b.Fatal(err)
			}
			defer raw.close()
			w := &timedWindow{window: raw}
			s := viewer.NewSession(w, paths, 0)
			defer s.Close()
			if mode != "fit" {
				s.ActualSize()
			}
			for strings.HasPrefix(w.title, "Loading") {
				if !w.dispatch(s) {
					b.Fatal("window closed")
				}
			}
			if !strings.HasPrefix(w.title, "NV  [") || w.uploads == 0 {
				b.Fatalf("opening page: %q", w.title)
			}
			if mode == "edge" {
				s.Drag(2048, 2048)
			}
			w.draws = 0
			step := 8.0
			b.ReportAllocs()
			for b.Loop() {
				s.Drag(step, step)
				if mode == "pan" {
					step = -step
				}
			}
			b.ReportMetric(float64(w.draws)/float64(b.N), "draws/op")
		})
	}
}

// Run one trial per process. No fixture data leaves the local machine.
func TestLargeWindow(t *testing.T) {
	if os.Getenv("NV_TEST_LARGE_JXL") != "1" {
		t.Skip("set NV_TEST_LARGE_JXL=1 to measure zooming the local JPEG XL fixture")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	raw.partialUpload = *partialUpload
	w := &timedWindow{window: raw}
	t.Logf("client %v, partial-upload=%v", w.Size(), w.partialUpload)
	options := viewer.DefaultOptions()
	options.Preload = false
	s := viewer.NewSessionWithOptions(w, nil, 0, options)
	defer s.Close()
	s.Redraw()
	measure := func(label string, action func()) {
		t.Helper()
		w.upload, w.draw = 0, 0
		start := time.Now()
		action()
		for !strings.HasPrefix(w.title, "NV  [") {
			if !strings.HasPrefix(w.title, "Loading") && !strings.HasPrefix(w.title, "Opening") {
				t.Fatal(w.title)
			}
			if !w.dispatch(s) {
				t.Fatal("window closed")
			}
		}
		elapsed := time.Since(start)
		// Sample outside the timed section and distinguish live Go data
		// from committed native allocations and DXGI's segment usage.
		runtime.GC()
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		stats, err := winmem.Process()
		if err != nil {
			t.Fatal(err)
		}
		local, nonlocal, ok := winmem.GPU()
		if !ok {
			t.Fatal("no DXGI counters")
		}
		const mib = 1 << 20
		t.Logf("%s %v total=%.2f upload=%.2f draw=%.2f ms heap=%.2f ws=%.2f commit=%.2f peakWS=%.2f peakCommit=%.2f local=%.2f nonlocal=%.2f MiB",
			label, w.decoded, elapsed.Seconds()*1000, w.upload.Seconds()*1000, w.draw.Seconds()*1000,
			float64(mem.HeapAlloc)/mib, float64(stats.WorkingSetSize)/mib, float64(stats.PagefileUsage)/mib,
			float64(stats.PeakWorkingSetSize)/mib, float64(stats.PeakPagefileUsage)/mib, float64(local)/mib, float64(nonlocal)/mib)
	}
	path := filepath.Join("..", "..", "test_images", "jpegxltest.jxl")
	measure("open", func() { s.Open([]string{path}) })
	measure("actual", s.ActualSize)
	measure("nudge", func() { s.Drag(16, -16) })
	measure("corner", func() { s.Drag(11000, 11000) })
	measure("fit", s.Fit)
	measure("return", s.ActualSize)
}
