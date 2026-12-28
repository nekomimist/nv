//go:build windows && cgo && native_decode

package main

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"nv/internal/collection"
	"nv/internal/viewer"
	"nv/testdata/testbook"
)

func TestWheelFactor(t *testing.T) {
	for delta, want := range map[int]float64{0: 1, 120: 1.25, -120: .8, 240: 1.5625, -240: .64} {
		if got := wheelFactor(float64(delta)); math.Abs(got-want) > 1e-12 {
			t.Errorf("delta %d: %v, want %v", delta, got, want)
		}
	}
	if math.Abs(math.Pow(wheelFactor(15), 8)-1.25) > 1e-12 ||
		math.Abs(wheelFactor(15)*wheelFactor(-15)-1) > 1e-12 {
		t.Fatal("partial wheel events do not compose")
	}
}

func BenchmarkClientSize(b *testing.B) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		b.Fatal(err)
	}
	defer w.close()
	b.ReportAllocs()
	for b.Loop() {
		if size := w.Size(); size.X <= 0 || size.Y <= 0 {
			b.Fatalf("unexpected client size %v", size)
		}
	}
}

func TestDirect2D(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	src := image.NewRGBA(image.Rect(0, 0, 257, 127))
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = 255
	}
	for i := 0; i < 2; i++ {
		if err := w.Upload(i, viewer.Page{Pixels: src}); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []int{0, 90, 180, 270} {
		if err := w.Draw(viewer.Placement{Scale: 1}, r, image.Pt(524, 127), src.Rect.Size(), src.Rect.Size()); err != nil {
			t.Fatal(err)
		}
	}
	w.Swap()
	w.Clear(0)
	w.Clear(1)
	strip := image.NewRGBA(image.Rect(0, 0, 32769, 8))
	if err := w.Upload(0, viewer.Page{Pixels: strip}); err != nil {
		t.Fatal(err)
	}
	if err := w.Draw(viewer.Placement{Scale: 0.02}, 0, strip.Rect.Size(), strip.Rect.Size(), image.Point{}); err != nil {
		t.Fatal(err)
	}
}

func TestUploadValidatesPixelStorage(t *testing.T) {
	w := &window{} // Malformed input must never reach native code.
	valid := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for _, tc := range []struct {
		slot int
		src  *image.RGBA
	}{
		{-1, valid}, {2, valid}, {0, nil}, {0, &image.RGBA{}},
		{0, &image.RGBA{Rect: valid.Rect, Stride: 8}},
		{0, &image.RGBA{Rect: valid.Rect, Stride: 4, Pix: valid.Pix}},
		{0, &image.RGBA{Rect: valid.Rect, Stride: 9, Pix: valid.Pix}},
		{0, &image.RGBA{Rect: valid.Rect, Stride: -8, Pix: valid.Pix}},
	} {
		if err := w.Upload(tc.slot, viewer.Page{Pixels: tc.src}); err == nil {
			t.Errorf("accepted slot %d, image %v", tc.slot, tc.src)
		}
	}
}

// Observe the real window through the portable session boundary.
type testWindow struct {
	*window
	uploaded int
	failure  error
	draws    int
	drawn    viewer.Placement
}

func (w *testWindow) Upload(slot int, page viewer.Page) error {
	w.uploaded++
	w.failure = w.window.Upload(slot, page)
	return w.failure
}

func (w *testWindow) Draw(p viewer.Placement, angle int, canvas, left, right image.Point) error {
	w.draws++
	w.drawn = p
	err := w.window.Draw(p, angle, canvas, left, right)
	if err != nil {
		w.failure = err
	}
	return err
}

