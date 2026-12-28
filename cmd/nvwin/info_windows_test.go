//go:build windows && cgo && native_decode

package main

import (
	"image"
	"runtime"
	"strings"
	"testing"

	"nv/internal/collection"
	"nv/internal/viewer"
	"nv/testdata/testbook"
)

func TestInfoDescription(t *testing.T) {
	v := viewer.ViewInfo{First: 3, Total: 24, Book: true, RTL: true}
	v.Pages[0] = viewer.PageInfo{Path: collection.ImagePath{EntryPath: "book/第四話\n.jpg"}, Number: 4, Source: image.Pt(2000, 3000), Decoded: image.Pt(800, 1200)}
	v.Pages[1] = viewer.PageInfo{Path: collection.ImagePath{Path: "a.png"}, Number: 3, Source: image.Pt(400, 600), Decoded: image.Pt(400, 600)}
	txt := annotation{ViewInfo: v, scale: .4, angle: 90, flip: viewer.FlipHorizontal}.text()
	for _, want := range []string{"3–4 / 24", "40.0%", "RTL", "90°", "Flip H", "2000 × 3000  →  800 × 1200", "第四話 .jpg", "a.png"} {
		if !strings.Contains(txt, want) {
			t.Errorf("%q absent from %q", want, txt)
		}
	}
	if strings.Count(txt, "\n") != 2 {
		t.Fatal(txt)
	}
}

func TestWindowInfo(t *testing.T) {
	paths, _ := testbook.SquarePages(t, "PNG", 48, 2)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	raw, err := openWindow(true)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.close()
	w := &testWindow{window: raw}
	s := viewer.NewSession(w, paths, 0)
	defer s.Close()
	w.await(t, s, "[1/2]", 1)
	w.key(s, 'I', 0)
	if w.info.First != 1 || w.infoSession != s || w.uploaded != 1 {
		t.Fatalf("initial overlay %+v", w.info)
	}
	w.key(s, 'N', 0)
	w.await(t, s, "[2/2]", 2)
	if w.info.First != 2 {
		t.Fatal("overlay did not follow navigation")
	}
	w.key(s, 0xbb, 0)
	if w.info.scale != 1.25 {
		t.Fatal("zoom did not update overlay")
	}
	if n := testing.AllocsPerRun(500, func() { w.updateInfo(w.drawn, 0) }); n != 0 {
		t.Errorf("unchanged overlay allocates %g", n)
	}
	w.key(s, 'I', 0)
	if w.infoSession != nil || w.uploaded != 2 || w.failure != nil {
		t.Fatalf("closing overlay reloaded images: %v", w.failure)
	}
}
