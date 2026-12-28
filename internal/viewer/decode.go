package viewer

import (
	"fmt"
	"image"
	"time"

	"nv/internal/collection"
	"nv/internal/imgdecode"
)

// Frame owns the decoded pixels. Source dimensions can exceed the pixel buffer.
type Frame struct {
	Pixels       image.Image
	Info         imgdecode.Info
	Read, Decode time.Duration
}

// Decode borrows encoded bytes from the worker until the decoder returns.
// File I/O and archive extraction are measured separately from decoding,
// except when the Go decoder streams directly from an open file. If the
// read outlives the request, return an empty frame without starting a codec.
func Decode(cache *collection.ArchiveCache, path collection.ImagePath, hint imgdecode.Hint, wanted func() bool) (Frame, error) {
	return decodePage(cache, path, hint, 0, nil, wanted)
}

func decodePage(cache *collection.ArchiveCache, path collection.ImagePath, hint imgdecode.Hint, inputLimit int64, accept imgdecode.SourceFilter, wanted func() bool) (Frame, error) {
	hint.DisplayRGBA = true
	var f Frame
	var err error
	start := time.Now()
	if path.ArchivePath == "" && inputLimit == 0 && accept == nil && (cache == nil || hint.CanStreamFile()) {
		// Streaming couples reading and decoding. Check before opening it.
		if !wanted() {
			return f, nil
		}
		f.Pixels, f.Info, err = imgdecode.DecodeFileScaled(path.Path, hint)
	} else {
		data, readErr := cache.BorrowImage(path, inputLimit)
		f.Read = time.Since(start)
		if !wanted() {
			return f, nil
		}
		if readErr != nil {
			return f, fmt.Errorf("reading %s: %w", path.Path, readErr)
		}
		start = time.Now()
		f.Pixels, f.Info, err = imgdecode.DecodeBytesIf(data, path.Path, hint, accept)
	}
	f.Decode = time.Since(start)
	if err != nil {
		return f, fmt.Errorf("decoding %s: %w", path.Path, err)
	}
	return f, nil
}