func TestWindowDPIChangeDuringMove(t *testing.T) {
	const side = 768
	paths, _ := testbook.SquarePages(t, "PNG", side, 1)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	hwnd := testWindowHandle(t, raw)
	w := &testWindow{window: raw}
	s := viewer.NewSession(w, paths, 0)
	defer s.Close()
	w.await(t, s, "[1/1]", 1)
	w.toggleInfo(s)
	defer w.bindDPIRepaint(s)()

	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")
	changeDPI := func(dpi uintptr, width, height int32) {
		r := windows.Rect{Right: width, Bottom: height}
		_, _, _ = send.Call(hwnd, 0x02e0, dpi<<16|dpi, uintptr(unsafe.Pointer(&r))) // WM_DPICHANGED
	}
	_, _, _ = send.Call(hwnd, 0x231, 0, 0) // WM_ENTERSIZEMOVE
	// Send proposed rectangles to the hidden HWND, including one unchanged size.
	// Dispatching queued events here would mask a stale frame during a drag.
	for _, tc := range []struct {
		dpi           uintptr
		width, height int32
	}{{96, 480, 360}, {144, 720, 540}, {120, 720, 540}, {96, 480, 360}} {
		before := w.draws
		_, _, _ = send.Call(hwnd, 0x0003, 0, 0) // WM_MOVE
		if w.draws != before {
			t.Fatal("ordinary move triggered a synchronous redraw")
		}
		changeDPI(tc.dpi, tc.width, tc.height)
		want := viewer.Place(w.Size(), image.Pt(side, side), 0, 0, 0, false)
		if w.draws != before+1 || w.drawn != want || w.info.scale != want.Scale || w.uploaded != 1 || w.failure != nil {
			t.Fatalf("DPI %d: %d draws, got %+v, want %+v, overlay scale %v, uploads %d, error %v",
				tc.dpi, w.draws-before, w.drawn, want, w.info.scale, w.uploaded, w.failure)
		}
	}
	_, _, _ = send.Call(hwnd, 0x232, 0, 0) // WM_EXITSIZEMOVE
	before := w.draws
	changeDPI(144, 720, 540)
	if w.draws != before {
		t.Fatal("reentered the session outside the system move loop")
	}
}

func TestWindowFullscreenFit(t *testing.T) {
	const side = 64
	paths, _ := testbook.SquarePages(t, "PNG", side, 1)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	w := &testWindow{window: raw}
	s := viewer.NewSession(w, paths, 0)
	defer s.Close()
	w.await(t, s, "[1/1]", 1)
	check := func(fullscreen, fit bool) {
		t.Helper()
		s.Redraw()
		size := w.Size()
		scale := 1.0
		if fullscreen && fit {
			scale = float64(min(size.X, size.Y)) / side
		}
		if w.AllowFitUpscale() != fullscreen || w.drawn.Scale != scale || w.uploaded != 1 ||
			!strings.HasPrefix(w.title, "NV  [") {
			t.Fatalf("fullscreen=%t fit=%t client %v: got %+v, want scale %v, uploads %d, title %q",
				fullscreen, fit, size, w.drawn, scale, w.uploaded, w.title)
		}
	}
	check(false, true)
	w.key(s, 0x7a, 0) // F11
	check(true, true)
	w.key(s, '1', 0)
	check(true, false)
	w.key(s, '0', 0)
	check(true, true)
	w.key(s, 0x0d, 0) // Enter
	check(false, true)
}

func TestWindowWakeAndUpload(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	w := &testWindow{window: raw}
	path := filepath.Join(t.TempDir(), "画像.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 17, 23)))
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	s := viewer.NewSession(w, []collection.ImagePath{{Path: path}, {Path: path}}, 0)
	defer s.Close()
	for _, want := range []int{1, 2} {
		if want == 2 {
			s.ToggleBook()
		}
		for w.uploaded < want {
			if !w.dispatch(s) {
				t.Fatal("window closed")
			}
			if w.failure != nil {
				t.Fatal(w.failure)
			}
		}
		s.Rotate()
		s.ActualSize()
		s.Drag(4, -3)
		s.Fit()
	}
	for _, tc := range []struct {
		key   int
		label string
	}{
		{'H', "[Flip H]  "}, {'V', "[Flip H+V]  "},
		{'H', "[Flip V]  "}, {'V', ""},
	} {
		if !w.key(s, tc.key, 0) || w.uploaded != 2 || w.title != "NV  [1/2]  "+tc.label+path {
			t.Fatalf("flip %c: title %q, uploads %d", tc.key, w.title, w.uploaded)
		}
	}
	s.ToggleDirection()
	if w.uploaded != 2 {
		t.Fatalf("direction change caused upload %d", w.uploaded)
	}
	s.MarkSpread()
	if w.uploaded != 2 || !strings.Contains(w.title, "Spread ratio learned") {
		t.Fatalf("separating the spread: title %q, uploads %d", w.title, w.uploaded)
	}
	// Re-enable book mode while both decoded pages are still cached.
	// The learned rule must apply even when no codec is involved.
	s.ToggleBook()
	s.ToggleBook()
	for strings.HasPrefix(w.title, "Loading") {
		if !w.dispatch(s) || w.failure != nil {
			t.Fatalf("re-enabling book mode: %v", w.failure)
		}
	}
	if w.uploaded != 2 {
		t.Fatalf("learned spread was uploaded again: %d", w.uploaded)
	}
	w.key(s, 'N', shiftFlag)
	for strings.HasPrefix(w.title, "Loading") {
		if !w.dispatch(s) || w.failure != nil {
			t.Fatalf("moving one page: %v", w.failure)
		}
	}
	if w.uploaded != 3 || !strings.Contains(w.title, "[2/2]") {
		t.Fatalf("single step: title %q, uploads %d", w.title, w.uploaded)
	}
}

// BenchmarkDirect2DUpload measures the synchronous CreateBitmap path only.
// Driver submission, presentation and GPU completion are separate costs.
func BenchmarkDirect2DUpload(b *testing.B) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		b.Fatal(err)
	}
	defer w.close()
	src := image.NewRGBA(image.Rect(0, 0, 4096, 4096))
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = 255
	}
	if err := w.Upload(0, viewer.Page{Pixels: src}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(src.Pix)))
	for b.Loop() {
		if err := w.Upload(0, viewer.Page{Pixels: src}); err != nil {
			b.Fatal(err)
		}
	}
}

