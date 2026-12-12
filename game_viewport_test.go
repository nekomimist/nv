package main

import (
	"image"
	"math"
	"testing"

	"nv/internal/imgdecode"
)

type viewportProbe struct {
	stubImageManager
	requests []imgdecode.Hint
}

func (p *viewportProbe) EnsureResolution(_ int, hint imgdecode.Hint) {
	p.requests = append(p.requests, hint)
}

func viewportPage(w, h int) *tiledDisplayImage {
	return &tiledDisplayImage{bounds: image.Rect(0, 0, w, h), sourceW: w, sourceH: h}
}

func TestPureViewportFollowsPhysicalSize(t *testing.T) {
	m := &viewportProbe{}
	g := &Game{imageManager: m, zoomState: NewZoomState(), displayContent: &DisplayContent{LeftImage: viewportPage(1000, 700)}}
	renderer := &Renderer{renderState: g}
	for _, tc := range []struct {
		dpi        float64
		fullscreen bool
		want       float64
	}{
		{1.5, false, 1},
		{1.5, true, 1200.0 / 700},
		{1, true, 800.0 / 700},
		{1, false, 1},
	} {
		if tc.fullscreen != g.fullscreen {
			g.fullscreen = tc.fullscreen
			g.refreshViewport()
		}
		w, h := g.layoutWithScale(1200, 800, tc.dpi)
		draw, _, _ := renderer.calculateDisplayTransformForSize(w, h, 1000, 700)
		if g.zoomState.Level != tc.want || draw != tc.want {
			t.Errorf("DPI %g fullscreen %v zoom %g draw %g, want %g", tc.dpi, tc.fullscreen, g.zoomState.Level, draw, tc.want)
		}
		if want := (imgdecode.Hint{MaxWidth: w, MaxHeight: h}); m.decodeBudget != want {
			t.Errorf("preload budget %+v, want %+v", m.decodeBudget, want)
		}
	}
	if len(m.requests) != 0 {
		t.Fatalf("requested a larger decode of original pixels: %v", m.requests)
	}
}

func TestPureViewportRotationResizeAndFitCycle(t *testing.T) {
	m := &viewportProbe{}
	img := viewportPage(3000, 6000)
	img.bounds = image.Rect(0, 0, 375, 750)
	g := &Game{imageManager: m, zoomState: NewZoomState(), displayContent: &DisplayContent{LeftImage: img, Metadata: DisplayMetadata{LeftPage: 1, ActualImages: 1}}}
	g.layoutWithScale(1201, 801, 1.25)
	g.zoomFit()
	if g.zoomState.Mode != ZoomModeFitWidth || g.zoomState.Level != 1501.0/3000 {
		t.Fatalf("width fit %+v", g.zoomState)
	}
	g.layoutWithScale(1201, 801, 1.5)
	if g.zoomState.Level != 1801.0/3000 || m.decodeBudget.MaxWidth != 1801 {
		t.Fatalf("DPI-only change %+v budget %+v", g.zoomState, m.decodeBudget)
	}
	g.rotateRight()
	if g.zoomState.Level != 1801.0/6000 || m.decodeBudget != (imgdecode.Hint{MaxHeight: 1801}) {
		t.Fatalf("rotated fit %+v budget %+v", g.zoomState, m.decodeBudget)
	}
	if got := m.requests[len(m.requests)-1]; got != (imgdecode.Hint{MaxWidth: 901, MaxHeight: 1801}) {
		t.Fatalf("requested pixels %v after rotation", got)
	}
	g.zoomFit()
	if g.zoomState.Mode != ZoomModeFitHeight || g.zoomState.Level != 1201.0/3000 || m.decodeBudget != (imgdecode.Hint{MaxWidth: 1201}) {
		t.Fatalf("height fit %+v budget %+v", g.zoomState, m.decodeBudget)
	}
	g.zoomFit()
	if g.zoomState.Mode != ZoomModeManual || g.zoomState.Level != 1 || m.decodeBudget != (imgdecode.Hint{}) {
		t.Fatalf("actual size %+v budget %+v", g.zoomState, m.decodeBudget)
	}
	g.zoomIn()
	g.rotateLeft()
	g.layoutWithScale(1200, 800, 2)
	if g.zoomState.Level != 1.25 {
		t.Fatalf("resize/rotate lost manual zoom %+v", g.zoomState)
	}
	if sx, sy := g.getPanStep(); sx != 300 || sy != 200 {
		t.Fatalf("pan steps %g,%g, want 300,200", sx, sy)
	}
	g.panByDelta(10000, 0)
	g.zoomOut()
	if g.zoomState.PanOffsetX != 300 {
		t.Fatalf("zoom out left stale pan: %+v", g.zoomState)
	}
	g.zoomFit()
	if g.zoomState.Mode != ZoomModeFitWindow || g.zoomState.Level != 1600.0/6000 {
		t.Fatalf("window fit %+v", g.zoomState)
	}
}

