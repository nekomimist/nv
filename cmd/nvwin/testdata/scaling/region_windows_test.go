//go:build windows && cgo && native_decode

package scaling

import (
	"image"
	"testing"

	"nv/internal/viewer"
)

var reflections = [...]viewer.Flip{0, viewer.FlipHorizontal, viewer.FlipVertical, viewer.FlipHorizontal | viewer.FlipVertical}

// Compute the expected destination of each texel independently of both
// the native matrix and VisiblePixels. Include the gap and unequal margins.
func TestFlipPixels(t *testing.T) {
	s := open(t, *warp)
	pages := [2]image.Point{image.Pt(5, 7), image.Pt(6, 9)}
	canvas := viewer.CanvasSize(pages[0], pages[1])
	for slot, page := range pages {
		src := image.NewRGBA(image.Rectangle{Max: page})
		for i := range page.X * page.Y {
			src.Pix[4*i+1], src.Pix[4*i+3] = byte(50+i), 255
		}
		for _, angle := range []int{0, 90, 180, 270} {
			screen := viewer.RotatedSize(canvas, angle)
			for _, flip := range reflections {
				p := viewer.Placement{Scale: 1, Flip: flip}
				got := s.region(t, src, src.Rect, slot, p, angle, canvas, page, screen, false)
				want := make([]byte, screen.X*screen.Y)
				for i := range want {
					want[i] = 0x14
				}
				for i := range page.X * page.Y {
					x, y := i%page.X, i/page.X+(canvas.Y-page.Y)/2
					if slot != 0 {
						x += canvas.X - page.X
					}
					if flip&viewer.FlipHorizontal != 0 {
						x = canvas.X - x - 1
					}
					if flip&viewer.FlipVertical != 0 {
						y = canvas.Y - y - 1
					}
					size := canvas
					for turns := angle; turns > 0; turns -= 90 {
						x, y = size.Y-y-1, x
						size.X, size.Y = size.Y, size.X
					}
					want[y*screen.X+x] = byte(50 + i)
				}
				for i, v := range want {
					if actual := got[4*i+1]; actual != v {
						t.Fatalf("slot %d rotation %d flip %d at (%d,%d): %d, want %d", slot, angle, flip, i%screen.X, i/screen.X, actual, v)
					}
				}
			}
		}
	}
}

func TestRegion(t *testing.T) {
	s := open(t, *warp)
	decoded, screen := image.Pt(1321, 1133), image.Pt(203, 127)
	base := image.NewRGBA(image.Rect(0, 0, decoded.X+17, decoded.Y+8))
	src := base.SubImage(image.Rectangle{Max: decoded}.Add(image.Pt(7, 3))).(*image.RGBA)
	for y := range decoded.Y {
		for x := range decoded.X {
			offset := y*src.Stride + x*4
			v := src.Pix[offset : offset+4]
			v[0], v[1], v[2], v[3] = byte(x*13+y), byte(y*17-x), byte(x^y), 255
		}
	}
	for _, tc := range []struct {
		scale         float64
		reduced, fast bool
	}{
		{1, false, false}, {2, false, false}, {1.25, false, false},
		{.95, false, false}, {.815, false, false}, {.78, false, false},
		{.78, false, true}, {.95, false, true},
		{.4, true, false}, {.46, true, true},
	} {
		page := decoded
		if tc.reduced {
			page = decoded.Mul(2).Sub(image.Pt(1, 0))
		}
		canvas := page.Add(image.Pt(327, 21))
		var maxDelta, changed int
		for _, flip := range reflections {
			for _, angle := range []int{0, 90, 180, 270} {
				for slot := range 2 {
					p := viewer.Place(screen, viewer.RotatedSize(canvas, angle), tc.scale, -15.25, 7.5, true)
					p.Flip = flip
					rect := image.Rectangle{Max: decoded}
					// Use only the minimum gutter, as when a drag reaches
					// the edge of the currently resident region.
					crop := p.VisiblePixels(screen, angle, canvas, page, decoded, slot != 0).Inset(-12).Intersect(rect)
					if crop.Empty() || crop == rect {
						t.Fatalf("expected a partial bitmap: %v", crop)
					}
					want := s.region(t, src, rect, slot, p, angle, canvas, page, screen, tc.fast)
					got := s.region(t, src, crop, slot, p, angle, canvas, page, screen, tc.fast)
					hasImage := false
					for i, b := range want {
						if i%4 != 3 && b != 0x14 {
							hasImage = true
						}
						if b != got[i] {
							changed++
							maxDelta = max(maxDelta, int(b)-int(got[i]), int(got[i])-int(b))
						}
					}
					if !hasImage {
						t.Fatal("empty reference frame")
					}
				}
			}
		}
		t.Logf("%+v: %d changed bytes, max difference %d", tc, changed, maxDelta)
		// Fractional transforms allow last-bit rounding. An integer
		// zoom must preserve exact texel alignment across all rotations.
		if maxDelta > 2 || (tc.scale == 1 || tc.scale == 2) && changed != 0 {
			t.Errorf("unexpected difference for %+v", tc)
		}
	}
}