// Time a move through PostMessage, upload and EndDraw. A hidden window
// exercises the driver but does not measure visible presentation or scanout.
func BenchmarkWindowRevisit(b *testing.B) {
	dir := b.TempDir()
	var paths []collection.ImagePath
	img := image.NewRGBA(image.Rect(0, 0, 2048, 2048))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	for _, name := range []string{"first.png", "second.png"} {
		img.Pix[0]++
		path := filepath.Join(dir, name)
		f, err := os.Create(path)
		if err != nil {
			b.Fatal(err)
		}
		err = png.Encode(f, img)
		if closeErr := f.Close(); closeErr != nil {
			b.Fatal(closeErr)
		}
		if err != nil {
			b.Fatal(err)
		}
		paths = append(paths, collection.ImagePath{Path: path})
	}
	for _, tc := range []struct {
		name       string
		cacheBytes int64
	}{
		{"uncached", 0},
		{"cached", viewer.DefaultCacheBytes},
	} {
		b.Run(tc.name, func(b *testing.B) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			raw, err := openWindow(true)
			if err != nil {
				b.Fatal(err)
			}
			defer raw.close()
			w := &testWindow{window: raw}
			s := viewer.NewSessionWithOptions(w, paths, 0, viewer.Options{CacheBytes: tc.cacheBytes})
			defer s.Close()
			wait := func() {
				for w.uploaded == 0 {
					if !w.dispatch(s) {
						b.Fatal("window closed")
					}
					if w.failure != nil {
						b.Fatal(w.failure)
					}
				}
				w.uploaded = 0
			}
			wait()
			s.Move(1)
			wait()
			step := -1
			b.ReportAllocs()
			for b.Loop() {
				s.Move(step)
				wait()
				step = -step
			}
		})
	}
}

func TestOptions(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if opt, _, err := parseOptions(nil); err != nil || !opt.partialUpload || !opt.singleInstance {
		t.Fatalf("defaults: %+v, %v", opt, err)
	}
	if opt, _, err := parseOptions([]string{"-single-instance=false"}); err != nil || opt.singleInstance {
		t.Fatalf("independent window: %+v, %v", opt, err)
	}
	if opt, args, err := parseOptions([]string{"-single-instance", "open.png"}); err != nil || !opt.singleInstance || len(args) != 1 || args[0] != "open.png" {
		t.Fatalf("single instance: %+v, %v, %v", opt, args, err)
	}
	opt, args, err := parseOptions([]string{"-cache-mib", "0", "-max-input-mib", "3", "-max-image-mib", "100", "-preload=false", "-partial-upload=false", "-fast-scale", "-fast-jpeg", "pages.zip"})
	if err != nil || opt.CacheBytes != 0 || opt.MaxInputBytes != 3<<20 || opt.MaxRGBABytes != 100<<20 || opt.Preload || opt.partialUpload || !opt.fastScale || !opt.FastJPEG || len(args) != 1 || args[0] != "pages.zip" {
		t.Fatalf("options %+v, paths %v, err %v", opt, args, err)
	}
	for _, flag := range []string{"-cache-mib=-1", "-max-input-mib=-1", "-max-image-mib=8796093022208", "-unknown"} {
		if _, _, err := parseOptions([]string{flag}); err == nil {
			t.Fatalf("accepted %q", flag)
		}
	}
}
