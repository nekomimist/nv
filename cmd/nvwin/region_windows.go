//go:build windows && cgo && native_decode

package main

import (
	"image"

	"nv/internal/viewer"
)

const (
	largePageBytes   = 128 << 20
	maxOverviewBytes = 32 << 20
)

// Only Go retains the immutable source between frames. The native slot
// contains either a region at full detail or the overview, never both.
type largePage struct {
	pixels, overview *image.RGBA
	region           image.Rectangle
	showingOverview  bool
}

func (w *window) prepareLarge(slot int, p viewer.Placement, screen image.Point, rotation int, canvas, page image.Point) error {
	l := &w.large[slot]
	if l.pixels == nil {
		return nil
	}
	size := l.pixels.Rect.Size()
	visible := p.VisiblePixels(screen, rotation, canvas, page, size, slot == 1)
	if visible.Empty() {
		// A spread can be panned entirely onto the other page.
		return nil
	}
	if prev := l.overview; prev != nil &&
		float64(page.X)*p.Scale <= float64(prev.Rect.Dx()) && float64(page.Y)*p.Scale <= float64(prev.Rect.Dy()) {
		if l.showingOverview {
			return nil
		}
		l.region = image.Rectangle{}
		if err := w.transfer(slot, prev, image.Rectangle{Max: prev.Rect.Size()}); err != nil {
			return err
		}
		l.showingOverview = true
		return nil
	}
	ratio := min(float64(page.X)/float64(size.X), float64(page.Y)/float64(size.Y)) * p.Scale
	region := transferRegion(visible, size, ratio, l.region)
	if region == l.region {
		return nil
	}
	l.region, l.showingOverview = image.Rectangle{}, false
	if err := w.transfer(slot, l.pixels, region); err != nil {
		return err
	}
	if region.Size() == size {
		*l = largePage{}
	} else {
		l.region = region
	}
	return nil
}

func transferRegion(visible image.Rectangle, size image.Point, ratio float64, current image.Rectangle) image.Rectangle {
	bounds := image.Rectangle{Max: size}
	// Direct2D's high-quality cubic prepass can change sampling phase
	// with bitmap size. Stay above the 0.77 fallback boundary even in
	// fast mode and when a driver rejects the convolution effect.
	if ratio < .78 {
		return bounds
	}
	// Allow for filter taps, rounding at 1:1 and subpixel displacements.
	// Extra padding amortizes transfers across several drag events.
	needed := visible.Inset(-12).Intersect(bounds)
	if needed.In(current) {
		return current
	}
	margin := max(256, min(1024, max(visible.Dx(), visible.Dy())/4))
	region := needed.Inset(-margin).Intersect(bounds)
	// If most pixels are needed anyway, use the ordinary full bitmap
	// and release the extra CPU reference.
	if region.Dx()*region.Dy()*2 >= size.X*size.Y {
		return bounds
	}
	return region
}
