//go:build windows && cgo && native_decode

package main

import (
	"image"
	"runtime"
	"testing"

	"nv/internal/viewer"
)

func TestTransferRegion(t *testing.T) {
	size := image.Pt(10944, 10944)
	bounds := image.Rectangle{Max: size}
	visible := image.Rect(5000, 4600, 6100, 5400)
	first := transferRegion(visible, size, 1, image.Rectangle{})
	if !visible.Inset(-256).In(first) || first == bounds {
		t.Fatalf("unexpected initial region %v", first)
	}
	if got := transferRegion(visible.Add(image.Pt(-64, 60)), size, .78, first); got != first {
		t.Fatalf("unnecessary transfer on small drag: %v", got)
	}
	if got := transferRegion(visible, size, .75, first); got != bounds {
		t.Fatalf("unsafe sampling phase below threshold: %v", got)
	}
	if got := transferRegion(visible, size, .415, image.Rectangle{}); got != bounds {
		t.Fatalf("high-quality cubic must use full image: %v", got)
	}
	corner := image.Rect(9900, 10200, size.X, size.Y)
	if got := transferRegion(corner, size, 2, first); !corner.In(got) || !got.In(bounds) || got == bounds {
		t.Fatalf("corner region: %v", got)
	}
	if got := transferRegion(bounds.Inset(500), size, 1, first); got != bounds {
		t.Fatalf("should release CPU pixels when most of the page is visible: %v", got)
	}
}

func TestWindowRegions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	// Exercise the large-page lifecycle with smaller backing stores.
	size := image.Pt(3501, 2401)
	src := image.NewRGBA(image.Rectangle{Max: size})
	prev := image.NewRGBA(image.Rect(0, 0, 1200, 824))
	w.large[0] = largePage{pixels: src, overview: prev}
	draw := func(scale, pan float64) {
		t.Helper()
		p := viewer.Place(w.Size(), size, scale, pan, pan, true)
		if err := w.Draw(p, 0, size, size, image.Point{}); err != nil {
			t.Fatal(err)
		}
	}
	draw(1, 0)
	first := w.large[0]
	if first.region.Empty() || first.showingOverview || first.pixels != src {
		t.Fatalf("expected cropped page: %+v", first)
	}
	draw(1, 20)
	if w.large[0] != first {
		t.Fatal("replaced bitmap on short drag")
	}
	draw(1, 5000)
	if r := w.large[0].region; r.Min != (image.Point{}) || r.Empty() {
		t.Fatalf("expected top-left crop: %v", r)
	}
	draw(.25, 0)
	if !w.large[0].showingOverview || !w.large[0].region.Empty() {
		t.Fatal("fit did not reuse the matching preview")
	}
	w.Swap()
	if w.large[0].pixels != nil || w.large[1].pixels != src {
		t.Fatal("swap detached backing store")
	}
	w.Swap()
	draw(1, 0)
	if w.large[0] != first {
		t.Fatal("return to detail did not restore the original region")
	}
	draw(.7, 0)
	if w.large[0] != (largePage{}) {
		t.Fatal("full transfer retained the source")
	}
	w.large[0] = first
	w.Clear(0)
	if w.large[0] != (largePage{}) {
		t.Fatal("cleared slot retained pixels")
	}
	w.large[0] = first
	if err := w.Upload(0, viewer.Page{Pixels: prev}); err != nil || w.large[0] != (largePage{}) {
		t.Fatalf("ordinary upload did not replace backing pixels: %v", err)
	}
}
