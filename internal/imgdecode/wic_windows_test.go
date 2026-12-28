//go:build windows && cgo && native_decode

package imgdecode

import (
	"image"
	"runtime"
	"sync"
	"testing"
)

// Exercise WIC directly so a fallback cannot disguise a native failure.
func BenchmarkWICJPEG(b *testing.B) {
	defer BeginBatch()()
	for _, tc := range []struct {
		name string
		size int
		hint Hint
	}{
		{"small", 256, Hint{}},
		{"small_half", 256, Hint{MaxWidth: 128}},
		{"large", 2048, Hint{}},
		{"large_half", 2048, Hint{MaxWidth: 1024}},
		{"large_quarter", 2048, Hint{MaxWidth: 512}},
		{"large_eighth", 2048, Hint{MaxWidth: 256}},
		{"small_half_fast", 256, Hint{MaxWidth: 128, FastJPEG: true}},
		{"large_half_fast", 2048, Hint{MaxWidth: 1024, FastJPEG: true}},
		{"large_quarter_fast", 2048, Hint{MaxWidth: 512, FastJPEG: true}},
		{"large_eighth_fast", 2048, Hint{MaxWidth: 256, FastJPEG: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			data := mustEncodeJPEG(b, tc.name, tc.size, tc.size).data
			b.ReportAllocs()
			for b.Loop() {
				_, info, err := decodeNativeJPEG(data, tc.hint, nil)
				if err != nil || info.SourceWidth != tc.size || info.Reduced != (tc.hint.MaxWidth > 0) {
					b.Fatalf("info %+v: %v", info, err)
				}
			}
		})
	}
}

func TestWICScaleAndOddDimensions(t *testing.T) {
	defer BeginBatch()()
	data := mustEncodeJPEG(t, "odd", 1025, 769).data
	for _, tc := range []struct {
		hint Hint
		size image.Point
	}{
		{Hint{}, image.Pt(1025, 769)},
		{Hint{MaxWidth: 514}, image.Pt(1025, 769)},
		{Hint{MaxWidth: 513}, image.Pt(513, 385)},
		{Hint{MaxWidth: 512}, image.Pt(513, 385)},
		{Hint{MaxHeight: 192}, image.Pt(257, 193)},
		{Hint{MaxWidth: 1, MaxHeight: 1}, image.Pt(129, 97)},
	} {
		img, info, err := decodeNativeJPEG(data, tc.hint, nil)
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Size() != tc.size || image.Pt(info.Width, info.Height) != tc.size ||
			info.SourceWidth != 1025 || info.SourceHeight != 769 || info.Reduced != (tc.size.X < 1025) {
			t.Fatalf("hint %+v got %+v, expected %v", tc.hint, info, tc.size)
		}
	}
}

func TestWICConcurrentLifetime(t *testing.T) {
	data := mustEncodeJPEG(t, "concurrent", 259, 193).data
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			defer BeginBatch()()
			for i := range 6 {
				if _, _, err := decodeNativeJPEG([]byte("missing header"), Hint{}, nil); err == nil {
					t.Error("short input accepted")
					return
				}
				runtime.GC()
				img, info, err := decodeNativeJPEG(data, Hint{MaxWidth: 100}, nil)
				if err != nil || img.Bounds().Size() != image.Pt(130, 97) || !info.Reduced {
					t.Errorf("iteration %d: info %+v, error %v", i, info, err)
					return
				}
			}
		})
	}
	workers.Wait()
}
