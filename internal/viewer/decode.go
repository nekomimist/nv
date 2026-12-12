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
	return decodePage(cache, path, hint, 0, nil)
}

func decodePage(cache *collection.ArchiveCache, path collection.ImagePath, hint imgdecode.Hint, inputLimit int64, accept imgdecode.SourceFilter) (Frame, error) {
	var f Frame
	var err error
	start := time.Now()
	if path.ArchivePath == "" && inputLimit == 0 && accept == nil {
		f.Pixels, f.Info, err = imgdecode.DecodeFileScaled(path.Path, hint)
	} else {
		data, readErr := cache.ReadImage(path, inputLimit)
		f.Read = time.Since(start)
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
