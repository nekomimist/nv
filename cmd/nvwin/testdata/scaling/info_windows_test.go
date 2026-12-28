//go:build windows && cgo && native_decode

package scaling

import "testing"

func TestOverlayPixels(t *testing.T) {
	s := open(t, *warp)
	const width, height = 720, 400
	var previous int
	for _, dpi := range []int{96, 144, 192} {
		out := s.infoPixels(t, width, height, dpi)
		bright, background := 0, 0
		for i := range width * height {
			b := out[4*i+1]
			if b > 180 {
				bright++
			}
			if b < 80 {
				background++
			}
			if b != 128 && (i/width < height/2 || i%width == width-1 || i/width == height-1) {
				t.Fatalf("overlay outside lower client area at %d dpi, pixel %d (value %d)", dpi, i, b)
			}
		}
		if bright < 80 || background < 1000 || background <= previous {
			t.Fatalf("dpi=%d, text=%d, card=%d, last=%d", dpi, bright, background, previous)
		}
		previous = background
	}
}
