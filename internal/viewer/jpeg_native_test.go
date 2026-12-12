//go:build cgo && native_decode && (linux || windows)

package viewer

import (
	"image"
	"testing"

	"nv/internal/imgdecode"
	"nv/testdata/testbook"
)

func TestSpreadFitJPEGInputLimits(t *testing.T) {
	for _, kind := range []string{"JPEG", "ZIP_JPEG"} {
		t.Run(kind, func(t *testing.T) {
			paths, size := testbook.SquarePages(t, kind, 1024, 2)
			// At quarter size the spread just fits both per-page limits.
			// A single page needs at least a half-size decode.
			req := Request{Book: true, Hint: imgdecode.Hint{MaxWidth: 512, MaxHeight: 384}}
			for _, n := range []int{size, size - 1} {
				ready := make(chan struct{}, 1)
				l := NewLoader(paths, func() { ready <- struct{}{} }, Options{
					MaxInputBytes: int64(n), MaxRGBABytes: 256 * 256 * 4,
				})
				l.Request(req)
				<-ready
				r := l.Take()
				l.Close()
				if n < size {
					if r == nil || r.Err == nil || r.First.Pixels != nil || r.Second.Pixels != nil {
						t.Fatalf("ignored input limit: %+v", r)
					}
					continue
				}
				if r == nil || r.Err != nil || r.SecondErr != nil {
					t.Fatalf("pair rejected: %+v", r)
				}
				for _, page := range []Page{r.First, r.Second} {
					if page.Source != image.Pt(1024, 1024) || page.Pixels == nil || page.Pixels.Rect.Size() != image.Pt(256, 256) {
						t.Fatalf("wrong page resolution: %+v", page)
					}
				}
			}
		})
	}
}
