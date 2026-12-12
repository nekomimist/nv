// Package viewer contains image loading and display geometry shared by frontends.
package viewer

import (
	"image"
	"math"
)

// Placement is measured in device pixels after rotation.
type Placement struct{ Scale, X, Y float64 }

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
	return Placement{zoom, offset(screen.X, canvas.X, panX), offset(screen.Y, canvas.Y, panY)}
}
