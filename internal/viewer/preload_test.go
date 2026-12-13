package viewer

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

func syntheticPage() Frame {
	return Frame{
		Pixels: image.NewRGBA(image.Rect(0, 0, 2, 2)),
		Info:   imgdecode.Info{Width: 2, Height: 2, SourceWidth: 2, SourceHeight: 2},
	}
}

func preloadPaths(t *testing.T) []collection.ImagePath {
	t.Helper()
	path := filepath.Join(t.TempDir(), "page.png")
	if err := os.WriteFile(path, []byte("file version"), 0600); err != nil {
		t.Fatal(err)
	}
	paths := make([]collection.ImagePath, 8)
	for i := range paths {
		paths[i].Path = path
	}
	return paths
}

func TestPreloadPromotion(t *testing.T) {
	hint := imgdecode.Hint{MaxWidth: 100, MaxHeight: 100}
	for _, mode := range []string{"promote", "jump", "reload", "new resolution", "file changed", "error"} {
		t.Run(mode, func(t *testing.T) {
			paths := preloadPaths(t)
			synctest.Test(t, func(t *testing.T) {
				ready := make(chan struct{}, 4)
				resume := make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				var requested, predicted []int
				l := startLoader(paths, DefaultCacheBytes, func(ref pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
					i := ref.index
					requested = append(requested, i)
					return syntheticPage(), nil
				}, func() { ready <- struct{}{} }, func() {})
				defer l.Close()
				defer release()
				f := syntheticPage()
				l.startPreload(func(ref pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
					i := ref.index
					predicted = append(predicted, i)
					<-resume
					if mode == "error" {
						return Frame{}, errors.New("optional work failed")
					}
					return f, nil
				}, func() {})
				l.Request(Request{Hint: hint})
				nextResult(t, l, ready)
				l.preload(false, false, nil)
				synctest.Wait()
				if !slices.Equal(predicted, []int{1}) || len(ready) != 0 {
					t.Fatalf("preload %v, wakeups %d", predicted, len(ready))
				}
				r := Request{Index: 1, Hint: hint}
				switch mode {
				case "reload":
					r.Reload = true
				case "new resolution":
					r.Hint = imgdecode.Hint{}
				case "file changed":
					if err := os.WriteFile(paths[1].Path, []byte("changed"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				l.Request(r)
				synctest.Wait()
				if mode == "promote" || mode == "jump" || mode == "error" {
					if len(ready) != 0 || len(requested) != 1 {
						t.Fatal("foreground duplicated matching work")
					}
					if mode == "jump" {
						r.Index = 6
						l.Request(r)
					} else {
						release()
					}
				}
				// Unrelated navigation must complete while the old job is blocked.
				result := nextResult(t, l, ready)
				if result.Index != r.Index || (result.First.Pixels == f.Pixels) != (mode == "promote") {
					t.Fatalf("wrong result %+v", result)
				}
				release()
				synctest.Wait()
				if len(ready) != 0 || l.Take() != nil {
					t.Fatal("speculative work woke the UI")
				}
				if mode == "jump" && l.cache.find(1) >= 0 {
					t.Fatal("stale prediction entered cache")
				}
			})
		})
	}
}

func TestPreloadPlan(t *testing.T) {
	paths := preloadPaths(t)
	for _, tc := range []struct {
		name                 string
		index                int
		book, backward, full bool
		budget               int64
		want                 []int
	}{
		{"next", 3, false, false, false, 64, []int{4}},
		{"previous", 3, false, true, false, 64, []int{2}},
		{"spread", 2, true, false, false, 64, []int{4, 5}},
		{"previous spread", 3, true, true, false, 64, []int{2, 1}},
		{"backward pair", 3, true, true, false, 64, []int{1, 0}},
		{"previous single", 3, true, true, false, 64, []int{2}},
		{"end", 7, false, false, false, 64, nil},
		{"end spread", 5, true, false, false, 64, []int{7}},
		{"no room", 2, true, false, false, 32, nil},
		{"protect visible", 2, true, false, false, 48, []int{4}},
		{"full resolution", 0, false, false, true, 64, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var predicted []int
				ready := make(chan struct{}, 4)
				l := startLoader(paths, tc.budget, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
					return syntheticPage(), nil
				}, func() { ready <- struct{}{} }, func() {})
				defer l.Close()
				l.startPreload(func(ref pageRef, hint imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
					i := ref.index
					if limit := hint.MaxRGBABytes; limit < 16 {
						t.Errorf("unexpected limit: %d", limit)
					}
					predicted = append(predicted, i)
					return syntheticPage(), nil
				}, func() {})
				req := Request{Index: tc.index, Book: tc.book}
				if tc.name == "backward pair" {
					req.pair = pairBackward
				}
				if !tc.full {
					req.Hint = imgdecode.Hint{MaxWidth: 20, MaxHeight: 20}
				}
				l.Request(req)
				r := nextResult(t, l, ready)
				var singles map[int]bool
				if tc.name == "previous single" {
					singles = map[int]bool{2: true}
				}
				l.preload(tc.backward, r.Second.Pixels != nil, singles)
				synctest.Wait()
				if !slices.Equal(predicted, tc.want) || len(ready) != 0 || l.cache.used > tc.budget || l.cache.find(tc.index) < 0 {
					t.Fatalf("got %v, expected %v, bytes %d", predicted, tc.want, l.cache.used)
				}
			})
		})
	}
}

