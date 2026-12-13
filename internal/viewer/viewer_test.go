package viewer

import (
	"archive/zip"
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

func startLoader(paths []collection.ImagePath, cacheBytes int64, decode decodeFunc, wake, closeCache func()) *Loader {
	return startWorker(paths, cacheBytes, pageWorker{decode: decode}, wake, closeCache)
}

func TestFitPage(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		page, other, viewport image.Point
		want                  image.Point
	}{
		{"equal", image.Pt(1024, 1024), image.Pt(1024, 1024), image.Pt(1024, 768), image.Pt(510, 510)},
		{"wide share", image.Pt(2049, 2049), image.Pt(1025, 1025), image.Pt(1000, 800), image.Pt(665, 665)},
		{"narrow share", image.Pt(1025, 1025), image.Pt(2049, 2049), image.Pt(1000, 800), image.Pt(333, 333)},
		{"shorter page", image.Pt(601, 801), image.Pt(1200, 1602), image.Pt(1000, 650), image.Pt(244, 325)},
		{"no enlargement", image.Pt(64, 96), image.Pt(64, 96), image.Pt(1920, 1080), image.Pt(64, 96)},
		{"minimum", image.Pt(1, 3), image.Pt(1024, 1024), image.Pt(1, 1), image.Pt(1, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			box := imgdecode.Hint{MaxWidth: tc.viewport.X, MaxHeight: tc.viewport.Y}
			hint := fitPage(box, tc.page, CanvasSize(tc.page, tc.other))
			w, h := imgdecode.ContainTarget(tc.page.X, tc.page.Y, hint)
			if got := image.Pt(w, h); got != tc.want {
				t.Fatalf("target %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSpreadOverlapLimits(t *testing.T) {
	req := &ticket{}
	l := &Loader{current: req}
	pixels := image.Pt(2048, 4096)
	data := make([]byte, maxPreloadInput, maxPreloadInput+1)
	half := data[:len(data)/2]
	rest := data[len(half):]
	if l.canOverlap(req, pixels, pixels, half, rest) != (runtime.GOMAXPROCS(0) >= 2) {
		t.Fatal("unexpected decision at the input and pixel limits")
	}
	if l.canOverlap(req, pixels, pixels, half, nil) ||
		l.canOverlap(req, pixels, pixels, data, rest) ||
		l.canOverlap(req, image.Pt(2048, 4097), pixels, half, rest) ||
		l.canOverlap(req, pixels, image.Pt(999, 1000), half, rest) ||
		l.canOverlap(&ticket{}, pixels, pixels, half, rest) {
		t.Fatal("missing input, excess work or stale request allowed")
	}
	jpeg := []byte{0xff, 0xd8}
	copy(data, jpeg)
	if l.canOverlap(req, pixels, pixels, data, jpeg) != (runtime.GOMAXPROCS(0) >= 2) ||
		l.canOverlap(req, pixels, pixels, data[:maxPreloadInput+1], jpeg) ||
		l.canOverlap(req, pixels, pixels, data, rest) {
		t.Fatal("expected an independent input limit for JPEG pairs only")
	}
	l.flight = &preloadJob{}
	if l.canOverlap(req, pixels, pixels, half, rest) {
		t.Fatal("allowed a third decoder during preloading")
	}
}

func TestPlace(t *testing.T) {
	for _, tc := range []struct {
		name       string
		canvas     image.Point
		zoom, x, y float64
		full       bool
		want       Placement
	}{
		{"fit", image.Pt(2000, 1000), 0, 0, 0, false, Placement{Scale: 0.5, Y: 150}},
		{"actual pixels", image.Pt(500, 400), 0, 0, 0, false, Placement{Scale: 1, X: 250, Y: 200}},
		{"fullscreen", image.Pt(500, 400), 0, 0, 0, true, Placement{Scale: 2}},
		{"clamp", image.Pt(800, 500), 2, 900, -900, false, Placement{Scale: 2, Y: -200}},
		{"empty", image.Point{}, 0, 0, 0, false, Placement{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Place(image.Pt(1000, 800), tc.canvas, tc.zoom, tc.x, tc.y, tc.full); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func nextResult(t *testing.T, l *Loader, ready chan struct{}) *Result {
	t.Helper()
	select {
	case <-ready:
		r := l.Take()
		if r == nil || r.Err != nil {
			t.Fatalf("load failed: %+v", r)
		}
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no completion")
		return nil
	}
}

func TestLatestRequestWins(t *testing.T) {
	started, resume, ready := make(chan struct{}), make(chan struct{}), make(chan struct{}, 4)
	calls := make(chan int, 4)
	l := startLoader(make([]collection.ImagePath, 5), 0, func(ref pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
		i := ref.index
		calls <- i
		if i == 0 {
			close(started)
			<-resume
		}
		if wanted() != (i == 4) {
			t.Errorf("wrong ownership after reading %d", i)
		}
		return Frame{Pixels: image.NewRGBA(image.Rect(0, 0, 1, 1))}, nil
	}, func() { ready <- struct{}{} }, func() {})
	l.Request(Request{Index: 0, Book: true})
	<-started
	l.Request(Request{Index: 2})
	l.Request(Request{Index: 4})
	close(resume)
	r := nextResult(t, l, ready)
	l.Close()
	if r.Index != 4 || len(calls) != 2 || <-calls != 0 || <-calls != 4 || len(ready) != 0 {
		t.Fatal("stale work was decoded or published")
	}
}

func TestSkipObsoleteInputAfterRead(t *testing.T) {
	// A corrupt stream would produce a decode error if the worker
	// continued past the ownership check.
	dir := t.TempDir()
	name := filepath.Join(dir, "page.png")
	data := []byte("invalid image")
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	member, err := zw.Create("page.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := member.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	book := filepath.Join(dir, "book.zip")
	if err := os.WriteFile(book, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	cache := collection.NewArchiveCache()
	defer cache.CloseAll()
	for _, path := range []collection.ImagePath{
		{Path: name},
		{Path: book + ":page.png", ArchivePath: book, EntryPath: "page.png", EntryNumber: 1},
	} {
		checked := false
		f, err := decodePage(cache, path, imgdecode.Hint{}, 1024, nil, func() bool {
			checked = true
			return false
		})
		if !checked || err != nil || f.Pixels != nil || f.Decode != 0 {
			t.Fatalf("obsolete %q reached the codec: %+v, %v", path.Path, f, err)
		}
		if _, err := decodePage(cache, path, imgdecode.Hint{}, 1024, nil, func() bool { return true }); err == nil {
			t.Fatalf("accepted corrupt %q", path.Path)
		}
	}
}

func TestStandalonePageSkipsNeighbor(t *testing.T) {
	for _, pair := range []pairing{pairForward, pairBackward} {
		paths := preloadPaths(t)
		paths[0].Path = filepath.Join(t.TempDir(), "missing-left.jxl")
		paths[2].Path = filepath.Join(t.TempDir(), "missing-right.jxl")
		ready := make(chan struct{}, 1)
		l := startLoader(paths, DefaultCacheBytes, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
			f := syntheticPage()
			// Pairing must use original dimensions, even with a tiny preview.
			f.Info.SourceWidth, f.Info.SourceHeight = 100, 800
			return f, nil
		}, func() { ready <- struct{}{} }, func() {})
		l.Request(Request{Index: 1, Book: true, pair: pair})
		r := nextResult(t, l, ready)
		l.Close()
		if r.SecondErr != nil || r.Second.Pixels != nil || r.First.Source != image.Pt(100, 800) {
			t.Fatalf("unnecessary neighbor lookup for pair %v: %+v", pair, r)
		}
	}
}

func TestIncompatibleNeighborStopsAtHeader(t *testing.T) {
	paths := make([]collection.ImagePath, 3)
	dir := t.TempDir()
	for i, width := range []int{48, 12, 48} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, width, 24))); err != nil {
			t.Fatal(err)
		}
		paths[i].Path = filepath.Join(dir, fmt.Sprintf("%d.png", i))
		if err := os.WriteFile(paths[i].Path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	opts := DefaultOptions()
	opts.MaxRGBABytes = 12 * 24 * 4
	opts.Preload = false
	ready := make(chan struct{}, 1)
	l := NewLoader(paths, func() { ready <- struct{}{} }, opts)
	defer l.Close()
	for _, pair := range []pairing{pairForward, pairBackward} {
		l.Request(Request{Index: 1, Book: true, pair: pair})
		r := nextResult(t, l, ready)
		if r.First.Source != image.Pt(12, 24) || r.Second.Pixels != nil || r.SecondErr != nil {
			t.Fatalf("incompatible page reached the output limit: %+v", r)
		}
		if len(l.cache.entries) != 1 || l.cache.entries[0].index != 1 {
			t.Fatal("cached an unused page")
		}
	}
	// Opening the same file directly must still enforce the output limit.
	l.Request(Request{Index: 2})
	<-ready
	if r := l.Take(); r == nil || r.Err == nil || r.First.Pixels != nil {
		t.Fatalf("mandatory request skipped the limit: %+v", r)
	}
}

func TestArchiveSpread(t *testing.T) {
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, name := range []string{"10.png", "2.png"} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		width := 10
		if name == "2.png" {
			width = 9
		}
		if err := png.Encode(w, image.NewNRGBA(image.Rect(0, 0, width, 12))); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "本.zip")
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	paths, err := collection.Collect([]string{path}, collection.NaturalOrder, func(_ string, e error) { t.Fatal(e) })
	if err != nil || len(paths) != 2 || paths[0].EntryPath != "2.png" {
		t.Fatalf("%v: %v", paths, err)
	}
	t.Run("reuse predicted ZIP pixels", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ready := make(chan struct{}, 2)
			l := NewLoader(paths, func() { ready <- struct{}{} }, DefaultOptions())
			defer l.Close()
			req := Request{Hint: imgdecode.Hint{MaxWidth: 50, MaxHeight: 50}}
			l.Request(req)
			nextResult(t, l, ready)
			l.preload(false, false, nil)
			synctest.Wait()
			i := l.cache.find(1)
			if i < 0 || len(ready) != 0 {
				t.Fatal("second page was not silently prepared")
			}
			pixels := l.cache.entries[i].page.Pixels
			req.Index++
			l.Request(req)
			if nextResult(t, l, ready).First.Pixels != pixels {
				t.Fatal("foreground did not reuse the predicted pixels")
			}
		})
	})

	ready := make(chan struct{}, 2)
	l := NewLoader(paths, func() { ready <- struct{}{} }, DefaultOptions())
	defer l.Close()
	l.Request(Request{Book: true})
	r := nextResult(t, l, ready)
	if r.First.Source.X != 9 || r.Second.Source.X != 10 {
		t.Fatalf("wrong page order: %+v", r)
	}
	l.Request(Request{Index: 1, Book: true})
	r = nextResult(t, l, ready)
	if r.First.Source.X != 10 || r.Second.Pixels != nil {
		t.Fatal("last page must stand alone")
	}
}

type testSurface struct {
	size     image.Point
	upscale  bool
	ready    chan struct{}
	uploads  int
	slots    [2]*image.RGBA
	swaps    int
	draws    int
	drawn    Placement
	rotation int
}

func (s *testSurface) Wake()                 { s.ready <- struct{}{} }
func (s *testSurface) Title(string)          {}
func (s *testSurface) ReportError(error)     {}
func (s *testSurface) Size() image.Point     { return s.size }
func (s *testSurface) AllowFitUpscale() bool { return s.upscale }
func (s *testSurface) Clear(slot int)        { s.slots[slot] = nil }
func (s *testSurface) Swap() {
	s.swaps++
	s.slots[0], s.slots[1] = s.slots[1], s.slots[0]
}
func (s *testSurface) Upload(slot int, p Page) error {
	s.uploads++
	s.slots[slot] = p.Pixels
	return nil
}
func (s *testSurface) Draw(p Placement, rotation int, _, _, _ image.Point) error {
	s.draws++
	s.drawn, s.rotation = p, rotation
	return nil
}

func TestSessionNavigationAndRotation(t *testing.T) {
	surface := &testSurface{size: image.Pt(200, 100), ready: make(chan struct{}, 8)}
	path := filepath.Join(t.TempDir(), "page.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 100, 200))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	paths := []collection.ImagePath{{Path: path}, {Path: path}, {Path: path}}
	s := NewSession(surface, paths, 0)
	defer s.Close()
	receive := func(index, uploads int) {
		t.Helper()
		select {
		case <-surface.ready:
			s.Receive()
		case <-time.After(5 * time.Second):
			t.Fatal("worker did not wake surface")
		}
		if s.index != index || surface.uploads != uploads {
			t.Fatalf("index %d uploads %d", s.index, surface.uploads)
		}
	}
	receive(0, 1)
	if surface.drawn.Scale != 0.5 {
		t.Fatal(surface.drawn)
	}
	s.Rotate()
	if surface.rotation != 90 || surface.drawn.Scale != 1 {
		t.Fatal(surface.rotation, surface.drawn)
	}
	s.ToggleBook()
	receive(0, 2)
	pair := surface.slots
	s.ToggleDirection()
	if s.pending != idle || surface.uploads != 2 || surface.swaps != 1 || surface.slots[0] != pair[1] || surface.slots[1] != pair[0] {
		t.Fatal("direction change must swap the uploaded pages immediately")
	}
	s.ToggleBook()
	if s.pending != idle || surface.uploads != 2 || surface.slots[0] != pair[0] || surface.slots[1] != nil {
		t.Fatal("leaving an RTL spread must keep the first page only")
	}
	s.ToggleBook()
	s.ToggleDirection()
	receive(0, 3)
	if surface.slots != pair {
		t.Fatal("direction change while loading was lost")
	}
	s.Reload()
	receive(0, 5)
	if surface.slots[0] == pair[0] || surface.slots[1] == pair[1] {
		t.Fatal("reload retained stale bitmaps")
	}
	s.Move(1)
	receive(2, 6)
	if surface.slots[1] != nil {
		t.Fatal("previous right page still resident")
	}
	s.Move(-1)
	receive(0, 8)
}

func TestForegroundLimitAlsoAppliesToPreload(t *testing.T) {
	dir := t.TempDir()
	var paths []collection.ImagePath
	for _, n := range []int{1, 32} {
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, n, n))); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, fmt.Sprintf("p%d.png", n))
		if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, collection.ImagePath{Path: path})
	}
	synctest.Test(t, func(t *testing.T) {
		ready := make(chan struct{}, 1)
		options := DefaultOptions()
		options.MaxRGBABytes = 4
		l := NewLoader(paths, func() { ready <- struct{}{} }, options)
		defer l.Close()
		req := Request{Hint: imgdecode.Hint{MaxWidth: 64, MaxHeight: 64}}
		l.Request(req)
		first := nextResult(t, l, ready)
		l.preload(false, false, nil)
		synctest.Wait()
		if l.cache.find(1) >= 0 {
			t.Fatal("preload bypassed image limit")
		}
		req.Index = 1
		l.Request(req)
		<-ready
		if result := l.Take(); result == nil || result.Err == nil || result.First.Pixels != nil {
			t.Fatalf("unexpected result %+v", result)
		}
		req.Index = 0
		l.Request(req)
		if nextResult(t, l, ready).First.Pixels != first.First.Pixels {
			t.Fatal("lost usable cache entry")
		}
	})
}
