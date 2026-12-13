package viewer_test

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nv/internal/collection"
	"nv/internal/viewer"
	"nv/testdata/testio"
)

// Exercise the public frontend contract without linking a window system.
// Only Wake may run outside the event loop. Coalesce notifications exactly
// as a frontend with a single pending UI event would.
type memorySurface struct {
	wake             chan struct{}
	fullscreen, lost bool
	slots            [2]*image.RGBA
	uploads          int
	placement        viewer.Placement
	rotation         int
	err              error
}

func (w *memorySurface) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *memorySurface) Size() image.Point     { return image.Pt(320, 240) }
func (w *memorySurface) AllowFitUpscale() bool { return w.fullscreen }
func (w *memorySurface) Title(string)          {}
func (w *memorySurface) ReportError(err error) { w.err = err }
func (w *memorySurface) Clear(slot int)        { w.slots[slot] = nil }
func (w *memorySurface) Swap()                 { w.slots[0], w.slots[1] = w.slots[1], w.slots[0] }
func (w *memorySurface) Upload(slot int, p viewer.Page) error {
	w.slots[slot] = p.Pixels
	w.uploads++
	return nil
}
func (w *memorySurface) Draw(p viewer.Placement, angle int, _, _, _ image.Point) error {
	if w.lost {
		w.lost = false
		return viewer.ErrSurfaceLost
	}
	w.placement, w.rotation = p, angle
	return nil
}

func writePage(t *testing.T, name string, alpha uint8) {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, 16, 24))
	for i := 0; i < len(pixels.Pix); i += 4 {
		pixels.Pix[i], pixels.Pix[i+3] = 255, alpha
	}
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer testio.Close(t, f)
	if err := png.Encode(f, pixels); err != nil {
		t.Fatal(err)
	}
}

func TestEventDrivenFrontend(t *testing.T) {
	dir := t.TempDir()
	writePage(t, filepath.Join(dir, "10.png"), 255)
	writePage(t, filepath.Join(dir, "2.png"), 127)
	w := &memorySurface{wake: make(chan struct{}, 1)}
	s := viewer.NewSession(w, nil, 0)
	defer s.Close()
	act := func(id string) {
		t.Helper()
		if !s.HandleAction(id) {
			t.Fatalf("unhandled viewer action %q", id)
		}
	}
	wait := func(ready func() bool) {
		t.Helper()
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for !ready() {
			select {
			case <-w.wake:
				s.Receive()
			case <-timeout.C:
				t.Fatalf("timed out waiting for view %+v", s.Info())
			}
			if w.err != nil {
				t.Fatal(w.err)
			}
		}
	}
	s.Open([]string{dir})
	wait(func() bool { return w.slots[0] != nil })
	first := w.slots[0]
	if c := first.RGBAAt(0, 0); c.R != 127 || c.A != 127 || w.placement.Scale != 1 {
		t.Fatalf("unexpected pixel or windowed fit: %v, %+v", c, w.placement)
	}
	w.fullscreen = true
	s.Redraw()
	if w.placement.Scale != 10 {
		t.Fatalf("fullscreen fit: %+v", w.placement)
	}
	act("zoom_reset")
	if w.placement.Scale != 1 {
		t.Fatal("actual size lost")
	}
	act("rotate_right")
	act("flip_horizontal")
	if w.rotation != 90 || w.placement.Flip != viewer.FlipHorizontal || w.uploads != 1 {
		t.Fatal("orientation reloaded the image or lost the transform")
	}
	act("rotate_left")
	act("toggle_book_mode")
	wait(func() bool { return w.slots[1] != nil })
	second := w.slots[1]
	act("toggle_reading_direction")
	if w.slots != [2]*image.RGBA{second, first} || w.uploads != 2 || s.Info().Pages[1].Number != 1 {
		t.Fatal("reversing a spread should only swap the two slots")
	}
	act("toggle_book_mode")
	if w.slots != [2]*image.RGBA{first, nil} {
		t.Fatal("lost the first page in reading order")
	}
	act("next")
	wait(func() bool { return s.Info().First == 2 })
	act("cycle_sort")
	wait(func() bool { return s.Info().First == 1 })
	if info := s.Info(); info.Order != collection.Simple || filepath.Base(info.Pages[0].Path.Path) != "10.png" {
		t.Fatalf("sort changed the selected file: %+v", info)
	}
	w.lost = true
	s.Redraw()
	wait(func() bool { return w.slots[0] != nil })
	if w.slots[0].RGBAAt(0, 0).A != 255 || w.err != nil {
		t.Fatalf("restore failed: %v", w.err)
	}
	for _, id := range []string{"fullscreen", "exit", "page_input", "info", "help", "toggle_settings", "unknown"} {
		if s.HandleAction(id) {
			t.Fatalf("consumed frontend action %q", id)
		}
	}
}
