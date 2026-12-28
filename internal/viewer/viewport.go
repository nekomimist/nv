// Package viewer contains image loading and display geometry shared by frontends.
package viewer

import (
	"image"
	"math"
)

// PageGap is measured in original image pixels, before zoom or rotation.
const PageGap = 10

func CanvasSize(left, right image.Point) image.Point {
	if right.X <= 0 {
		return left
	}
	return image.Pt(left.X+PageGap+right.X, max(left.Y, right.Y))
}

// RotatedSize maps between screen and source axes at quarter turns.
func RotatedSize(size image.Point, degrees int) image.Point {
	if degrees%180 != 0 {
		return image.Pt(size.Y, size.X)
	}
	return size
}

// Flip reflects the whole canvas in its original axes before rotation.
type Flip uint8

const (
	FlipHorizontal Flip = 1 << iota
	FlipVertical
)

// Placement gives the scale and the top-left corner of the resulting
// canvas in device pixels after reflection and rotation.
type Placement struct {
	Scale, X, Y float64
	Flip        Flip
}

// pan returns the displacement from the centered, rotated canvas.
func (p Placement) pan(screen, canvas image.Point) (float64, float64) {
	return p.X - (float64(screen.X)-float64(canvas.X)*p.Scale)/2,
		p.Y - (float64(screen.Y)-float64(canvas.Y)*p.Scale)/2
}

// VisiblePixels maps the client rectangle back through the quarter turn,
// reflection, spread layout and decoder's per-axis scale. The result is
// relative to the first decoded pixel and excludes any filter margin.
func (p Placement) VisiblePixels(screen image.Point, rotation int, canvas, page, decoded image.Point, right bool) image.Rectangle {
	if screen.X <= 0 || screen.Y <= 0 || page.X <= 0 || page.Y <= 0 ||
		decoded.X <= 0 || decoded.Y <= 0 || p.Scale <= 0 {
		return image.Rectangle{}
	}
	x0, x1 := -p.X/p.Scale, (float64(screen.X)-p.X)/p.Scale
	y0, y1 := -p.Y/p.Scale, (float64(screen.Y)-p.Y)/p.Scale
	w, h := float64(canvas.X), float64(canvas.Y)
	switch rotation {
	case 90:
		x0, x1, y0, y1 = y0, y1, h-x1, h-x0
	case 180:
		x0, x1, y0, y1 = w-x1, w-x0, h-y1, h-y0
	case 270:
		x0, x1, y0, y1 = w-y1, w-y0, x0, x1
	}
	if p.Flip&FlipHorizontal != 0 {
		x0, x1 = w-x1, w-x0
	}
	if p.Flip&FlipVertical != 0 {
		y0, y1 = h-y1, h-y0
	}
	x, y := 0.0, float64(canvas.Y-page.Y)/2
	if right {
		x = float64(canvas.X - page.X)
	}
	sx, sy := float64(decoded.X)/float64(page.X), float64(decoded.Y)/float64(page.Y)
	r := image.Rect(int(math.Floor((x0-x)*sx)), int(math.Floor((y0-y)*sy)),
		int(math.Ceil((x1-x)*sx)), int(math.Ceil((y1-y)*sy)))
	return r.Intersect(image.Rectangle{Max: decoded})
}

// Place centers the canvas, constraining the pan to the visible area.
// Zero zoom selects fit-to-window.
func Place(screen, canvas image.Point, zoom, panX, panY float64, allowUpscale bool) Placement {
	if screen.X <= 0 || screen.Y <= 0 || canvas.X <= 0 || canvas.Y <= 0 {
		return Placement{}
	}
	if zoom <= 0 {
		zoom = math.Min(float64(screen.X)/float64(canvas.X), float64(screen.Y)/float64(canvas.Y))
		if !allowUpscale {
			zoom = min(zoom, 1)
		}
	}
	offset := func(view, size int, pan float64) float64 {
		space := float64(view) - float64(size)*zoom
		if space >= 0 {
			return space / 2
		}
		return max(space, min(0, space/2+pan))
	}
	return Placement{Scale: zoom, X: offset(screen.X, canvas.X, panX), Y: offset(screen.Y, canvas.Y, panY)}
}
