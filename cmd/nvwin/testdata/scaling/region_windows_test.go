//go:build windows && cgo && native_decode

package scaling

import (
	"image"
	"testing"

	"nv/internal/viewer"
)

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
		for _, angle := range []int{0, 90, 180, 270} {
			for slot := range 2 {
				p := viewer.Place(screen, viewer.RotatedSize(canvas, angle), tc.scale, -15.25, 7.5, true)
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
		t.Logf("%+v: %d changed bytes, max difference %d", tc, changed, maxDelta)
		// Fractional transforms allow last-bit rounding. An integer
		// zoom must preserve exact texel alignment across all rotations.
		if maxDelta > 2 || (tc.scale == 1 || tc.scale == 2) && changed != 0 {
			t.Errorf("unexpected difference for %+v", tc)
		}
	}
}
