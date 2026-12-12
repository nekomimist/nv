//go:build cgo && native_decode && (linux || windows)

package viewer

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"nv/internal/collection"
)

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
