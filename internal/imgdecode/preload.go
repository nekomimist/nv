package imgdecode

import (
	"bytes"
	"image/jpeg"

	"golang.org/x/image/webp"
)

// FitsPreload checks the bytes rather than trusting the file name. Count
// full-size RGBA even when a native codec normally honors the display hint.
// The registered fallback may still need to decode the entire image.
// Apply an optional spread filter while those dimensions are available.
func FitsPreload(data []byte, maxBytes int64, accept SourceFilter) bool {
	var width, height int
	switch {
	case isJPEGData(data):
		c, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return false
		}
		width, height = c.Width, c.Height
	case isPNGData(data):
		width, height, _ = pngDimensions(data)
	case isWebPData(data):
		c, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return false
		}
		width, height = c.Width, c.Height
	default:
		return false
	}
	return width > 0 && height > 0 && int64(height) <= maxBytes/4/int64(width) && accept.accepts(width, height)
}
