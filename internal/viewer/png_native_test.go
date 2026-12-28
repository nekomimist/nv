//go:build cgo && native_decode && (linux || windows)

package viewer

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"testing/synctest"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

func pairFixtures(t *testing.T, sizes ...image.Point) []collection.ImagePath {
	t.Helper()
	dir := t.TempDir()
	paths := make([]collection.ImagePath, len(sizes))
	for i, size := range sizes {
		img := image.NewGray(image.Rectangle{Max: size})
		for j := range img.Pix {
			img.Pix[j] = byte(i + 1)
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		paths[i].Path = filepath.Join(dir, fmt.Sprintf("%d.png", i))
		if err := os.WriteFile(paths[i].Path, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func TestSpreadFitAndCollapse(t *testing.T) {
	size := image.Pt(1024, 1024)
	paths := pairFixtures(t, size, size, size, size)
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		w.size, w.ready = image.Pt(1024, 768), make(chan struct{}, 4)
		a := &Session{window: w, paths: paths, displayed: -1, book: true,
			loader: NewLoader(paths, w.Wake, DefaultOptions())}
		defer a.Close()
		a.load(loadView)
		receiveView(t, a, w)
		check := func(want int, side int) {
			t.Helper()
			got := w.slots[side]
			if got == nil {
				t.Fatalf("empty slot %d, want page %d", side, want)
			}
			if got.Pix[0] != byte(want) || got.Rect.Size() != size.Div(2) {
				t.Fatalf("slot %d wants page %d at half size, got %v", side, want, got.Bounds())
			}
		}
		check(1, 0)
		check(2, 1)
		synctest.Wait()
		if a.loader.cache.used != 4<<20 {
			t.Errorf("two visible and two predicted pages: %d bytes, want 4 MiB", a.loader.cache.used)
		}
		a.Move(1)
		receiveView(t, a, w)
		check(3, 0)
		check(4, 1)
		a.Move(-1)
		receiveView(t, a, w)
		check(1, 0)
		check(2, 1)
		a.ToggleDirection()
		a.ToggleBook()
		if a.pending != refineView || w.slots[1] != nil {
			t.Fatalf("missing single page refinement after collapse: %v", a.pending)
		}
		receiveView(t, a, w)
		if w.slots[0].Rect.Size() != size || w.slots[0].Pix[0] != 1 || w.slots[1] != nil {
			t.Fatal("single page stayed at the spread resolution or changed pages")
		}
	})
}

func TestSpreadFitManualZoom(t *testing.T) {
	size := image.Pt(1024, 1024)
	paths := pairFixtures(t, size, size)
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		w.size, w.ready = image.Pt(768, 768), make(chan struct{}, 2)
		a := &Session{window: w, paths: paths, displayed: -1, book: true,
			loader: NewLoader(paths, w.Wake, Options{})}
		defer a.Close()
		a.load(loadView)
		receiveView(t, a, w)
		if a.resolution() != .5 {
			t.Fatalf("unexpected fit resolution %f", a.resolution())
		}
		// Fit and a manual 75% zoom both have a numeric hint of 768x768.
		// The latter needs that many pixels for each page.
		a.ZoomBy(.75 / w.drawn.Scale)
		receiveView(t, a, w)
		if a.resolution() != 1 || w.slots[1] == nil || a.pending != idle {
			t.Fatal("manual zoom did not refine both pages")
		}
	})
}

func TestSpreadFitPartialCache(t *testing.T) {
	size := image.Pt(1024, 1024)
	paths := pairFixtures(t, size, size)
	for _, index := range []int{0, 1} {
		ready := make(chan struct{}, 1)
		l := NewLoader(paths, func() { ready <- struct{}{} }, Options{CacheBytes: 8 << 20})
		l.Request(Request{Index: index, Hint: imgdecode.Hint{MaxWidth: 256}})
		warm := nextResult(t, l, ready)
		l.Request(Request{Book: true, Hint: imgdecode.Hint{MaxWidth: 1024, MaxHeight: 768}})
		r := nextResult(t, l, ready)
		l.Close()
		if warm.First.Pixels.Rect.Dx() != 256 || r.Err != nil || r.SecondErr != nil ||
			r.First.Pixels == nil || r.Second.Pixels == nil || r.First.Pixels.Pix[0] != 1 ||
			r.Second.Pixels.Pix[0] != 2 || r.First.Pixels.Rect.Dx() != 512 || r.Second.Pixels.Rect.Dx() != 512 {
			t.Errorf("undersized slot %d: %+v", index, r)
		}
	}
}

