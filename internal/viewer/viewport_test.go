package viewer

import (
	"image"
	"testing"
)

func TestVisiblePixels(t *testing.T) {
	size := image.Pt(100, 120)
	p := Placement{X: -40, Y: -60, Scale: 2}
	for _, tc := range []struct {
		angle int
		want  image.Rectangle
	}{
		{0, image.Rect(20, 30, 30, 50)},
		{90, image.Rect(30, 90, 50, 100)},
		{180, image.Rect(70, 70, 80, 90)},
		{270, image.Rect(50, 20, 70, 30)},
	} {
		got := p.VisiblePixels(image.Pt(20, 40), tc.angle, size, size, size, false)
		if got != tc.want {
			t.Errorf("%d°: %v, want %v", tc.angle, got, tc.want)
		}
		flipped := p
		flipped.Flip = FlipHorizontal | FlipVertical
		want := image.Rectangle{Min: size.Sub(tc.want.Max), Max: size.Sub(tc.want.Min)}
		if got := flipped.VisiblePixels(image.Pt(20, 40), tc.angle, size, size, size, false); got != want {
			t.Errorf("reflected %d°: %v, want %v", tc.angle, got, want)
		}
	}
	left, right := image.Pt(50, 127), image.Pt(101, 120)
	canvas := CanvasSize(left, right)
	// The right page starts at (60, 3.5) and its decoded width is
	// rounded up. The left page is entirely outside this window.
	p = Placement{X: -70, Y: -10, Scale: 1}
	screen := image.Pt(21, 12)
	if got := p.VisiblePixels(screen, 0, canvas, left, left, false); !got.Empty() {
		t.Errorf("left page is not visible: %v", got)
	}
	got := p.VisiblePixels(screen, 0, canvas, right, image.Pt(51, 60), true)
	if want := image.Rect(5, 3, 16, 10); got != want {
		t.Errorf("right page: %v, want %v", got, want)
	}
	p.Flip = FlipHorizontal
	p.X = 0
	if got := p.VisiblePixels(screen, 0, canvas, right, image.Pt(51, 60), true); got != image.Rect(40, 3, 51, 10) {
		t.Errorf("flipped right page: %v", got)
	}
	if got := p.VisiblePixels(screen, 0, canvas, left, left, false); !got.Empty() {
		t.Errorf("flipped left page unexpectedly visible: %v", got)
	}
	if got := p.VisiblePixels(image.Point{}, 0, canvas, right, right, true); !got.Empty() {
		t.Errorf("minimized: %v", got)
	}
	p = Placement{X: 11, Y: 13, Scale: .25}
	if got := p.VisiblePixels(size, 270, size, size, size, false); got != (image.Rectangle{Max: size}) {
		t.Errorf("failed to clamp to decoded bounds: %v", got)
	}
}
