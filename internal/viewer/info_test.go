package viewer

import (
	"image"
	"testing"

	"nv/internal/collection"
)

func TestInfoTracksResidentSlots(t *testing.T) {
	a := Session{paths: []collection.ImagePath{{Path: "a"}, {Path: "b"}, {Path: "c"}}, book: true, rtl: true, index: 0, displayed: -1}
	if a.Info().First != 0 {
		t.Fatal("offered a placeholder as a page")
	}
	a.left, a.right = image.Pt(800, 1200), image.Pt(810, 1200)
	a.slots[0].decoded = image.Pt(400, 600)
	i := a.Info()
	if i.First != 1 || i.Pages[0].Number != 2 || i.Pages[1].Path.Path != "a" || i.Pages[0].Source.X != 800 || i.Pages[0].Decoded.X != 400 {
		t.Fatal(i)
	}
	a.displayed, a.index, a.pending = 0, 2, loadView
	if i != a.Info() {
		t.Fatal("mixed new filenames with old images")
	}
	a.displayed = -1
	if a.Info().First != 0 {
		t.Fatal("crossed collections")
	}
	if n := testing.AllocsPerRun(1000, func() { _ = a.Info() }); n != 0 {
		t.Fatalf("allocated %g", n)
	}
}