func TestPureViewportWaitsForPageBeforeAligning(t *testing.T) {
	m := &viewportProbe{}
	m.paths = []ImagePath{{Path: "page.jpg"}}
	m.images = []DisplayImage{&loadingDisplayImage{viewportPage(4, 3)}}
	g := &Game{imageManager: m, zoomState: NewZoomState()}
	g.config.InitialZoomMode, g.config.FitWidthAlignTop = "fit_width", true
	g.resetZoomToInitial()
	g.layoutWithScale(800, 600, 1.5)
	g.calculateDisplayContent()
	if !g.needsInitialPanAlign || len(m.requests) != 0 {
		t.Fatalf("placeholder consumed alignment or requested pixels: align=%v, requests=%v", g.needsInitialPanAlign, m.requests)
	}
	m.images[0] = viewportPage(2400, 4200)
	g.calculateDisplayContent()
	if g.needsInitialPanAlign || g.zoomState.PanOffsetY != 600 {
		t.Fatalf("initial top alignment %+v", g.zoomState)
	}
	g.panByDelta(0, -150)
	g.calculateDisplayContent()
	if g.zoomState.PanOffsetY != 450 {
		t.Fatalf("refresh reset pan: %+v", g.zoomState)
	}
	g.layoutWithScale(800, 1200, 1.5)
	if g.zoomState.PanOffsetY != 150 {
		t.Fatalf("resize did not clamp pan: %+v", g.zoomState)
	}
}

func TestPureSpreadBudgetsFollowPageProportions(t *testing.T) {
	m := &viewportProbe{}
	m.images = []DisplayImage{viewportPage(1000, 1600), viewportPage(2000, 3200)}
	g := &Game{imageManager: m, zoomState: NewZoomState(), currentViewport: image.Pt(1505, 800)}
	a, b := g.pageBudgets(0, 1)
	if a != (imgdecode.Hint{MaxWidth: 500, MaxHeight: 400}) || b != (imgdecode.Hint{MaxWidth: 1000, MaxHeight: 800}) {
		t.Fatalf("spread budgets %v, %v", a, b)
	}
	g.rotationAngle = 270
	g.zoomState.Mode = ZoomModeFitWidth
	a, b = g.pageBudgets(1, 0)
	if a != (imgdecode.Hint{MaxHeight: 1505}) || b != (imgdecode.Hint{MaxHeight: 753}) {
		t.Fatalf("rotated RTL budgets %v, %v", a, b)
	}
	g.zoomState.Mode = ZoomModeFitWindow
	m.images[1] = nil
	a, b = g.pageBudgets(1, 0)
	if a != (imgdecode.Hint{MaxWidth: 395, MaxHeight: 1505}) || a != b {
		t.Fatalf("rotated provisional %v, %v", a, b)
	}
	if got := decodeBudgetDimension(math.Nextafter(1505, math.Inf(1))); got != 1505 {
		t.Fatalf("an exact fit rounded to %d", got)
	}
}
