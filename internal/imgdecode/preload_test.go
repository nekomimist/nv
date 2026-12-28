package imgdecode

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestFitsPreload(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 23, 19))
	var jpg, p bytes.Buffer
	if err := jpeg.Encode(&jpg, im, nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&p, im); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{jpg.Bytes(), p.Bytes()} {
		size := func(w, h int) bool { return w == 23 && h == 19 }
		if !FitsPreload(data, 23*19*4, size) || FitsPreload(data, 23*19*4-1, nil) {
			t.Fatal("wrong RGBA byte limit")
		}
		if FitsPreload(data, 23*19*4, func(int, int) bool { return false }) {
			t.Fatal("ignored the source filter")
		}
	}
	huge := bytes.Clone(p.Bytes())
	binary.BigEndian.PutUint64(huge[16:24], ^uint64(0))
	for _, data := range [][]byte{nil, huge, p.Bytes()[:16], jpg.Bytes()[:4], []byte("RIFF1234WEBP"), []byte("GIF89a"), {0xff, 0xa}} {
		if FitsPreload(data, 32<<20, nil) {
			t.Fatalf("unexpected preload of %x", data)
		}
	}
}