func TestPreloadAfterRejectedCacheHit(t *testing.T) {
	paths := preloadPaths(t)
	synctest.Test(t, func(t *testing.T) {
		ready := make(chan struct{}, 1)
		l := startLoader(paths, 32, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
			return syntheticPage(), nil
		}, func() { ready <- struct{}{} }, func() {})
		defer l.Close()
		l.startPreload(func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
			return syntheticPage(), nil
		}, func() {})
		hint := imgdecode.Hint{MaxWidth: 20, MaxHeight: 20}
		l.Request(Request{Index: 3, Hint: hint, Book: true})
		start := nextResult(t, l, ready)
		if start.Second.Pixels == nil {
			t.Fatal("failed to warm both pages")
		}
		// Shift+Previous pairs forward while predictions proceed backward.
		// Both pages are cached, but J now prevents this pair.
		l.Request(Request{Index: 3, Hint: hint, Book: true, learned: []float64{1}})
		shown := nextResult(t, l, ready)
		if shown.Second.Pixels != nil || shown.First.Pixels != start.First.Pixels {
			t.Fatal("expected a single visible page from cache")
		}
		l.preload(true, false, nil)
		synctest.Wait()
		if l.cache.find(3) < 0 || l.cache.find(2) < 0 || l.cache.find(4) >= 0 {
			t.Fatal("preload kept the rejected partner over the visible page")
		}
	})
}

func TestPreloadSpreadSelection(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second int
		learned       []float64
		pair          bool
	}{
		{"compatible", 12, 11, nil, true},
		{"standalone", 3, 12, nil, false},
		{"incompatible", 12, 24, nil, false},
		{"learned", 12, 11, []float64{1}, false},
		{"one learned", 12, 9, []float64{1}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var paths []collection.ImagePath
			for _, w := range []int{tc.second, tc.first, 12, tc.first, tc.second} {
				f, err := os.CreateTemp(dir, "*.png")
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, image.NewGray(image.Rect(0, 0, w, 12))); err != nil {
					_ = f.Close()
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, collection.ImagePath{Path: f.Name()})
			}
			synctest.Test(t, func(t *testing.T) {
				for _, step := range []int{-1, 1} {
					ready := make(chan struct{}, 1)
					l := NewLoader(paths, func() { ready <- struct{}{} }, DefaultOptions())
					defer l.Close()
					l.Request(Request{Index: 2, Book: true, pair: standalone, learned: tc.learned,
						Hint: imgdecode.Hint{MaxWidth: 100, MaxHeight: 100}})
					nextResult(t, l, ready)
					l.preload(step < 0, false, nil)
					synctest.Wait()
					if l.cache.find(2+step) < 0 || (l.cache.find(2+2*step) >= 0) != tc.pair {
						t.Errorf("step %d: cached %d pages, want pair %v", step, len(l.cache.entries), tc.pair)
					}
				}
			})
		})
	}
}

func TestRetainedViewCancelsOldSpreadPreload(t *testing.T) {
	paths := preloadPaths(t)
	for _, action := range []string{"leave book", "mark spread"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{}
				w.size, w.ready = image.Pt(16, 16), make(chan struct{}, 2)
				a := &Session{window: w, paths: paths, displayed: -1, book: true}
				a.loader = startLoader(paths, DefaultCacheBytes, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
					return syntheticPage(), nil
				}, w.Wake, func() {})
				defer a.Close()
				resume := make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				defer release()
				var decoded []int
				a.loader.startPreload(func(ref pageRef, _ imgdecode.Hint, accept imgdecode.SourceFilter, _ func() bool) (Frame, error) {
					i := ref.index
					if accept != nil && !accept(2, 2) {
						return Frame{}, nil
					}
					decoded = append(decoded, i)
					<-resume
					return syntheticPage(), nil
				}, func() {})
				a.load(loadView)
				receiveView(t, a, w)
				synctest.Wait()
				if !slices.Equal(decoded, []int{2}) {
					t.Fatalf("expected in-flight prediction for page 2, got %v", decoded)
				}
				if action == "leave book" {
					a.ToggleBook()
				} else {
					a.MarkSpread()
				}
				release()
				synctest.Wait()
				if !slices.Equal(decoded, []int{2}) || a.loader.cache.find(2) >= 0 || len(w.ready) != 0 {
					t.Fatalf("obsolete prediction survived, decoded %v, cache size %d", decoded, len(a.loader.cache.entries))
				}
			})
		})
	}
}

