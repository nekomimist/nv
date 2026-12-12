package imgdecode

import (
	"bytes"
	"image/jpeg"

	"golang.org/x/image/webp"
)

// CanReducePreview reports whether the codecs probed by PreviewDimensions
// can decode at display size in this build.
func CanReducePreview() bool { return nativeEnabled() }

// FitsPreload checks the bytes rather than trusting the file name. Count
// full-size RGBA even when a native codec normally honors the display hint.
// The registered fallback may still need to decode the entire image.
// Apply an optional spread filter while those dimensions are available.
func FitsPreload(data []byte, maxBytes int64, accept SourceFilter) bool {
	width, height := PreviewDimensions(data)
	return width > 0 && height > 0 && int64(height) <= maxBytes/4/int64(width) && accept.accepts(width, height)
}

// PreviewDimensions inspects the JPEG, PNG and WebP headers used for
// bounded predictions and fitting two pages together. Unknown dimensions
// are reported as zeros. The decoder still validates its own output size.
func PreviewDimensions(data []byte) (int, int) {
	switch {
	case HasJPEGSignature(data):
		c, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err == nil {
			return c.Width, c.Height
		}
	case isPNGData(data):
		width, height, _ := pngDimensions(data)
		return width, height
	case isWebPData(data):
		c, err := webp.DecodeConfig(bytes.NewReader(data))
		if err == nil {
			return c.Width, c.Height
		}
	}
	return 0, 0
}
