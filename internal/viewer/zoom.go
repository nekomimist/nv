package viewer

import (
	"image"
	"math"

	"nv/internal/imgdecode"
)

// ViewSettings describes page layout. An empty InitialZoom means fit to window.
type ViewSettings struct {
	InitialZoom          string
	AlignTop, AlignLeft  bool
	AspectRatioThreshold float64
}

type fitMode uint8

const (
	fitWindow fitMode = iota
	fitWidth
	fitHeight
)

// SetViewSettings applies saved preferences; navigating always returns
// to the configured initial zoom. A threshold change invalidates spread history.
func (a *Session) SetViewSettings(next ViewSettings) {
	prev := a.view
	a.view = next
	if prev.InitialZoom != next.InitialZoom || prev.AlignTop != next.AlignTop || prev.AlignLeft != next.AlignLeft {
		a.resetZoom()
	}
	if a.book && prev.AspectRatioThreshold != next.AspectRatioThreshold {
		a.singles = nil
		a.pair = pairForward
		a.load(loadView)
	} else if next != prev {
		a.Redraw()
	}
}

func (a *Session) resetZoom() {
	switch a.view.InitialZoom {
	case "fit_width":
		a.setZoom(fitWidth, 0)
	case "fit_height":
		a.setZoom(fitHeight, 0)
	case "actual_size":
		a.setZoom(fitWindow, 1)
	default:
		a.setZoom(fitWindow, 0)
	}
}

func (a *Session) setZoom(mode fitMode, zoom float64) {
	a.fit, a.zoom, a.panX, a.panY = mode, zoom, 0, 0
	a.align = mode == fitWidth && a.view.AlignTop || mode == fitHeight && a.view.AlignLeft
}

func (a *Session) CycleZoom() {
	switch {
	case a.zoom > 0:
		a.Fit()
	case a.fit == fitWindow:
		a.setZoom(fitWidth, 0)
		a.Redraw()
	case a.fit == fitWidth:
		a.setZoom(fitHeight, 0)
		a.Redraw()
	default:
		a.ActualSize()
	}
}

// Pan moves the viewport in tenths of its size, independent of image scale.
func (a *Session) Pan(dx, dy int) {
	size := a.window.Size()
	a.Drag(-float64(dx)*float64(size.X)/10, -float64(dy)*float64(size.Y)/10)
}

// Fit axes are screen-relative. Decoder hints refer to the unrotated source.
// Keep the unconstrained dimension at zero, even while minimized.
func (a *Session) fitHint(screen image.Point) imgdecode.Hint {
	box := image.Pt(max(1, screen.X), max(1, screen.Y))
	switch a.fit {
	case fitWidth:
		box.Y = 0
	case fitHeight:
		box.X = 0
	}
	box = RotatedSize(box, a.rotation)
	return imgdecode.Hint{MaxWidth: box.X, MaxHeight: box.Y}
}

func (a *Session) placement(screen image.Point) Placement {
	size := RotatedSize(a.canvas(), a.rotation)
	zoom, x, y := a.zoom, a.panX, a.panY
	upscale := a.window.AllowFitUpscale()
	if zoom == 0 && size.X > 0 && size.Y > 0 {
		switch a.fit {
		case fitWidth:
			zoom = float64(screen.X) / float64(size.X)
			if a.align {
				y = math.Inf(1)
			}
		case fitHeight:
			zoom = float64(screen.Y) / float64(size.Y)
			if a.align {
				x = math.Inf(1)
			}
		}
		if !upscale {
			zoom = min(1, zoom)
		}
	}
	p := Place(screen, size, zoom, x, y, upscale)
	p.Flip = a.flip
	return p
}