func TestReplaceBookDuringRead(t *testing.T) {
	paths := preloadPaths(t)
	// Same backing file, different entry. Neither a version check nor the
	// page index alone can distinguish the old and new first pages.
	next := []collection.ImagePath{{Path: paths[0].Path, EntryNumber: 9}}
	synctest.Test(t, func(t *testing.T) {
		ready := make(chan struct{}, 4)
		resume := make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		var reads, predictions, flushed, flushedAhead int
		l := startLoader(paths, DefaultCacheBytes, func(p pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
			reads++
			if p.index == 2 {
				<-resume
			}
			f := syntheticPage()
			f.Pixels.(*image.RGBA).Pix[0] = byte(p.path().EntryNumber)
			return f, nil
		}, func() { ready <- struct{}{} }, func() { flushed++ })
		defer l.Close()
		defer release()
		l.startPreload(func(p pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, _ func() bool) (Frame, error) {
			predictions++
			<-resume
			if p.path() != paths[1] {
				t.Error("prediction changed books in flight")
			}
			return syntheticPage(), nil
		}, func() { flushedAhead++ })
		hint := imgdecode.Hint{MaxWidth: 20, MaxHeight: 20}
		l.Request(Request{Hint: hint})
		nextResult(t, l, ready)
		l.preload(false, false, nil)
		synctest.Wait()
		l.Request(Request{Index: 2, Hint: hint})
		synctest.Wait()
		if reads != 2 || predictions != 1 {
			t.Fatal("both workers should be busy")
		}
		l.request(Request{Hint: hint}, next)
		l.Request(Request{Hint: hint}) // Coalesce the first new-book request.
		release()
		result := nextResult(t, l, ready)
		synctest.Wait()
		if result.First.Pixels.Pix[0] != 9 || reads != 3 || len(l.cache.entries) != 1 || len(ready) != 0 {
			t.Fatalf("stale content or wakeup after %d foreground reads", reads)
		}
		if flushed != 1 || flushedAhead != 1 {
			t.Fatalf("archive cache flushes %d, %d", flushed, flushedAhead)
		}
	})
}

func TestDisablePreloadWhileBusy(t *testing.T) {
	paths := preloadPaths(t)
	synctest.Test(t, func(t *testing.T) {
		resume := make(chan struct{})
		release := sync.OnceFunc(func() { close(resume) })
		l := startLoader(paths, 1024, func(pageRef, imgdecode.Hint, imgdecode.SourceFilter, func() bool) (Frame, error) {
			return syntheticPage(), nil
		}, func() {}, func() {})
		defer l.Close()
		defer release()
		var predictions, closed int
		l.startPreload(func(_ pageRef, _ imgdecode.Hint, _ imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
			predictions++
			if predictions == 1 {
				<-resume
				if wanted() {
					t.Error("disabled prediction still wanted")
				}
			}
			return syntheticPage(), nil
		}, func() { closed++ })
		l.Request(Request{Book: true, Hint: imgdecode.Hint{MaxWidth: 100, MaxHeight: 100}})
		synctest.Wait()
		l.preload(false, true, nil)
		synctest.Wait()
		if predictions != 1 {
			t.Fatal("preload did not start")
		}
		l.configureCache(Options{CacheBytes: 1024})
		release()
		synctest.Wait()
		if predictions != 1 || closed != 1 || l.cache.find(2) >= 0 {
			t.Fatalf("predictions=%d closed=%d", predictions, closed)
		}
		l.configureCache(Options{CacheBytes: 1024, Preload: true, PreloadCount: 1})
		l.preload(false, true, nil)
		synctest.Wait()
		if predictions != 2 || l.cache.find(2) < 0 || l.cache.find(3) >= 0 {
			t.Fatalf("preload count ignored: %d", predictions)
		}
	})
}

func TestEnablePreloadHonorsLaunchLimits(t *testing.T) {
	dir := t.TempDir()
	var paths []collection.ImagePath
	var firstBytes int64
	for _, side := range []int{8, 64} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, side, side))); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "small.png")
		if side == 8 {
			firstBytes = int64(buf.Len())
		} else {
			path = filepath.Join(dir, "larger.png")
			if int64(buf.Len()) <= firstBytes {
				t.Fatal("expected a larger encoded input")
			}
		}
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, collection.ImagePath{Path: path})
	}
	for _, tc := range []struct {
		name        string
		input, rgba int64
		want        bool
	}{{"input", firstBytes, 0, false}, {"pixels", 0, 8 * 8 * 4, false}, {"allowed", 0, 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &faultSurface{}
				w.size, w.ready = image.Pt(120, 120), make(chan struct{}, 2)
				s := NewSessionWithOptions(w, paths, 0, Options{
					MaxInputBytes: tc.input, MaxRGBABytes: tc.rgba, CacheBytes: DefaultCacheBytes,
				})
				defer s.Close()
				receiveView(t, s, w)
				// The settings dialog supplies only the new cache preferences.
				s.SetCacheOptions(Options{CacheBytes: DefaultCacheBytes, Preload: true})
				synctest.Wait()
				if got := s.loader.cache.find(1) >= 0; got != tc.want {
					t.Fatalf("prefetched page 2 = %t, want %t", got, tc.want)
				}
			})
		})
	}
}
