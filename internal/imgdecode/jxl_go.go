//go:build !cgo || !native_decode || (!windows && (!linux || !libjxl))

package imgdecode

import (
	"bytes"
	"errors"
	"fmt"
	"image"

	"github.com/gen2brain/jxl"
)

func decodeJXL(data []byte, hint Hint, accept SourceFilter) (image.Image, Info, error) {
	if accept != nil {
		cfg, err := jxl.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, Info{}, err
		}
		if !accept(cfg.Width, cfg.Height) {
			return sourceOnly(cfg.Width, cfg.Height)
		}
	}
	// Apply the bound to both the canvas and individual frames, including
	// intermediate layers that are needed to compose the first visible one.
	limit := jxl.DefaultFrameSizeLimit
	if hint.MaxRGBABytes > 0 {
		limit = int(min(int64(limit), hint.MaxRGBABytes/4))
		if limit == 0 { // Zero means the decoder's default.
			return nil, Info{}, errImageTooLarge
		}
	}
	img, err := jxl.Decode(bytes.NewReader(data), jxl.Options{FrameSizeLimit: limit})
	if errors.Is(err, jxl.ErrFrameTooLarge) {
		return nil, Info{}, fmt.Errorf("%w: %w", errImageTooLarge, err)
	}
	if err != nil {
		return nil, Info{}, err
	}
	return img, infoFromImage(img), nil
}