func TestSpreadFitUnequalPages(t *testing.T) {
	first, second := image.Pt(2049, 2049), image.Pt(1025, 1025)
	paths := pairFixtures(t, first, second)
	ready := make(chan struct{}, 1)
	l := NewLoader(paths, func() { ready <- struct{}{} }, Options{CacheBytes: 32 << 20})
	defer l.Close()
	box := imgdecode.Hint{MaxWidth: 1000, MaxHeight: 800}
	l.Request(Request{Book: true, Hint: box})
	before := nextResult(t, l, ready)
	if before.First.Pixels == nil || before.Second.Pixels == nil ||
		before.First.Pixels.Rect.Size() != image.Pt(1025, 1025) ||
		before.Second.Pixels.Rect.Size() != image.Pt(513, 513) {
		t.Fatalf("wrong unequal sizes: %+v", before)
	}
	l.Request(Request{Index: 1, Book: true, pair: pairBackward, Hint: box})
	back := nextResult(t, l, ready)
	if back.First.Pixels != before.First.Pixels || back.Second.Pixels != before.Second.Pixels {
		t.Fatal("backward lookup missed the same cached pair")
	}
	l.Request(Request{Book: true, Hint: box, learned: []float64{1}})
	single := nextResult(t, l, ready)
	if single.Second.Pixels != nil || single.First.Pixels != before.First.Pixels {
		t.Fatal("cached pair ignored the learned rule")
	}
}

func TestSpreadFitPartnerFailure(t *testing.T) {
	size := image.Pt(1024, 1024)
	paths := pairFixtures(t, size, size)
	if err := os.Truncate(paths[1].Path, 33); err != nil {
		t.Fatal(err)
	}
	for _, budget := range []int64{0, DefaultCacheBytes} {
		ready := make(chan struct{}, 1)
		l := NewLoader(paths, func() { ready <- struct{}{} }, Options{CacheBytes: budget})
		l.Request(Request{Book: true, Hint: imgdecode.Hint{MaxWidth: 1024, MaxHeight: 768}})
		r := nextResult(t, l, ready)
		l.Close()
		if r.Err != nil || r.SecondErr == nil || r.Second.Pixels != nil || r.First.Pixels.Rect.Size() != size || r.First.Pixels.Pix[0] != 1 {
			t.Errorf("budget %d: failed partner shrank the first page: %+v", budget, r)
		}
	}
}

func TestSpreadFitRetiresPair(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("parallel decode disabled on one logical CPU")
	}
	size := image.Pt(1024, 1024)
	paths := pairFixtures(t, size, size, size)
	for _, closeViewer := range []bool{false, true} {
		t.Run(fmt.Sprintf("close=%t", closeViewer), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				inputs := collection.NewArchiveCache()
				ready := make(chan struct{}, 3)
				var started [2]bool
				hold := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
				resume := [2]func(){sync.OnceFunc(func() { close(hold[0]) }), sync.OnceFunc(func() { close(hold[1]) })}
				worker := pageWorker{inputs: inputs, decode: func(p pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
					if i := p.index; i < 2 {
						if len(p.input) == 0 {
							t.Error("missing staged bytes")
						}
						started[i] = true
						<-hold[i]
						if wanted() {
							t.Errorf("page %d was not retired", i)
						}
					}
					return syntheticPage(), nil
				}}
				l := startWorker(paths, DefaultCacheBytes, worker, func() { ready <- struct{}{} }, inputs.CloseAll)
				closeOnce := sync.OnceFunc(l.Close)
				defer closeOnce()
				defer resume[0]()
				defer resume[1]()
				l.Request(Request{Book: true, Hint: imgdecode.Hint{MaxWidth: 1024, MaxHeight: 768}})
				synctest.Wait()
				if !started[0] || !started[1] {
					t.Fatalf("decodes did not overlap: %v", started)
				}
				done := make(chan struct{})
				if closeViewer {
					go func() {
						closeOnce()
						close(done)
					}()
					synctest.Wait()
				} else {
					l.Request(Request{Index: 2})
				}
				resume[0]()
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("closed before second decode returned")
				case <-ready:
					t.Fatal("published while second decode still owned its input")
				default:
				}
				resume[1]()
				if closeViewer {
					<-done
				} else if r := nextResult(t, l, ready); r.Index != 2 || l.cache.find(0) >= 0 || l.cache.find(1) >= 0 {
					t.Fatalf("published or cached a superseded view: %+v", r)
				}
				if len(ready) != 0 {
					t.Fatal("unexpected second wake")
				}
			})
		})
	}
}

func TestPNGFitThenActualSize(t *testing.T) {
	size := image.Pt(2051, 1539)
	path := filepath.Join(t.TempDir(), "odd.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, image.NewGray(image.Rectangle{Max: size}))
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		w := &faultSurface{}
		w.size, w.ready = image.Pt(510, 380), make(chan struct{}, 2)
		a := NewSession(w, []collection.ImagePath{{Path: path}}, 0)
		defer a.Close()
		receiveView(t, a, w)
		check := func(want image.Point, uploads int) {
			t.Helper()
			if !a.showingCurrent() || a.left != size || w.uploads != uploads || w.slots[0].Rect.Size() != want {
				t.Fatalf("source %v, uploads %d, wanted %v, title %q", a.left, w.uploads, want, w.title)
			}
			if used := a.loader.cache.used; used != int64(4*want.X*want.Y) {
				t.Fatalf("wrong cache charge for %v: %d", want, used)
			}
		}
		check(image.Pt(513, 385), 1)
		a.ActualSize()
		receiveView(t, a, w)
		check(size, 2)
		a.Fit()
		synctest.Wait()
		check(size, 2)
	})
}
