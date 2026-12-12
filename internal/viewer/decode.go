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

// Decode uses a worker-local archive cache. File I/O is included in Decode
// for ordinary files, while archive extraction is measured separately.
func Decode(cache *collection.ArchiveCache, path collection.ImagePath, hint imgdecode.Hint) (Frame, error) {
	var f Frame
	var err error
	start := time.Now()
	if path.ArchivePath == "" {
		f.Pixels, f.Info, err = imgdecode.DecodeFileScaled(path.Path, hint)
	} else {
		data, readErr := cache.ReadEntry(path.ArchivePath, path.EntryPath)
		f.Read = time.Since(start)
		if readErr != nil {
			return f, readErr
		}
		start = time.Now()
		f.Pixels, f.Info, err = imgdecode.DecodeBytesScaled(data, path.EntryPath, hint)
	}
	f.Decode = time.Since(start)
	if err != nil {
		return f, fmt.Errorf("decoding %s: %w", path.Path, err)
	}
	return f, nil
}
