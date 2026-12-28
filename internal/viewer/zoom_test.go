package viewer

import (
	"image"
	"math"
	"testing"

	"nv/internal/imgdecode"
	"nv/navlogic"
)

func TestCycleZoomPanAndAlign(t *testing.T) {
	w := &testSurface{size: image.Pt(800, 600)}
	a := &Session{window: w, left: image.Pt(1600, 2400), view: ViewSettings{AlignTop: true, AlignLeft: true}}
	check := func(scale, x, y float64) {
		t.Helper()
		if want := (Placement{Scale: scale, X: x, Y: y}); w.drawn.Scale != scale || math.Abs(w.drawn.X-x) > 1e-9 || math.Abs(w.drawn.Y-y) > 1e-9 {
			t.Fatalf("got %+v, want %+v", w.drawn, want)
		}
	}
	a.Fit()
	check(.25, 200, 0)
	a.CycleZoom()
	check(.5, 0, 0)
	a.Pan(0, 1)
	check(.5, 0, -60)
	a.Drag(0, 800)
	check(.5, 0, 0)
	a.Rotate()
	check(1.0/3, 0, (600-1600.0*(1.0/3))/2)
	a.CycleZoom()
	check(.375, 0, 0)
	a.Pan(1, 0)
	check(.375, -80, 0)
	a.CycleZoom()
	check(1, -800, -500)
	a.CycleZoom()
	check(1.0/3, 0, (600-1600.0*(1.0/3))/2)
}

func TestInitialZoomAndResize(t *testing.T) {
	w := &testSurface{size: image.Pt(400, 350)}
	a := &Session{window: w, left: image.Pt(800, 1600)}
	a.SetViewSettings(ViewSettings{InitialZoom: "fit_width", AlignTop: true})
	if w.drawn.Scale != 0.5 || w.drawn.Y != 0 {
		t.Fatal(w.drawn)
	}
	w.size = image.Pt(600, 400)
	a.Redraw()
	if w.drawn.Scale != .75 || w.drawn.Y != 0 {
		t.Fatal(w.drawn)
	}
	a.ZoomBy(1.25)
	if a.zoom != .9375 || a.align {
		t.Fatal("zoom lost the anchor")
	}
	a.resetZoom()
	a.Redraw()
	if a.zoom != 0 || w.drawn.Y != 0 || w.drawn.Scale != .75 {
		t.Fatal("initial zoom not restored")
	}
	a.SetViewSettings(ViewSettings{InitialZoom: "actual_size"})
	if w.drawn.Scale != 1 || w.drawn.Y != -600 {
		t.Fatal(w.drawn)
	}
	a.SetViewSettings(ViewSettings{InitialZoom: "fit_width"})
	if w.drawn.Y != -400 {
		t.Fatal("expected centered alignment")
	}
	a.left = image.Pt(100, 200)
	a.Redraw()
	if w.drawn.Scale != 6 {
		t.Fatal("explicit fit to width did not fill the client")
	}
	w.upscale = true
	a.Redraw()
	if w.drawn.Scale != 6 {
		t.Fatal("fullscreen width did not enlarge")
	}
}

func TestFitAxisHints(t *testing.T) {
	a := &Session{}
	for _, tc := range []struct {
		mode  fitMode
		angle int
		want  image.Point
	}{
		{fitWindow, 0, image.Pt(800, 600)}, {fitWidth, 0, image.Pt(800, 0)},
		{fitWidth, 90, image.Pt(0, 800)}, {fitHeight, 180, image.Pt(0, 600)}, {fitHeight, 270, image.Pt(600, 0)},
	} {
		a.setZoom(tc.mode, 0)
		a.rotation = tc.angle
		box := a.target(image.Pt(800, 600)).box
		if got := image.Pt(box.MaxWidth, box.MaxHeight); got != tc.want {
			t.Fatalf("%+v: %v", tc, got)
		}
		if b := a.target(image.Point{}).box; b.MaxWidth+b.MaxHeight == 0 {
			t.Fatal("minimized to full resolution")
		}
	}
	page := image.Pt(1600, 2000)
	if h := fitPage(imgdecode.Hint{MaxWidth: 800}, page, CanvasSize(page, page)); h.MaxWidth != 399 || h.MaxHeight != 0 {
		t.Fatal(h)
	}
	if h := fitPage(imgdecode.Hint{MaxHeight: 800}, page, CanvasSize(page, page)); h.MaxWidth != 0 || h.MaxHeight != 800 {
		t.Fatal(h)
	}
}

func TestPairThresholdFollowsRequest(t *testing.T) {
	req := ticket{}
	first := navlogic.PageMetrics{Width: 600, Height: 1000}
	if !req.canPair(first, 800, 1000) {
		t.Fatal("default rejected pair")
	}
	req.threshold = 1.2
	if req.canPair(first, 800, 1000) {
		t.Fatal("ignored threshold")
	}
}
