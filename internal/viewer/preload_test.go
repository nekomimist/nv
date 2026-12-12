package viewer

import (
	"errors"
	"image"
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
				l := startLoader(paths, DefaultCacheBytes, func(i int, _ imgdecode.Hint, _ imgdecode.SourceFilter) (Frame, error) {
					requested = append(requested, i)
					return syntheticPage(), nil
				}, func() { ready <- struct{}{} }, func() {})
				defer l.Close()
				defer release()
				f := syntheticPage()
				l.startPreload(func(i int, _ imgdecode.Hint, _ int64, _ func() bool) (Frame, error) {
					predicted = append(predicted, i)
					<-resume
					if mode == "error" {
						return Frame{}, errors.New("optional work failed")
					}
					return f, nil
				}, func() {})
				l.Request(Request{Hint: hint})
				nextResult(t, l, ready)
				l.preload(false, false)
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
				l := startLoader(paths, tc.budget, func(int, imgdecode.Hint, imgdecode.SourceFilter) (Frame, error) {
					return syntheticPage(), nil
				}, func() { ready <- struct{}{} }, func() {})
				defer l.Close()
				l.startPreload(func(i int, _ imgdecode.Hint, limit int64, _ func() bool) (Frame, error) {
					if limit < 16 {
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
				l.preload(tc.backward, r.Second.Pixels != nil)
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
		l := startLoader(paths, 32, func(int, imgdecode.Hint, imgdecode.SourceFilter) (Frame, error) {
			return syntheticPage(), nil
		}, func() { ready <- struct{}{} }, func() {})
		defer l.Close()
		l.startPreload(func(i int, _ imgdecode.Hint, _ int64, _ func() bool) (Frame, error) {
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
		l.preload(true, false)
		synctest.Wait()
		if l.cache.find(3) < 0 || l.cache.find(2) < 0 || l.cache.find(4) >= 0 {
			t.Fatal("preload kept the rejected partner over the visible page")
		}
	})
}
